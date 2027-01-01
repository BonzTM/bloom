//go:build runtime

package runtime_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"
)

type module struct {
	Name      string
	Enabled   bool
	Status    string
	ChangedAt string `json:"changed_at"`
}

func (s *site) modules(ctx context.Context, t *testing.T, name string) []module {
	t.Helper()
	var answer struct{ Items []module }
	s.do(ctx, t, http.StatusOK, name, http.MethodGet, "/modules", nil, &answer)
	return answer.Items
}

// switchModule does what an operator does, and checks that the answer waits until
// every process knows the change (ADR 0013).
func (s *site) switchModule(ctx context.Context, t *testing.T, on bool) {
	t.Helper()
	began := time.Now()
	var answer module
	s.do(ctx, t, http.StatusOK, "module-switch", http.MethodPut, "/modules/indexers", object{"enabled": on}, &answer)
	if took := time.Since(began); answer.Enabled != on || answer.ChangedAt == "" || took < 4*time.Second || took > 10*time.Second {
		t.Errorf("the switch to %t answered %+v after %s", on, answer, took)
	}
}

// checkModulesOff: an upgrade turns no new module on (spec 0004, IX-1). One that was on
// in the older version stays on.
func checkModulesOff(ctx context.Context, t *testing.T, s *site, _ *upgrade) {
	t.Helper()
	if olderHas(t, "/modules/{name}") {
		s.moduleIsOn(ctx, t, "modules-after-upgrade")
		return
	}
	if got := s.modules(ctx, t, "modules-after-upgrade"); !slices.Equal(got, []module{{Name: "indexers", Status: "off"}}) {
		t.Errorf("the modules are %+v, want only indexers, off and never switched", got)
	}
	if rows := s.snapshot(ctx, t)["module_switches"].Rows; len(rows) != 0 {
		t.Errorf("the upgrade stored the switches %v", rows)
	}
}

// checkModulesAfterReturn: the older version kept a switch that it does not know, and
// after the next upgrade the module is on as before (spec 0004, IX-12).
func checkModulesAfterReturn(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	before := find(state.before["module_switches"], "name", "indexers")
	if before == nil {
		t.Fatal("the newer version left no switch behind")
	}
	if err := s.bloom.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	after := find(s.snapshot(ctx, t)["module_switches"], "name", "indexers")
	for column, value := range before {
		if after[column] != value {
			t.Errorf("%s was %s, and is now %s", column, value, after[column])
		}
	}
	s.moduleIsOn(ctx, t, "modules-after-return")
}

func (s *site) moduleIsOn(ctx context.Context, t *testing.T, name string) {
	t.Helper()
	s.wait(ctx, t, shortPass, "the module is on again", func(ctx context.Context) error {
		got := s.modules(ctx, t, name)
		if len(got) != 1 || !got[0].Enabled || got[0].Status != "on" {
			return fmt.Errorf("the modules are %+v", got)
		}
		return nil
	})
}
