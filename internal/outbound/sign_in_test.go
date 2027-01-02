package outbound

import (
	"io"
	"net/http"
	"slices"
	"testing"
)

// signInCall is what a server got.
type signInCall struct{ method, uri, cookie, body string }

// SD-5: the password goes to the origin, once. The cookies of a redirect count, and what
// follows is a GET without the password, also at an allowed host, which gets no cookie.
func TestSD5SignIn(t *testing.T) {
	t.Parallel()
	const password = "user=me&password=s3cret-password"
	for name, test := range map[string]struct {
		status            int
		location, address string
		want              Reason
		origin, other     []signInCall
	}{
		"a page": {status: http.StatusOK, origin: []signInCall{{"POST", "/login", "", password}}},
		"a redirect": {status: http.StatusFound, location: "home?x=1", origin: []signInCall{
			{"POST", "/login", "", password}, {"GET", "/home?x=1", "session=0123456789abcdef", ""},
		}},
		"see other": {status: http.StatusSeeOther, location: "/", origin: []signInCall{
			{"POST", "/login", "", password}, {"GET", "/", "session=0123456789abcdef", ""},
		}},
		"to an allowed host": {
			status: http.StatusMovedPermanently, location: "http://cdn.test/w", origin: []signInCall{{"POST", "/login", "", password}},
			other: []signInCall{{"GET", "/w", "", ""}},
		},
		"to another host":       {status: http.StatusFound, location: "http://other.test/", want: RefusedHost, origin: []signInCall{{"POST", "/login", "", password}}},
		"wants the body again":  {status: http.StatusTemporaryRedirect, location: "/again", want: RefusedRedirects, origin: []signInCall{{"POST", "/login", "", password}}},
		"for good":              {status: http.StatusPermanentRedirect, location: "/again", want: RefusedRedirects, origin: []signInCall{{"POST", "/login", "", password}}},
		"an address of another": {address: "http://cdn.test/login", want: RefusedHost},
	} {
		n := newNetwork()
		n.name("site.test", "10.0.0.5")
		n.name("cdn.test", "203.0.113.5")
		var origin, other []signInCall
		keep := func(calls *[]signInCall, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			*calls = append(*calls, signInCall{r.Method, r.URL.RequestURI(), r.Header.Get("Cookie"), string(body)})
		}
		n.serve(t, "203.0.113.5:80", func(w http.ResponseWriter, r *http.Request) { keep(&other, r); w.WriteHeader(http.StatusOK) })
		n.serve(t, "10.0.0.5:80", func(w http.ResponseWriter, r *http.Request) {
			keep(&origin, r)
			if r.Method == http.MethodPost {
				w.Header().Set("Set-Cookie", "session=0123456789abcdef; Path=/")
				w.Header().Set("Location", test.location)
				w.WriteHeader(test.status)
			}
		})
		now := cookieNow
		client := n.client(t, Policy{Address: "http://site.test", Hosts: []string{"cdn.test"}, Redirects: 3, Cookies: jarAt(&now)})
		address := test.address
		if address == "" {
			address = "http://site.test/login"
		}
		_, err := client.SignIn(t.Context(), Post{URL: address, ContentType: "application/x-www-form-urlencoded", Body: []byte(password), MaxBytes: limit})
		if test.want == "" && err != nil || test.want != "" && reasonOf(t, err) != test.want {
			t.Errorf("%s: %v, want %q", name, err, test.want)
		}
		if refused, ok := err.(*Error); ok && refused.Arrived != (test.address == "") { //nolint:errorlint // SignIn returns it as it is.
			t.Errorf("%s: arrived %t", name, refused.Arrived)
		}
		if !slices.Equal(origin, test.origin) || !slices.Equal(other, test.other) {
			t.Errorf("%s: the origin got %q, want %q, and the other host %q, want %q", name, origin, test.origin, other, test.other)
		}
	}
}
