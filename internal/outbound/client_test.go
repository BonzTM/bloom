package outbound

import (
	"compress/gzip"
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const limit = 1 << 20

func reasonOf(t *testing.T, err error) Reason {
	t.Helper()
	if err == nil {
		return ""
	}
	refused, ok := errors.AsType[*Error](err)
	if !ok {
		t.Fatalf("error %T is not an *Error: %v", err, err)
	}
	return refused.Reason
}

// other is one row of the second table of spec 0004, as a link and as a redirect.
type other struct {
	name   string
	link   string
	setup  func(*network)
	want   Reason
	target string // where a connection must not arrive
}

func refusedRows() []other {
	return []other{
		{
			name: "a public host without permission", link: "http://new.test/f", want: RefusedHost, target: "203.0.113.9:80",
			setup: func(n *network) { n.name("new.test", "203.0.113.9") },
		},
		{
			name: "a private host", link: "http://files.test/f", want: RefusedPrivate, target: "10.0.0.9:80",
			setup: func(n *network) { n.name("files.test", "10.0.0.9") },
		},
		{name: "a private address", link: "http://10.0.0.9/f", want: RefusedPrivate, target: "10.0.0.9:80"},
		{name: "the IPv6 form of a private address", link: "http://[::ffff:10.0.0.9]/f", want: RefusedPrivate, target: "10.0.0.9:80"},
		{
			name: "a name with the IPv6 form of a private address", link: "http://files.test/f", want: RefusedPrivate, target: "10.0.0.9:80",
			setup: func(n *network) { n.name("files.test", "::ffff:10.0.0.9") },
		},
		{
			name: "one public and one private address", link: "http://files.test/f", want: RefusedPrivate, target: "203.0.113.5:80",
			setup: func(n *network) { n.name("files.test", "203.0.113.5", "10.0.0.9") },
		},
		{name: "another port of the origin", link: "http://site.test:8080/f", want: RefusedPort, target: "10.0.0.5:8080"},
		{name: "HTTPS on the host of the origin", link: "https://site.test/f", want: RefusedUseHTTPS, target: "10.0.0.5:443"},
		{name: "another port behind a final dot", link: "http://SITE.test.:8080/f", want: RefusedPort, target: "10.0.0.5:8080"},
		{name: "loopback", link: "http://127.0.0.1/f", want: RefusedForbidden, target: "127.0.0.1:80"},
		{
			name: "a name for loopback", link: "http://files.test/f", want: RefusedForbidden, target: "127.0.0.1:80",
			setup: func(n *network) { n.name("files.test", "127.0.0.1") },
		},
		{name: "link-local", link: "http://[fe80::1]/f", want: RefusedForbidden, target: "[fe80::1]:80"},
		{name: "cloud metadata", link: "http://169.254.169.254/f", want: RefusedForbidden, target: "169.254.169.254:80"},
		{name: "a file", link: "file:///etc/passwd", want: RefusedAddress},
		{name: "a magnet link without permission", link: "magnet:?xt=urn:btih:1", want: RefusedAddress},
	}
}

// IX-10: a refused link or redirect makes no connection at its target.
func TestIX10RefusedTargetsGetNoConnection(t *testing.T) {
	t.Parallel()
	for _, row := range refusedRows() {
		for _, way := range []string{"link", "redirect"} {
			t.Run(row.name+"/"+way, func(t *testing.T) {
				t.Parallel()
				n := newSocketNetwork()
				n.name("site.test", "10.0.0.5")
				if row.setup != nil {
					row.setup(n)
				}
				trap := n.serve(t, row.target, answer("trap"))
				origin := n.serve(t, "10.0.0.5:80", redirect(row.link))
				client := n.client(t, Policy{Address: "http://site.test", Hosts: []string{"files.test"}, Redirects: 5})
				first, calls := row.link, 0
				if way == "redirect" {
					first, calls = "http://site.test/start", 1
				}
				_, err := client.Get(t.Context(), Request{URL: first, MaxBytes: limit})
				if got := reasonOf(t, err); got != row.want {
					t.Fatalf("reason %q, want %q", got, row.want)
				}
				if slices.Contains(n.dialed, row.target) || len(trap.received()) != 0 {
					t.Fatalf("a connection reached %s: %v", row.target, n.dialed)
				}
				if got := len(origin.received()); got != calls {
					t.Fatalf("the origin got %d calls, want %d", got, calls)
				}
			})
		}
	}
}

// IX-10: an allowed host serves the file without any credential or cookie. The
// control is the same call at the origin, which gets all of them.
func TestIX10AllowedHostGetsNoCredential(t *testing.T) {
	t.Parallel()
	encoded := url.QueryEscape(testKey)
	twice := url.QueryEscape(encoded)
	links := map[string]string{
		"plain":           "http://user:pass@cdn.test/f?id=7&apikey=" + encoded + "&sig=a%2Fb%253D",
		"encoded twice":   "http://cdn.test/f?id=7&apikey=" + twice + "&sig=a%2Fb%253D",
		"next to garbage": "http://cdn.test/f?id=7&k=" + strings.ToLower(encoded) + "%zz&sig=a%2Fb%253D",
	}
	for name, link := range links {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n := newNetwork()
			n.name("site.test", "10.0.0.5")
			n.name("cdn.test", "203.0.113.5")
			cdn := n.serve(t, "203.0.113.5:80", answer("the file"))
			origin := n.serve(t, "10.0.0.5:80", redirect(link))
			client := n.client(t, Policy{
				Address: "http://site.test", Hosts: []string{"CDN.test"}, Secrets: secrets(), Redirects: 5,
			})
			header := http.Header{"X-Api-Key": {testKey}, "Cookie": {"session=1"}, "Authorization": {"Basic x"}}
			response, err := client.Get(t.Context(), Request{
				URL: "http://site.test/start?apikey=" + encoded, Header: header, MaxBytes: limit,
			})
			if err != nil || string(response.Body) != "the file" {
				t.Fatalf("got %q and %v, want the file", response.Body, err)
			}
			atOrigin := origin.received()
			if len(atOrigin) != 1 || !strings.Contains(atOrigin[0].uri, encoded) ||
				atOrigin[0].header.Get("X-Api-Key") != testKey || atOrigin[0].header.Get("Cookie") == "" {
				t.Fatalf("control: the origin got %+v, want the credential", atOrigin)
			}
			assertNoCredential(t, cdn.received())
		})
	}
}

