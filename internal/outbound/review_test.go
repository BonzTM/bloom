package outbound

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// trickyKeys have characters that an encoding changes, or that look like one.
var trickyKeys = []string{
	"abcdef123456", "ABCdef/12+34=", "50%off", "100%", "%41bcdef", "a%2Bb%25c", "a+b c", "&k=v#?", "schlüssel-1", "%%25%",
}

// encode writes each byte of key with one of the given numbers of encodings, the
// next one from pick.
func encode(key string, pick func() int) string {
	var result strings.Builder
	for _, b := range []byte(key) {
		if levels := pick(); levels == 0 {
			result.WriteByte(b)
		} else {
			fmt.Fprintf(&result, "%%%s%02x", strings.Repeat("25", levels-1), b)
		}
	}
	return result.String()
}

func clientWithKey(t *testing.T, n *network, key string) *Client {
	t.Helper()
	return n.client(t, Policy{
		Address: "http://site.test", Hosts: []string{"cdn.test"}, Secrets: []core.SecretText{core.SecretText(key)}, Redirects: 5,
	})
}

// IX-10: a credential never reaches an allowed host, whatever it contains, however
// it is encoded, and whatever stands next to it. The guard may refuse the call.
func TestIX10NoEncodingHidesACredential(t *testing.T) {
	t.Parallel()
	arrived := 0
	for _, key := range trickyKeys {
		forms := []string{
			url.QueryEscape(key), url.PathEscape(key), url.QueryEscape(url.QueryEscape(key)), strings.ToUpper(url.QueryEscape(key)),
			encode(key, func() int { return 1 }), encode(key, func() int { return 3 }),
		}
		if _, err := url.Parse("http://cdn.test/?k=" + key); err == nil {
			forms = append(forms, key)
		}
		for _, form := range forms {
			for _, before := range []string{"", "%", "%2", "%25", "x%", "%zz"} {
				for _, place := range []string{"http://cdn.test/f?id=1&k=%s&z=2", "http://cdn.test/%s/f"} {
					link := strings.Replace(place, "%s", before+form, 1)
					for _, first := range []string{link, "http://site.test/"} {
						n := newNetwork()
						n.name("site.test", "10.0.0.5")
						n.name("cdn.test", "203.0.113.5")
						n.serve(t, "10.0.0.5:80", redirect(link))
						cdn := n.serve(t, "203.0.113.5:80", answer("file"))
						_, err := clientWithKey(t, n, key).Get(t.Context(), Request{URL: first, MaxBytes: limit})
						calls := cdn.received()
						if err == nil {
							arrived++
						}
						if len(calls) > 0 && calls[0].uri != "/f?id=1&z=2" {
							t.Errorf("key %q in %s: the allowed host got %s", key, link, calls[0].uri)
						}
					}
				}
			}
		}
	}
	if arrived == 0 {
		t.Error("control: no call reached the allowed host")
	}
}

func TestIX10OtherParametersStay(t *testing.T) {
	t.Parallel()
	n := newNetwork()
	client := clientWithKey(t, n, "abcdef123456")
	const link = "http://cdn.test/a%2Fb?sig=%25ab%2525+x&t=50%&abcdef=123456"
	got, refused := client.target(client.origin, link, false)
	if refused != nil || got.String() != link {
		t.Fatalf("got %v and %v, want the same address", got, refused)
	}
}

func FuzzHoldsSecret(f *testing.F) {
	for index, key := range trickyKeys {
		f.Add(key, uint64(index), "%", "41")
	}
	f.Fuzz(func(t *testing.T, key string, seed uint64, before, after string) {
		client, err := New(Policy{Address: "http://site.test", Secrets: []core.SecretText{core.SecretText(key)}})
		if err != nil || key == "" || len(key) > 100 || len(before)+len(after) > maxAddressBytes {
			return
		}
		random := rand.New(rand.NewPCG(seed, 1))
		text := before + encode(key, func() int { return random.IntN(4) }) + after
		if !client.holdsSecret(text) {
			t.Fatalf("key %q is not found in %q", key, text)
		}
	})
}

// slowResolver waits, and answers even when the call is over.
type slowResolver struct {
	*network
	asked, release chan struct{}
}

func (r slowResolver) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	close(r.asked)
	<-r.release
	return r.network.LookupNetIP(ctx, network, host)
}

