package outbound

import (
	"net/http"
	"testing"
)

// Some sites bind a session to the browser that began it. So its name can go to the site, and
// never to another host. Every other call says that it comes from Bloom.
func TestUserAgentOfABrowserGoesToTheOriginOnly(t *testing.T) {
	t.Parallel()
	for entered, want := range map[string]string{"A browser": "A browser", "": "Bloom"} {
		n := newNetwork()
		n.name("site.test", "10.0.0.5")
		n.name("cdn.test", "203.0.113.5")
		cdn := n.serve(t, "203.0.113.5:80", answer("x"))
		origin := n.serve(t, "10.0.0.5:80", redirect("http://cdn.test/f"))
		header := http.Header{}
		if entered != "" {
			header.Set("User-Agent", entered)
		}
		client := n.client(t, Policy{Address: "http://site.test", Hosts: []string{"cdn.test"}, Redirects: 1})
		if _, err := client.Get(t.Context(), Request{URL: "http://site.test/", Header: header, MaxBytes: 10}); err != nil {
			t.Fatal(err)
		}
		if got, other := origin.received()[0].header.Get("User-Agent"), cdn.received()[0].header.Get("User-Agent"); got != want || other != "Bloom" {
			t.Errorf("%q: the site got %q and the other host %q, want %q and Bloom", entered, got, other, want)
		}
	}
}