func assertNoCredential(t *testing.T, calls []received) {
	t.Helper()
	if len(calls) != 1 || calls[0].uri != "/f?id=7&sig=a%2Fb%253D" || calls[0].host != "cdn.test" {
		t.Fatalf("the allowed host got %+v, want the address without the key", calls)
	}
	// Anything that a later change adds must be a decision, so the list is closed.
	for name := range calls[0].header {
		if name != "User-Agent" && name != "Accept-Encoding" && name != "Connection" {
			t.Errorf("the allowed host got the header %s: %q", name, calls[0].header[name])
		}
	}
}

func TestIX10CredentialElsewhereInAnAddressIsRefused(t *testing.T) {
	t.Parallel()
	const key = "abcdef123456"
	for _, link := range []string{
		"http://cdn.test/" + key + "/f", "http://cdn.test/%61bcdef123456/f", "http://" + key + ".cdn.test/f",
		"http://cdn.test/%2525252525252525252525252541/f",
	} {
		n := newNetwork()
		n.name("site.test", "10.0.0.5")
		n.serve(t, "10.0.0.5:80", redirect(link))
		client := n.client(t, Policy{
			Address: "http://site.test", Hosts: []string{"cdn.test"}, Secrets: []core.SecretText{core.NewSecretText(key)}, Redirects: 5,
		})
		_, err := client.Get(t.Context(), Request{URL: "http://site.test/", MaxBytes: limit})
		if reasonOf(t, err) != RefusedSecret || strings.Contains(err.Error(), key) {
			t.Errorf("%s: %v", link, err)
		}
		if len(n.lookups) != 1 {
			t.Errorf("%s: looked up %v", link, n.lookups)
		}
	}
}

// IX-10: the address of a site may be private, but never this machine or metadata.
func TestIX10AddressOfTheOrigin(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name, host string
		addresses  []string
		want       Reason
	}{
		{"private", "site.test", []string{"10.0.0.5"}, ""},
		{"public", "site.test", []string{"203.0.113.5"}, ""},
		{"the IPv6 form of a private address", "[::ffff:10.0.0.5]", nil, ""},
		{"a name for loopback", "site.test", []string{"127.0.0.1"}, RefusedForbidden},
		{"private and loopback", "site.test", []string{"10.0.0.5", "::1"}, RefusedForbidden},
		{"metadata", "site.test", []string{"100.100.100.200"}, RefusedForbidden},
		{"no address", "site.test", []string{}, FailedUnreachable},
		{"unknown name", "unknown.test", nil, FailedUnreachable},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			n := newSocketNetwork()
			if row.addresses != nil {
				n.name(row.host, row.addresses...)
			}
			n.serve(t, "10.0.0.5:80", answer("ok"))
			n.serve(t, "203.0.113.5:80", answer("ok"))
			client := n.client(t, Policy{Address: "http://" + row.host})
			_, err := client.Get(t.Context(), Request{URL: "http://" + row.host + "/", MaxBytes: limit})
			if got := reasonOf(t, err); got != row.want {
				t.Fatalf("reason %q, want %q", got, row.want)
			}
			if row.want != "" && len(n.dialed) != 0 {
				t.Fatalf("connected to %v", n.dialed)
			}
		})
	}
}

