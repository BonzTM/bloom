package outbound

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// network is a small internet: names with addresses, and servers behind them.
// It records each connection, so that a test can count them at a target.
//
// Connections are in memory, because the tables open thousands, and real ones would
// take the free ports of the machine from every other program. Only a test of the
// dialer itself uses newSocketNetwork.
type network struct {
	mu      sync.Mutex
	names   map[string][][]netip.Addr // each lookup takes the next answer, and the last one stays
	servers map[string]func(context.Context) (net.Conn, error)
	sockets bool
	dialed  []string
	lookups []string
	roots   *x509.CertPool
}

func newNetwork() *network {
	return &network{names: map[string][][]netip.Addr{}, servers: map[string]func(context.Context) (net.Conn, error){}, roots: x509.NewCertPool()}
}

// newSocketNetwork has real sockets behind its addresses.
func newSocketNetwork() *network {
	n := newNetwork()
	n.sockets = true
	return n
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

func (n *network) DialContext(ctx context.Context, _, address string) (net.Conn, error) {
	n.mu.Lock()
	n.dialed = append(n.dialed, address)
	connect, ok := n.servers[address]
	n.mu.Unlock()
	if !ok {
		return nil, errors.New("connection refused at " + address)
	}
	return connect(ctx)
}

// memoryListener hands the server one end of each connection that connect makes.
type memoryListener struct {
	connections chan net.Conn
	closed      chan struct{}
	once        sync.Once
}

func newMemoryListener() *memoryListener {
	return &memoryListener{connections: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *memoryListener) connect(ctx context.Context) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case l.connections <- server:
		return client, nil
	case <-l.closed:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (l *memoryListener) Accept() (net.Conn, error) {
	select {
	case connection := <-l.connections:
		return connection, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *memoryListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *memoryListener) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1} }

// listen puts handler behind address until the test ends. With a configuration, it
// speaks TLS.
func (n *network) listen(t *testing.T, address string, handler http.Handler, secure *tls.Config) {
	t.Helper()
	listener := n.listener(t, address)
	server := &http.Server{Handler: handler, TLSConfig: secure, ReadHeaderTimeout: time.Minute}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var err error
		if secure == nil {
			err = server.Serve(listener)
		} else {
			err = server.ServeTLS(listener, "", "")
		}
		if !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("the server behind %s ended: %v", address, err)
		}
	}()
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Errorf("close the server behind %s: %v", address, err)
		}
		<-done
	})
}

func (n *network) listener(t *testing.T, address string) net.Listener {
	t.Helper()
	if !n.sockets {
		listener := newMemoryListener()
		n.servers[address] = listener.connect
		return listener
	}
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	n.servers[address] = func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", listener.Addr().String())
	}
	return listener
}

// serve puts a server behind an address and records what arrives there.
func (n *network) serve(t *testing.T, address string, handler http.HandlerFunc) *site {
	t.Helper()
	s := &site{handler: handler}
	n.listen(t, address, s, nil)
	return s
}

// serveTLS does the same with a certificate for example.com and *.example.com.
func (n *network) serveTLS(t *testing.T, address string, handler http.HandlerFunc) *site {
	t.Helper()
	s := &site{handler: handler}
	n.listen(t, address, s, n.certificate(t))
	return s
}

// certificate returns the test certificate of httptest, and trusts it.
func (n *network) certificate(t *testing.T) *tls.Config {
	t.Helper()
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	n.roots.AddCert(server.Certificate())
	return &tls.Config{Certificates: server.TLS.Certificates, MinVersion: tls.VersionTLS12}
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

func secrets() []core.SecretText { return []core.SecretText{core.NewSecretText(testKey)} }
