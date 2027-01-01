package radarr

import (
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

func TestCheckAccessReadsOnlyTheStatus(t *testing.T) {
	status, body := http.StatusOK, map[string]any{"version": "5.0.0"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/system/status" || r.Header.Get("X-Api-Key") == "" {
			t.Errorf("unexpected call %s, or no key", r.URL.Path)
		}
		w.WriteHeader(status)
		writeTestJSON(t, w, body)
	}))
	defer server.Close()
	client := newTestClient(t, server)
	if err := client.CheckAccess(t.Context()); err != nil {
		t.Errorf("CheckAccess: %v", err)
	}
	kindOf := func(err error) core.DownloadManagerErrorKind {
		if classified, ok := errors.AsType[*core.DownloadManagerError](err); ok {
			return classified.Kind
		}
		return ""
	}
	status = http.StatusUnauthorized
	if err := client.CheckAccess(t.Context()); kindOf(err) != core.DownloadManagerUnauthorized {
		t.Errorf("with a wrong key = %v, want unauthorized", err)
	}
	status, body = http.StatusOK, map[string]any{}
	if err := client.CheckAccess(t.Context()); kindOf(err) != core.DownloadManagerMalformed {
		t.Errorf("without a version = %v, want malformed", err)
	}
}

// A request stays open behind such an error, so the connection has to show it.
func TestCheckAccessReportsAnUntrustedCertificate(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := New(Config{
		BaseURL: "https://radarr.example.test", APIKey: "secret",
		HTTPClient: &http.Client{Transport: rewriteTransport{target: target, base: &http.Transport{}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	classified, ok := errors.AsType[*core.DownloadManagerError](client.CheckAccess(t.Context()))
	if !ok || classified.Kind != core.DownloadManagerUnavailable {
		t.Errorf("CheckAccess = %v, want unavailable", classified)
	}
}