// IX-10: a name that turns private after the check does not move the connection,
// and the next call checks again.
func TestIX10ChangedNameIsCheckedForEachConnection(t *testing.T) {
	t.Parallel()
	n := newSocketNetwork()
	n.name("site.test", "10.0.0.5")
	n.name("cdn.test", "203.0.113.5")
	n.name("cdn.test", "10.0.0.9")
	n.serve(t, "203.0.113.5:80", answer("public"))
	trap := n.serve(t, "10.0.0.9:80", answer("private"))
	client := n.client(t, Policy{Address: "http://site.test", Hosts: []string{"cdn.test"}})
	request := Request{URL: "http://cdn.test/f", MaxBytes: limit}
	first, err := client.Get(t.Context(), request)
	if err != nil || string(first.Body) != "public" || len(n.lookups) != 1 {
		t.Fatalf("first call: %q, %v, lookups %v", first.Body, err, n.lookups)
	}
	_, err = client.Get(t.Context(), request)
	if reasonOf(t, err) != RefusedPrivate || len(trap.received()) != 0 {
		t.Fatalf("second call: %v, %d calls at the private address", err, len(trap.received()))
	}
}

func TestIX10HTTPAfterHTTPSIsRefused(t *testing.T) {
	t.Parallel()
	n := newNetwork()
	n.name("www.example.com", "10.0.0.5")
	n.name("cdn.example.com", "203.0.113.5")
	n.name("plain.test", "10.0.0.6")
	origin := n.serveTLS(t, "10.0.0.5:443", redirect("http://cdn.example.com/f"))
	secure := n.serveTLS(t, "203.0.113.5:443", redirect("http://plain.test/back"))
	trap := n.serve(t, "203.0.113.5:80", answer("trap"))
	plainOrigin := n.serve(t, "10.0.0.6:80", redirect("https://cdn.example.com/f"))

	hosts := []string{"cdn.example.com"}
	client := n.client(t, Policy{Address: "https://www.example.com", Hosts: hosts, Redirects: 5})
	for _, first := range []string{"https://www.example.com/", "http://cdn.example.com/f"} {
		_, err := client.Get(t.Context(), Request{URL: first, MaxBytes: limit})
		if reasonOf(t, err) != RefusedDowngrade {
			t.Errorf("%s: %v", first, err)
		}
	}
	// HTTP to HTTPS is allowed, and then back to the HTTP origin is not.
	client = n.client(t, Policy{Address: "http://plain.test", Hosts: hosts, Redirects: 5})
	_, err := client.Get(t.Context(), Request{URL: "http://plain.test/", MaxBytes: limit})
	if reasonOf(t, err) != RefusedDowngrade {
		t.Errorf("back to HTTP: %v", err)
	}
	if len(origin.received()) != 1 || len(secure.received()) != 1 || len(plainOrigin.received()) != 1 || len(trap.received()) != 0 {
		t.Errorf("calls: %d, %d, %d, and %d at the trap", len(origin.received()), len(secure.received()),
			len(plainOrigin.received()), len(trap.received()))
	}
}

// IX-10: five redirects pass and the sixth does not. Without permission none does.
func TestIX10RedirectLimit(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		allowed, sent, calls int
		want                 Reason
	}{{5, 5, 6, ""}, {5, 6, 6, RefusedRedirects}, {0, 1, 1, RefusedRedirects}} {
		n := newNetwork()
		n.name("site.test", "10.0.0.5")
		left := row.sent
		origin := n.serve(t, "10.0.0.5:80", func(w http.ResponseWriter, r *http.Request) {
			if left == 0 {
				answer("end")(w, r)
				return
			}
			left--
			redirect("next")(w, r)
		})
		client := n.client(t, Policy{Address: "http://site.test", Redirects: row.allowed})
		_, err := client.Get(t.Context(), Request{URL: "http://site.test/", MaxBytes: limit})
		if got := reasonOf(t, err); got != row.want || len(origin.received()) != row.calls {
			t.Errorf("%+v: reason %q after %d calls", row, got, len(origin.received()))
		}
	}
}

