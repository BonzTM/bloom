package outbound

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/BonzTM/bloom/internal/core"
)

const leakKey = "leaky0123456789"

// IX-11: a secret in the key, a link, or a redirect is in no error, log, or span,
// whether the call works or fails. The controls find the host of the site in the
// same text, and the secret at the site.
func TestIX11SecretsStayOutOfErrorsLogsAndTraces(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { otel.SetTracerProvider(previous) })

	const encoded = "%6Ceaky0123456789"
	n := newNetwork()
	n.name("site.test", "10.0.0.5")
	n.name("down.test", "203.0.113.7") // nothing listens there
	origin := n.serve(t, "10.0.0.5:80", func(w http.ResponseWriter, r *http.Request) {
		if target := r.URL.Query().Get("to"); target != "" {
			redirect(target)(w, r)
			return
		}
		answer("ok")(w, r)
	})
	var seen bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&seen, &slog.HandlerOptions{Level: slog.LevelDebug}))
	outcomes := map[bool]int{}
	for _, secret := range []string{leakKey, encoded} {
		for _, link := range []string{
			"http://site.test/api?apikey=" + secret,
			"http://site.test/api?apikey=" + secret + "&to=/file/" + secret,
			"http://site.test/api?apikey=" + secret + "&to=http://" + leakKey + ".test/",
			"http://site.test/api?apikey=" + secret + "&to=http://down.test/?k=" + secret,
			"http://site.test/api?apikey=" + secret + "&to=http://new.test/" + secret,
			"http://site.test/api?apikey=" + secret + "&to=http://%5B" + secret,
			"http://site.test:81/" + secret, "http://down.test/?k=" + secret, "http://%zz" + secret, "ftp://x/" + secret,
		} {
			client := n.client(t, Policy{
				Address: "http://site.test", Hosts: []string{"down.test"}, Secrets: []core.SecretText{core.NewSecretText(leakKey)}, Redirects: 5,
			})
			_, err := client.Get(t.Context(), Request{URL: link, MaxBytes: limit})
			outcomes[err == nil]++
			if cause := errors.Unwrap(err); cause != nil {
				t.Errorf("the error of a transport is exposed: %v", cause)
			}
			log.Info("call", "site", "site.test", "error", err)
			fmt.Fprintf(&seen, "%v %+v %#v\n", err, err, err)
		}
	}
	fmt.Fprintf(&seen, "%+v", exporter.GetSpans())
	if outcomes[true] != 4 || outcomes[false] != 16 || len(exporter.GetSpans()) != 20 {
		t.Fatalf("outcomes %v with %d spans", outcomes, len(exporter.GetSpans()))
	}
	for _, secret := range []string{leakKey, encoded, strings.TrimPrefix(encoded, "%6C")} {
		if at := strings.Index(strings.ToLower(seen.String()), strings.ToLower(secret)); at >= 0 {
			t.Fatalf("found %s in %q", secret, seen.String()[max(0, at-120):at+40])
		}
	}
	if !strings.Contains(fmt.Sprintf("%+v", exporter.GetSpans()), "site.test") {
		t.Error("control: no span names the site")
	}
	if calls := fmt.Sprintf("%+v", origin.received()); !strings.Contains(calls, leakKey) || !strings.Contains(calls, encoded) {
		t.Error("control: the site did not get the secret")
	}
}

type realServer struct {
	*site
	url         string
	connections atomic.Int64
}

// listen starts a server on a real address of this machine.
func listen(t *testing.T, address string) *realServer {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", net.JoinHostPort(address, "0"))
	if err != nil {
		t.Fatal(err)
	}
	result := &realServer{site: &site{handler: answer("ok")}}
	server := httptest.NewUnstartedServer(result.site)
	if err := server.Listener.Close(); err != nil {
		t.Fatal(err)
	}
	server.Listener = listener
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			result.connections.Add(1)
		}
	}
	server.Start()
	t.Cleanup(server.Close)
	result.url = server.URL
	return result
}
