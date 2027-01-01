package runtime

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	httpapi "github.com/BonzTM/bloom/internal/api/http"
	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

func TestModuleListIsConsistent(t *testing.T) {
	if err := validateModules(listModules(serviceWiring{})); err != nil {
		t.Fatal(err)
	}
}

func TestValidateModulesRefuses(t *testing.T) {
	idle := func(context.Context) error { return nil }
	cases := map[string]struct {
		extra module
		want  string
	}{
		"a module twice":             {module{name: "discovery"}, `module "discovery" is listed twice`},
		"a module without name":      {module{}, `has a module without a name`},
		"a route twice":              {module{name: "extra", routes: httpapi.DiscoveryRoutes()[:1]}, `route "GET /api/v1/metadata/search" is listed twice, by module "discovery" and module "extra"`},
		"a worker twice":             {module{name: "extra", workers: []worker{{name: "imports", run: idle}}}, `worker "imports" is listed twice`},
		"a permission twice":         {module{name: "extra", permissions: []core.Permission{core.PermissionAdminRoles}}, `permission "admin.roles" is listed twice`},
		"an unknown permission":      {module{name: "extra", permissions: []core.Permission{"admin.invented"}}, `module "extra" owns the unknown permission "admin.invented"`},
		"a need without a match":     {module{name: "extra", needs: []capability{"releases"}}, `module "extra" needs "releases", which no module provides`},
		"a module that is not there": {module{name: "extra", needsModules: []string{"nonsense"}}, `module "extra" needs the module "nonsense", which is not in the list`},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			err := validateModules(append(listModules(serviceWiring{}), test.extra))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("validateModules = %v, want %q", err, test.want)
			}
		})
	}
	t.Run("a permission without an owner", func(t *testing.T) {
		modules := listModules(serviceWiring{})
		modules[0].permissions = modules[0].permissions[1:]
		err := validateModules(modules)
		if err == nil || !strings.Contains(err.Error(), `permission "users.read" has no module`) {
			t.Fatalf("validateModules = %v, want the permission without an owner", err)
		}
	})
}

func TestRunStopsBeforeListeningWhenTheModuleListIsWrong(t *testing.T) {
	resources := &startupResources{tracer: &recordingTracer{}}
	deps := cleanupTestDependencies(resources)
	deps.listModules = func(wiring serviceWiring) []module {
		return append(listModules(wiring), module{name: "extra", needs: []capability{"releases"}})
	}
	deps.listen = func(context.Context, string, string) (net.Listener, error) {
		t.Error("Bloom listened with a wrong module list")
		return nil, errors.New("not expected")
	}
	err := Run(t.Context(), cleanupTestConfig(t), Streams{Log: io.Discard, Audit: io.Discard}, deps)
	if err == nil || !strings.Contains(err.Error(), `check the module list: module "extra" needs "releases"`) {
		t.Fatalf("Run error = %v, want the wrong module list", err)
	}
	assertStartupResourcesClosed(t, resources)
}

// serveWorkers serves without routes, with only the given workers.
func serveWorkers(
	t *testing.T, order *shutdownOrder, listen func(context.Context, string, string) (net.Listener, error), workers ...worker,
) error {
	t.Helper()
	pool := sql.OpenDB(shutdownDBConnector{order: order, closed: &atomic.Bool{}})
	if err := pool.PingContext(t.Context()); err != nil {
		t.Fatalf("open shutdown test database: %v", err)
	}
	srv := httpapi.New(config.HTTPConfig{Addr: "127.0.0.1:0", WriteTimeout: time.Second}, httpapi.Deps{
		Logger: slog.New(slog.DiscardHandler), Metrics: telemetry.NopMetrics{},
		Readiness: telemetry.NewReadiness(false), Pinger: pool,
	})
	_, err := serve(
		t.Context(), srv, nil, &recordingPlaybackManager{order: order}, workers, &recordingMediaCloser{order: order},
		pool, &recordingTracer{order: order}, slog.New(slog.DiscardHandler), time.Second, nil, listen,
	)
	return err
}

func TestServeNamesTheWorkerThatFailedAndStopsTheOthers(t *testing.T) {
	failure := errors.New("the store is gone")
	order := &shutdownOrder{}
	otherStopped := atomic.Bool{}
	err := serveWorkers(
		t, order, (&net.ListenConfig{}).Listen,
		worker{name: "steady", run: func(ctx context.Context) error {
			<-ctx.Done()
			otherStopped.Store(true)
			return nil
		}},
		worker{name: "imports", run: func(context.Context) error { return failure }},
	)
	if !errors.Is(err, failure) || !strings.Contains(err.Error(), "worker imports: ") {
		t.Fatalf("serve = %v, want the failure of the worker imports", err)
	}
	if !otherStopped.Load() {
		t.Error("the other worker did not stop")
	}
	if got := strings.Join(order.snapshot(), ","); got != "playback,media,database,tracer" {
		t.Errorf("shutdown order = %s", got)
	}
}

func TestServeStartsNoWorkerWhenListeningFails(t *testing.T) {
	listen := func(context.Context, string, string) (net.Listener, error) { return nil, errors.New("bind failed") }
	err := serveWorkers(t, &shutdownOrder{}, listen, worker{name: "imports", run: func(context.Context) error {
		t.Error("the worker ran without a server")
		return nil
	}})
	if err == nil || !strings.Contains(err.Error(), "listen HTTP") {
		t.Fatalf("serve = %v, want the listen failure", err)
	}
}

// A module with routes and a gate must not get one of them mounted without the check.
func TestTheRoutesOfASwitchedModuleAreMarked(t *testing.T) {
	routes := httpapi.DiscoveryRoutes()[:2]
	got := moduleRoutes([]module{
		{name: "plain", routes: routes}, {name: "trial", routes: routes, gate: trialGate(&switchStore{})},
	})
	for index, want := range []bool{false, false, true, true} {
		if marked := strings.HasSuffix(got[index].String(), " module=trial"); marked != want {
			t.Errorf("route %d is %q, marked: %t, want %t", index, got[index], marked, want)
		}
	}
}