func TestIX10RedirectToMagnetLink(t *testing.T) {
	t.Parallel()
	const link = "magnet:?xt=urn:btih:1&tr=http%3A%2F%2Ftracker.test%2Fpasskey"
	n := newNetwork()
	n.name("site.test", "10.0.0.5")
	n.serve(t, "10.0.0.5:80", redirect(link))
	client := n.client(t, Policy{Address: "http://site.test", Redirects: 5, Magnet: true})
	response, err := client.Get(t.Context(), Request{URL: "http://site.test/", MaxBytes: limit})
	if err != nil || response.Magnet.Reveal() != link {
		t.Fatalf("got %q and %v", response.Magnet.Reveal(), err)
	}
}

func TestAnswerLimits(t *testing.T) {
	t.Parallel()
	n := newNetwork()
	n.name("site.test", "10.0.0.5")
	n.serve(t, "10.0.0.5:80", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/exact":
			answer(strings.Repeat("a", 1000))(w, r)
		case "/over":
			answer(strings.Repeat("a", 1001))(w, r)
		case "/zip":
			w.Header().Set("Content-Encoding", "gzip")
			writer := gzip.NewWriter(w)
			if _, err := writer.Write(make([]byte, 100_000)); err != nil {
				return // The client stops reading at its limit.
			}
			_ = writer.Close()
		default:
			<-r.Context().Done()
		}
	})
	client := n.client(t, Policy{Address: "http://site.test", Timeout: time.Minute})
	impatient := n.client(t, Policy{Address: "http://site.test", Timeout: 200 * time.Millisecond})
	started := time.Now()
	for path, want := range map[string]Reason{
		"/exact": "", "/over": FailedTooLarge, "/zip": FailedTooLarge, "/never": FailedTimeout,
	} {
		caller := client
		if want == FailedTimeout {
			caller = impatient
		}
		_, err := caller.Get(t.Context(), Request{URL: "http://site.test" + path, MaxBytes: 1000})
		if got := reasonOf(t, err); got != want {
			t.Errorf("%s: reason %q, want %q", path, got, want)
		}
	}
	if took := time.Since(started); took > 30*time.Second {
		t.Errorf("the site that never answers took %s, want the limit of the policy", took)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := client.Get(canceled, Request{URL: "http://site.test/never", MaxBytes: 1000})
	if reasonOf(t, err) != FailedCanceled || !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
}

func TestNewRefusesAddresses(t *testing.T) {
	t.Parallel()
	for _, address := range []string{
		"", "site.test", "ftp://site.test", "http://site.test/api?apikey=" + leakKey, "http://" + leakKey + "@site.test",
		"http://site.test/%zz" + leakKey, "http://127.0.0.1", "http://[::1]", "http://169.254.169.254",
		"http://[64:ff9b::7f00:1]", "http://[fe80::1%25eth0]", "http://bücher.test",
	} {
		_, err := New(Policy{Address: address})
		if err == nil || strings.Contains(err.Error(), leakKey) {
			t.Errorf("New(%q) = %v, want an error without the key", address, err)
		}
	}
	if _, err := New(Policy{Address: "https://site.test/api"}); err != nil {
		t.Errorf("control: %v", err)
	}
}

