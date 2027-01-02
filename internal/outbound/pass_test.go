package outbound

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	proof   = "proof-0123456789"
	chrome  = "Mozilla/5.0 Chrome/143"
	session = "session-0123456789"
)

func passOfTest() Pass {
	return Pass{Browser: chrome, Cookies: []Cookie{{Name: "cf_clearance", Value: proof, Path: "/"}}}
}

func atCookieNow() time.Time { return cookieNow }

// SD-9: the cookies and the browser of a pass go to the origin only, beside the session and in
// the place of an old proof in it. They take the name that the definition asks for.
func TestSD9PassGoesToTheOriginOnly(t *testing.T) {
	t.Parallel()
	const own = "Agent of the definition"
	for name, test := range map[string]struct {
		pasted, header, want, browser string
		pass                          Pass
	}{
		"without a pass": {"uid=7; session=" + session + "; cf_clearance=old", "", "uid=7; session=" + session + "; cf_clearance=old", own, Pass{}},
		"beside a session, without its old proof": {"uid=7; session=" + session + "; cf_clearance=old; __cf_bm=old", "", "uid=7; session=" + session + "; cf_clearance=" + proof, chrome, passOfTest()},
		"for a site without a session":            {"", "", "cf_clearance=" + proof, chrome, passOfTest()},
		"beside a cookie of the definition":       {"", "lang=en", "lang=en; cf_clearance=" + proof, chrome, passOfTest()},
		"a browser without a cookie":              {"", "", "", chrome, Pass{Browser: chrome}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			n := newNetwork()
			n.name("site.test", "10.0.0.5")
			n.name("files.test", "203.0.113.5")
			got := map[string][2]string{}
			record := func(next http.HandlerFunc) http.HandlerFunc {
				return func(w http.ResponseWriter, r *http.Request) {
					got[r.Host] = [2]string{r.Header.Get("Cookie"), r.Header.Get("User-Agent")}
					next(w, r)
				}
			}
			n.serve(t, "10.0.0.5:80", record(redirect("http://files.test/1")))
			n.serve(t, "203.0.113.5:80", record(answer("done")))
			policy := Policy{Address: "http://site.test", Hosts: []string{"files.test"}, Redirects: 5}
			if test.pasted != "" {
				policy.Cookies = NewCookies(PastedCookies(test.pasted), atCookieNow)
			}
			client := n.client(t, policy)
			client.UsePass(test.pass, atCookieNow)
			header := http.Header{"User-Agent": {own}}
			if test.header != "" {
				header.Set("Cookie", test.header)
			}
			if _, err := client.Get(t.Context(), Request{URL: "/", Header: header, MaxBytes: limit}); err != nil {
				t.Fatal(err)
			}
			if got["site.test"] != [2]string{test.want, test.browser} || got["files.test"] != [2]string{"", "Bloom"} {
				t.Errorf("the site got %q and the other host %q, want %q of %q, and nothing", got["site.test"], got["files.test"], test.want, test.browser)
			}
		})
	}
}

// What the origin sets for the check changes the pass, and what it sets for itself changes the
// session. Neither gets into the other one. Each value is a secret from then on.
func TestSD9PassAndSessionStayApart(t *testing.T) {
	t.Parallel()
	n := newNetwork()
	n.name("site.test", "10.0.0.5")
	n.serve(t, "10.0.0.5:80", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Set-Cookie", "cf_clearance=newer-proof-0123; Path=/")
		w.Header().Add("Set-Cookie", "session=newer-session-01; Path=/")
		answer("done")(w, r)
	})
	jar := NewCookies(PastedCookies("session="+session), atCookieNow)
	client := n.client(t, Policy{Address: "http://site.test", Cookies: jar})
	values := func(cookies []Cookie) (found []string) {
		for _, one := range cookies {
			found = append(found, one.Name+"="+one.Value)
		}
		return found
	}
	call := func() {
		t.Helper()
		if _, err := client.Get(t.Context(), Request{URL: "/", MaxBytes: limit}); err != nil {
			t.Fatal(err)
		}
	}
	client.UsePass(passOfTest(), atCookieNow)
	if !client.HoldsSecret("http://other.test/?a=" + proof) {
		t.Error("the proof is no secret")
	}
	call()
	pass, changed := client.Pass()
	kept, _ := jar.Kept()
	if !changed || pass.Browser != chrome || !slices.Equal(values(pass.Cookies), []string{"cf_clearance=newer-proof-0123"}) || !slices.Equal(values(kept), []string{"session=newer-session-01"}) {
		t.Errorf("the pass has %q (%t), and the session %q", values(pass.Cookies), changed, values(kept))
	}
	if !client.HoldsSecret("newer-proof-0123") || !client.HoldsSecret("newer-session-01") {
		t.Error("a new value is no secret")
	}
	client.UsePass(pass, atCookieNow)
	call()
	if _, changed = client.Pass(); changed {
		t.Error("the same cookie again changed the pass")
	}
}

// A page whose address has a credential in any part is never for somebody else.
func TestSD9SecretsInAnAddress(t *testing.T) {
	t.Parallel()
	client, err := New(Policy{Address: "https://site.test/forum", Secrets: []core.SecretText{core.NewSecretText("0123456789abcdef"), core.NewSecretText("pin42")}})
	if err != nil {
		t.Fatal(err)
	}
	for address, want := range map[string]bool{
		"https://site.test/forum/list.php?q=a+film":           false,
		"https://site.test/forum/list.php?q=pin4":             false,
		"https://site.test/rss/0123456789abcdef/list":         true,
		"https://site.test/rss/0123456789ABCDEF/list":         true,
		"https://site.test/rss/%30123456789abcdef":            true,
		"https://site.test/list.php?passkey=0123456789abcdef": true,
		"https://site.test/list.php?a=x0123456789abcdefx":     true,
		"https://site.test/pin42/list":                        true,
		"https://site.test/list.php?q=a&pin=pin42":            true,
		"https://site.test/list.php#0123456789abcdef":         true,
		"https://other.test/":                                 true,
		"http://%zz":                                          true,
	} {
		if got := client.HoldsSecretInAddress(address); got != want {
			t.Errorf("%s: %t, want %t", address, got, want)
		}
	}
}
