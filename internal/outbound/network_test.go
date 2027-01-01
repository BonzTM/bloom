package outbound

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

// network is a small internet: names with addresses, and servers behind them.
// It records each connection, so that a test can count them at a target.
type network struct {
	mu      sync.Mutex
	names   map[string][][]netip.Addr // each lookup takes the next answer, and the last one stays
	servers map[string]string         // address and port to the real listener
	dialed  []string
	lookups []string
	roots   *x509.CertPool
}

func newNetwork() *network {
	return &network{names: map[string][][]netip.Addr{}, servers: map[string]string{}, roots: x509.NewCertPool()}
}

// name adds the next answer of a lookup.
func (n *network) name(host string, addresses ...string) {
	answer := make([]netip.Addr, 0, len(addresses))
	for _, address := range addresses {
		answer = append(answer, netip.MustParseAddr(address))
	}
	n.names[host] = append(n.names[host], answer)
}

func (n *network) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.lookups = append(n.lookups, host)
	if literal, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{literal}, nil
	}
	answers := n.names[host]
	if len(answers) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	if len(answers) > 1 {
		n.names[host] = answers[1:]
	}
	return answers[0], nil
}

func (n *network) DialContext(ctx context.Context, protocol, address string) (net.Conn, error) {
	n.mu.Lock()
	n.dialed = append(n.dialed, address)
	listener, ok := n.servers[address]
	n.mu.Unlock()
	if !ok {
		return nil, errors.New("connection refused at " + address)
	}
	return (&net.Dialer{}).DialContext(ctx, protocol, listener)
}

// serve puts a server behind an address and records what arrives there.
func (n *network) serve(t *testing.T, address string, handler http.HandlerFunc) *site {
	t.Helper()
	s := &site{handler: handler}
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	n.servers[address] = server.Listener.Addr().String()
	return s
}

// serveTLS does the same with a certificate for example.com and *.example.com.
func (n *network) serveTLS(t *testing.T, address string, handler http.HandlerFunc) *site {
	t.Helper()
	s := &site{handler: handler}
	server := httptest.NewTLSServer(s)
	t.Cleanup(server.Close)
	n.roots.AddCert(server.Certificate())
	n.servers[address] = server.Listener.Addr().String()
	return s
}

func (n *network) client(t *testing.T, policy Policy) *Client {
	t.Helper()
	policy.Resolver, policy.Dialer = n, n
	client, err := New(policy)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	client.transport.TLSClientConfig.RootCAs = n.roots
	return client
}

type received struct {
	uri    string
	host   string
	header http.Header
}

type site struct {
	handler http.HandlerFunc
	mu      sync.Mutex
	calls   []received
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.calls = append(s.calls, received{uri: r.RequestURI, host: r.Host, header: r.Header.Clone()})
	s.mu.Unlock()
	s.handler(w, r)
}

func (s *site) received() []received {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]received(nil), s.calls...)
}

func answer(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if _, err := w.Write([]byte(body)); err != nil {
			panic(err)
		}
	}
}

func redirect(location string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", location)
		w.Header().Set("Set-Cookie", "session=from-the-origin")
		w.WriteHeader(http.StatusFound)
	}
}

const testKey = "K3y+Of/The Site"

func secrets() []core.SecretText { return []core.SecretText{testKey} }
