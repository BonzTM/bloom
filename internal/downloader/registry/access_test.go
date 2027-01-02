package registry_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/downloader/qbittorrent"
	"github.com/BonzTM/bloom/internal/downloader/registry"
)

// answering is qBittorrent at the other end of the real client. before runs at each call,
// with its number.
type answering struct {
	server *httptest.Server
	mu     sync.Mutex
	paths  []string
	before func(call int)
}

func newAnswering(t *testing.T) *answering {
	t.Helper()
	a := &answering{}
	a.server = httptest.NewServer(a)
	t.Cleanup(a.server.Close)
	return a
}

func (a *answering) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	a.paths = append(a.paths, r.URL.Path)
	call := len(a.paths)
	a.mu.Unlock()
	if a.before != nil {
		a.before(call)
	}
	body := map[string]string{
		"/api/v2/app/version": "v5.3.2", "/api/v2/app/preferences": `{"merge_trackers":false,"save_path":"/d"}`, "/api/v2/torrents/categories": `{"tv":{"savePath":""}}`,
	}[r.URL.Path]
	switch {
	case r.URL.Path == "/api/v2/auth/login":
		w.Header().Set("Set-Cookie", "QBT_SID_8080=1; path=/")
		body = "Ok."
	case r.Header.Get("Cookie") == "":
		w.WriteHeader(http.StatusForbidden)
		body = "Forbidden"
	}
	if _, err := io.WriteString(w, body); err != nil {
		return // Bloom is gone.
	}
}

func (*answering) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("10.0.0.5")}, nil
}

func (a *answering) DialContext(ctx context.Context, network, _ string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, network, a.server.Listener.Addr().String())
}

// service is a new process whose clients are the real ones for qBittorrent.
func (a *answering) service(t *testing.T, h *harness) *registry.Service {
	t.Helper()
	service, err := registry.NewService(registry.Dependencies{
		Store: h.store, Cipher: h.cipher, Clock: fixedClock{}, Gate: gate{},
		Enabled: func(context.Context) (bool, error) { return true, nil },
		NewClient: func(client core.RegisteredDownloadClient, credential core.SecretText, access registry.Access) (registry.Client, error) {
			return qbittorrent.New(qbittorrent.Config{
				Address: client.Address, Username: client.Username, Password: credential, Gate: access, Login: access.Login, Resolver: a, Dialer: a,
			})
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

// Somebody deletes or changes the client while a check is under way. The check makes no
// further call, and above all does not sign in.
func TestACheckEndsWhenTheRecordIsGoneOrChanged(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		call   int // in which the change happens
		change func(*memoryStore, string)
		want   error
	}{
		"deleted before the login": {1, func(s *memoryStore, id string) { delete(s.rows, id) }, core.ErrNotFound},
		"deleted after the login":  {3, func(s *memoryStore, id string) { delete(s.rows, id) }, core.ErrNotFound},
		"changed before the login": {1, func(s *memoryStore, id string) { row := s.rows[id]; row.Revision++; s.rows[id] = row }, core.ErrDownloadClientChanged},
	} {
		h := newHarness(t)
		client := h.create(t)
		remote := newAnswering(t)
		if err := remote.service(t, h).CheckConnection(t.Context(), client.ID); err != nil || len(remote.paths) != 5 {
			t.Fatalf("%s: control: %v, calls %q", name, err, remote.paths)
		}
		remote.paths = nil
		remote.before = func(call int) {
			if call == test.call {
				h.store.mu.Lock()
				defer h.store.mu.Unlock()
				test.change(h.store, client.ID)
			}
		}
		err := remote.service(t, h).CheckConnection(t.Context(), client.ID)
		if !errors.Is(err, test.want) || len(remote.paths) != test.call {
			t.Errorf("%s: %v, calls %q", name, err, remote.paths)
		}
		if _, isClient := errors.AsType[*core.DownloadClientError](err); isClient {
			t.Errorf("%s: it counts as a failure of the client: %v", name, err)
		}
	}
}