// A canceled call opens no connection later. The transport detaches the context of
// the dialer from the call, so the guard has to connect them again.
func TestCanceledCallDoesNotConnectLater(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(context.CancelFunc){
		"canceled": func(cancel context.CancelFunc) { cancel() }, "over its limit": func(context.CancelFunc) {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n := newNetwork()
			n.name("site.test", "10.0.0.5", "10.0.0.6")
			resolver := slowResolver{n, make(chan struct{}), make(chan struct{})}
			client, err := New(Policy{
				Address: "http://site.test", Resolver: resolver, Dialer: n, Timeout: 200 * time.Millisecond,
			})
			if err != nil {
				t.Fatal(err)
			}
			returned := make(chan struct{})
			dial := client.transport.DialContext
			client.transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				defer close(returned)
				return dial(ctx, network, address)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			go func() { <-resolver.asked; end(cancel) }()
			if _, err = client.Get(ctx, Request{URL: "http://site.test/", MaxBytes: limit}); err == nil {
				t.Fatal("the call worked")
			}
			close(resolver.release)
			<-returned
			if len(n.dialed) != 0 {
				t.Fatalf("connected to %v after the end of the call", n.dialed)
			}
		})
	}
}

// IX-10: nobody can configure a sixth redirect.
func TestIX10RedirectsOfAPolicy(t *testing.T) {
	t.Parallel()
	for redirects, valid := range map[int]bool{-1: false, 0: true, 5: true, 6: false} {
		_, err := New(Policy{Address: "http://site.test", Redirects: redirects})
		if (err == nil) != valid || !valid && !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("%d redirects: %v", redirects, err)
		}
	}
}

// A body that arrives byte by byte ends at the limit of the call.
func TestSlowBodyEndsAtTheLimit(t *testing.T) {
	t.Parallel()
	n := newNetwork()
	n.name("site.test", "10.0.0.5")
	n.serve(t, "10.0.0.5:80", func(w http.ResponseWriter, r *http.Request) {
		for r.Context().Err() == nil {
			answer("a")(w, r)
			if err := http.NewResponseController(w).Flush(); err != nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	client := n.client(t, Policy{Address: "http://site.test", Timeout: 300 * time.Millisecond})
	started := time.Now()
	_, err := client.Get(t.Context(), Request{URL: "http://site.test/", MaxBytes: limit})
	if took := time.Since(started); reasonOf(t, err) != FailedTimeout || took > 5*time.Second {
		t.Fatalf("%v after %s", err, took)
	}
}

// A server that offers HTTP/2 and another address in Alt-Svc gets neither: each call
// is HTTP/1.1 on its own connection, and the dialer checked each one.
func TestNoConnectionWithoutACheck(t *testing.T) {
	t.Parallel()
	n := newNetwork()
	n.name("www.example.com", "10.0.0.5")
	var protocols []string
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		protocols = append(protocols, r.Proto)
		w.Header().Set("Alt-Svc", `h2="10.0.0.9:443", h3=":8443"`)
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)
	n.roots.AddCert(server.Certificate())
	n.servers["10.0.0.5:443"] = server.Listener.Addr().String()
	client := n.client(t, Policy{Address: "https://www.example.com"})
	for range 3 {
		if _, err := client.Get(t.Context(), Request{URL: "https://www.example.com/", MaxBytes: limit}); err != nil {
			t.Fatal(err)
		}
	}
	const once = "10.0.0.5:443 "
	if got := strings.Join(n.dialed, " ") + " "; got != strings.Repeat(once, 3) || len(n.lookups) != 3 {
		t.Errorf("dialed %s after %d lookups", got, len(n.lookups))
	}
	if got := strings.Join(protocols, " "); got != "HTTP/1.1 HTTP/1.1 HTTP/1.1" {
		t.Errorf("protocols %s", got)
	}
}

func TestCredentialLimits(t *testing.T) {
	t.Parallel()
	for name, row := range map[string]struct {
		key   string
		valid bool
	}{
		"longest": {strings.Repeat("%+", maxSecretBytes/2), true}, "too long": {strings.Repeat("a", maxSecretBytes+1), false},
		"no text": {"a\xff", true},
	} {
		_, err := New(Policy{Address: "http://site.test", Secrets: []core.SecretText{core.SecretText(row.key)}})
		if (err == nil) != row.valid {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// IX-11: a key of digits can stand in the port. The error must not repeat it.
func TestIX11KeyInAPortIsNotReported(t *testing.T) {
	t.Parallel()
	const key = "12345"
	n := newNetwork()
	client := clientWithKey(t, n, key)
	for _, link := range []string{
		"http://site.test:12345/", "https://site.test:12345/", "http://cdn.test:12345/", "http://new.test:12345/", "http://12345.test/",
	} {
		_, err := client.Get(t.Context(), Request{URL: link, MaxBytes: limit})
		if reasonOf(t, err) != RefusedSecret || strings.Contains(fmt.Sprintf("%v %#v", err, err), key) || len(n.dialed) != 0 {
			t.Errorf("%s: %v", link, err)
		}
	}
	_, err := client.Get(t.Context(), Request{URL: "http://site.test:54321/", MaxBytes: limit})
	if reasonOf(t, err) != RefusedPort || !strings.Contains(err.Error(), "site.test:54321") {
		t.Errorf("control: %v", err)
	}
}