// IX-10 on real private addresses: the guard uses the resolver and the sockets of
// this machine. The control shows that the refused server answers.
func TestIX10RealPrivateAddress(t *testing.T) {
	t.Parallel()
	address := privateAddress(t)
	origin, other := listen(t, address), listen(t, address)
	client, err := New(Policy{Address: origin.url, Hosts: []string{address}, Redirects: 5})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.Get(t.Context(), Request{URL: origin.url, MaxBytes: limit}); err != nil || len(origin.received()) != 1 {
		t.Fatalf("the private origin: %v, %d calls", err, len(origin.received()))
	}
	// The same server under its IPv6 form, as another host of a public site.
	_, port, err := net.SplitHostPort(strings.TrimPrefix(other.url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	mapped := "http://[::ffff:" + address + "]:" + port
	public, err := New(Policy{Address: "http://203.0.113.5", Hosts: []string{address}})
	if err != nil {
		t.Fatal(err)
	}
	for _, refused := range []struct {
		client *Client
		link   string
		want   Reason
	}{{client, other.url, RefusedPort}, {client, mapped, RefusedPort}, {public, other.url, RefusedPrivate}, {public, mapped, RefusedPrivate}} {
		_, err = refused.client.Get(t.Context(), Request{URL: refused.link, MaxBytes: limit})
		if reasonOf(t, err) != refused.want {
			t.Errorf("%s: %v, want %s", refused.link, err, refused.want)
		}
	}
	if got := other.connections.Load(); got != 0 {
		t.Fatalf("the refused server got %d connections", got)
	}
	control, err := New(Policy{Address: other.url})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := control.Get(t.Context(), Request{URL: mapped, MaxBytes: limit}); err != nil || other.connections.Load() != 1 {
		t.Fatalf("control: %v, %d connections", err, other.connections.Load())
	}
}

// privateAddress finds an IPv4 address of this machine in a private network.
func privateAddress(t *testing.T) string {
	t.Helper()
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range addresses {
		prefix, err := netip.ParsePrefix(address.String())
		if err == nil && prefix.Addr().Is4() && prefix.Addr().IsPrivate() {
			return prefix.Addr().String()
		}
	}
	t.Skip("this machine has no private IPv4 address")
	return ""
}

// A redirect is a new call (ADR 0013), so the caller can stop before it.
func TestAdmitIsAskedBeforeEachRedirect(t *testing.T) {
	t.Parallel()
	n := newNetwork()
	n.name("site.test", "10.0.0.5")
	origin := n.serve(t, "10.0.0.5:80", redirect("next"))
	stopped, asked := errors.New("stopped"), 0
	client := n.client(t, Policy{Address: "http://site.test", Redirects: 5, Admit: func(context.Context) error {
		if asked++; asked == 3 {
			return stopped
		}
		return nil
	}})
	_, err := client.Get(t.Context(), Request{URL: "http://site.test/", MaxBytes: limit})
	if reasonOf(t, err) != RefusedStopped || !errors.Is(err, stopped) {
		t.Errorf("Get = %v, want %s", err, RefusedStopped)
	}
	if calls := len(origin.received()); calls != 3 || asked != 3 {
		t.Errorf("%d calls and %d questions, want the first call and two redirects", calls, asked)
	}
}

// A module can go off between two calls of one task, so each of them asks its gate.
func TestTheGateStartsEachCall(t *testing.T) {
	t.Parallel()
	n := newNetwork()
	n.name("site.test", "10.0.0.5")
	origin := n.serve(t, "10.0.0.5:80", answer("done"))
	gate := &countingGate{open: 2, refusal: core.ErrModuleOff}
	client := n.client(t, Policy{Address: "http://site.test", Gate: gate})
	get := Request{URL: "http://site.test/", MaxBytes: limit}
	if response, err := client.Get(t.Context(), get); err != nil || string(response.Body) != "done" {
		t.Fatalf("Get = %+v, %v", response, err)
	}
	post := Post{URL: "http://site.test/", ContentType: "text/plain", Body: []byte("a"), MaxBytes: limit}
	if _, err := client.Post(t.Context(), post); err != nil {
		t.Fatal(err)
	}
	_, err := client.Post(t.Context(), post)
	failed, ok := errors.AsType[*Error](err)
	if !ok || failed.Reason != RefusedStopped || failed.Arrived || !errors.Is(err, core.ErrModuleOff) {
		t.Errorf("Post = %v, want %s", err, RefusedStopped)
	}
	if calls := len(origin.received()); calls != 2 {
		t.Errorf("%d calls arrived, want 2", calls)
	}
	// The end of the time of the gate ends a call, and not the one of the caller.
	gate.open, gate.ended = 3, true
	if _, err := client.Get(t.Context(), get); err == nil {
		t.Error("a call went on after its time")
	}
}

type countingGate struct {
	asked, open int
	refusal     error
	ended       bool
}

func (g *countingGate) Do(ctx context.Context, call func(context.Context) error) error {
	if g.asked++; g.asked > g.open && !g.ended {
		return g.refusal
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if g.ended {
		cancel()
	}
	return call(ctx)
}

func TestIsFrom(t *testing.T) {
	t.Parallel()
	for answered, want := range map[string]bool{
		"https://site.test/a?b=c": true, "https://SITE.test:443/": true,
		"https://files.site.test/": false, "http://site.test/": false, "https://site.test:8443/": false, "": false, "://": false,
	} {
		if got := (Response{Address: core.NewSecretText(answered)}).IsFrom("https://site.test/path/"); got != want {
			t.Errorf("%q: %t, want %t", answered, got, want)
		}
	}
}
