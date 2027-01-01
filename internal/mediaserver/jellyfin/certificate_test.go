package jellyfin

import (
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

// A request stays open behind such an error, so the connection has to show it.
func TestProbeReportsAnUntrustedCertificate(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	_, err := newTestClient(t, server, nil).Probe(t.Context())
	assertMediaError(t, err, core.MediaServerUnavailable)
}
