package bydefinition

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

const proof = "proof-0123456789"

// heldPass is the pass of one site, as the service keeps it.
type heldPass struct {
	pass    outbound.Pass
	opened  int
	dropped int
	kept    []outbound.Pass
}

func (h *heldPass) Open(context.Context) outbound.Pass { h.opened++; return h.pass }
func (h *heldPass) Keep(_ context.Context, pass outbound.Pass) {
	h.pass, h.kept = pass, append(h.kept, pass)
}
func (h *heldPass) Drop(context.Context) { h.pass, h.dropped = outbound.Pass{}, h.dropped+1 }

func (h *heldPass) give() {
	h.pass = outbound.Pass{Browser: "Chrome", Cookies: []outbound.Cookie{{Name: "cf_clearance", Value: proof, Path: "/"}}}
}

func withPasses(held *heldPass) func(*Config) {
	return func(config *Config) { config.Passes = held }
}

// past is a site behind a check that wants both the cookie and its browser.
func past(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "site.test" && (!strings.Contains(r.Header.Get("Cookie"), "cf_clearance="+proof) || r.UserAgent() != "Chrome") {
			checked(w, r)
			return
		}
		next(w, r)
	}
}

// SD-9: with a pass, a search, a file, and a sign-in go through. Without one, each of them says
// so, and the pass of before is dropped.
func TestSD9EachCallUsesThePass(t *testing.T) {
	t.Parallel()
	const list = `{"data":[{"name":"A Film","file":"/get/1"}]}`
	for name, test := range map[string]struct {
		text string
		page string
		call func(context.Context, *Client) error
	}{
		"a search": {source, list, func(ctx context.Context, c *Client) error { _, err := c.Search(ctx, text("a")); return err }},
		"a file": {source, torrent, func(ctx context.Context, c *Client) error {
			_, err := c.Fetch(ctx, core.NewSecretText("http://site.test/get/1"))
			return err
		}},
		"a sign-in": {postSource, signedOut, func(ctx context.Context, c *Client) error { _, err := c.SignIn(ctx); return err }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			held := &heldPass{}
			w := newWorld(t, past(func(writer http.ResponseWriter, _ *http.Request) {
				writer.Header().Set("Set-Cookie", "session=0123456789abcdef; Path=/")
				write(writer, test.page)
			}))
			client := quickClient(t, w, test.text, func(config *Config) {
				config.Passes = held
				if test.text == postSource {
					config.Site.Settings = map[string]string{"username": "me", "password": sitePassword}
				}
			})
			if err := test.call(t.Context(), client); kindOf(err) != needsHelper || held.dropped != 1 {
				t.Errorf("without a pass: %v, and %d were dropped", err, held.dropped)
			}
			held.give()
			if err := test.call(t.Context(), client); err != nil || held.dropped != 1 || held.opened < 2 || len(held.kept) != 0 {
				t.Errorf("with a pass: %v, %+v", err, held)
			}
			if !client.HoldsSecret("x?" + proof) {
				t.Error("the proof of the pass is no secret")
			}
		})
	}
}

// SD-9: which page the helper may open. Only an address that the definition describes is one. A
// link or a redirect of the site can have a key that Bloom does not know.
func TestSD9PageOfACheck(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") == "moved" {
			http.Redirect(writer, r, "/new/api?token=of-the-site", http.StatusFound)
			return
		}
		checked(writer, r)
	})
	client := quickClient(t, w, source, withPasses(&heldPass{}))
	for _, step := range []struct {
		name, want string
		call       func() error
	}{
		{"a search", "http://site.test/api/search?q=a+film", func() error { _, err := client.Search(t.Context(), text("a film")); return err }},
		{"a file", "", func() error {
			_, err := client.Fetch(t.Context(), core.NewSecretText("http://site.test/get/1?passkey=unknown-to-bloom"))
			return err
		}},
		{"a search again", "http://site.test/api/search?q=b", func() error { _, err := client.Search(t.Context(), text("b")); return err }},
		{"a page that has moved", "", func() error { _, err := client.Search(t.Context(), text("moved")); return err }},
	} {
		if err := step.call(); kindOf(err) != needsHelper || client.CheckedPage() != step.want {
			t.Errorf("%s: %v with the page %q, want %q", step.name, err, client.CheckedPage(), step.want)
		}
	}
}

// The edge before the site can change the proof with any answer. The next call has the new one.
func TestSD9ChangedPassIsKept(t *testing.T) {
	t.Parallel()
	held := &heldPass{}
	held.give()
	w := newWorld(t, func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Add("Set-Cookie", "cf_clearance=another-proof-01; Path=/")
		writer.Header().Add("Set-Cookie", "guest=0123456789; Path=/")
		write(writer, `{"data":[]}`)
	})
	if _, err := quickClient(t, w, source, withPasses(held)).Search(t.Context(), text("a")); err != nil {
		t.Fatal(err)
	}
	if len(held.kept) != 1 || !slices.Equal(held.kept[0].Cookies, []outbound.Cookie{{Name: "cf_clearance", Value: "another-proof-01", Path: "/"}}) || held.kept[0].Browser != "Chrome" {
		t.Errorf("kept %+v, want only the new proof", held.kept)
	}
}
