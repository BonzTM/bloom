package newznab

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	siteAddress = "10.0.0.5:80"
	testKey     = "leaky0123456789"
	encodedKey  = "%6Ceaky0123456789"
)

// world leads invented names and addresses to test servers, and records each
// connection that the client opens.
type world struct {
	mu      sync.Mutex
	names   map[string][]string
	servers map[string]string
	dialed  []string
}

func newWorld() *world {
	return &world{names: map[string][]string{"site.test": {"10.0.0.5"}}, servers: map[string]string{}}
}

func (w *world) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if literal, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{literal}, nil
	}
	result := make([]netip.Addr, 0, len(w.names[host]))
	for _, address := range w.names[host] {
		result = append(result, netip.MustParseAddr(address))
	}
	return result, nil
}

func (w *world) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.dialed = append(w.dialed, address)
	if w.servers[address] == "" {
		return nil, errors.New("nothing listens at " + address)
	}
	return (&net.Dialer{}).DialContext(ctx, network, w.servers[address])
}

type calls struct {
	mu       sync.Mutex
	received []*http.Request
}

func (c *calls) all() []*http.Request {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]*http.Request(nil), c.received...)
}

func (w *world) serve(t *testing.T, address string, handler http.HandlerFunc) *calls {
	t.Helper()
	record := &calls{}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, r *http.Request) {
		record.mu.Lock()
		record.received = append(record.received, r.Clone(context.Background()))
		record.mu.Unlock()
		handler(writer, r)
	}))
	t.Cleanup(server.Close)
	w.servers[address] = server.Listener.Addr().String()
	return record
}

func (w *world) client(t *testing.T, protocol core.IndexerProtocol, hosts ...string) *Client {
	t.Helper()
	client, err := New(Config{
		Protocol: protocol, Address: "http://site.test", APIKey: core.NewSecretText(testKey), Hosts: hosts, Resolver: w, Dialer: w,
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func send(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	if _, err := w.Write([]byte(body)); err != nil {
		t.Logf("the client stopped reading: %v", err)
	}
}

// page answers every call with one body.
func page(t *testing.T, status int, body string) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		send(t, w, body)
	}
}

func feed(items ...string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0" xmlns:newznab="http://www.newznab.com/DTD/2010/feeds/attributes/">` +
		`<channel><title>site</title><link>http://site.test/</link>` + strings.Join(items, "\n") + `</channel></rss>`
}

func goodItem(number int) string {
	return fmt.Sprintf(`<item><title>Movie %d &amp; more</title><guid>id-%d</guid><link>http://site.test/get/%d</link>`+
		`<enclosure url="http://site.test/nzb/%d" length="%d" type="application/x-nzb"/></item>`, number, number, number, number, 1000+number)
}

func kindOf(t *testing.T, err error) core.IndexerErrorKind {
	t.Helper()
	if err == nil {
		return ""
	}
	failed, ok := errors.AsType[*core.IndexerError](err)
	if !ok {
		t.Fatalf("error %T: %v", err, err)
	}
	return failed.Kind
}

var textQuery = core.IndexerQuery{Mode: core.IndexerSearchText, Text: "movie"}
