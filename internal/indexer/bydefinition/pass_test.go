package bydefinition

import (
	"bytes"
	"context"
	"image/png"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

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

// SD-9: a template can change a credential, so that nobody finds it in the address as a text.
// The page goes out only when somebody with other credentials would get the same address.
func TestSD9PageThatDependsOnACredential(t *testing.T) {
	t.Parallel()
	const input = `inputs: {q: "{{ .Keywords }}"}`
	for name, test := range map[string]struct {
		input, words, want string
	}{
		"no credential":             {input, "a film", "http://site.test/api/search?q=a+film"},
		"a word like a setting":     {input, "apikey", "http://site.test/api/search?q=apikey"},
		"a part of it":              {`inputs: {q: "{{ .Keywords }}", part: "{{ re_replace .Config.apikey \"^(.{6}).*$\" \"$1\" }}"}`, "a", ""},
		"its end, with other signs": {`inputs: {q: "{{ .Keywords }}", part: "{{ re_replace .Config.apikey \"^.*(.)(.)(.)$\" \"$3-$2-$1\" }}"}`, "a", ""},
		"all of it":                 {`inputs: {q: "{{ .Keywords }}", key: "{{ .Config.apikey }}"}`, "a", ""},
		"only whether there is one": {`inputs: {q: "{{ .Keywords }}", own: "{{ if .Config.apikey }}1{{ else }}0{{ end }}"}`, "a", "http://site.test/api/search?q=a&own=1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			text := strings.Replace(source, input, test.input, 1)
			if test.input != input && text == source {
				t.Fatal("the definition is unchanged")
			}
			w := newWorld(t, checked)
			client := quickClient(t, w, text, withPasses(&heldPass{}))
			if _, err := client.Search(t.Context(), core.IndexerQuery{Mode: core.IndexerSearchText, Text: test.words}); kindOf(err) != needsHelper || client.CheckedPage() != test.want {
				t.Errorf("%v with the page %q, want %q; the site got %q", err, client.CheckedPage(), test.want, w.took())
			}
		})
	}
	// The page that receives a password, and the look at a login, have addresses of their own.
	w := newWorld(t, checked)
	client := quickClient(t, w, postSource, func(config *Config) {
		config.Passes = &heldPass{}
		config.Site.Settings = map[string]string{"username": "me", "password": sitePassword}
	})
	if _, err := client.SignIn(t.Context()); kindOf(err) != needsHelper || client.CheckedPage() != "http://site.test/takelogin.php" {
		t.Errorf("a sign-in: %v with the page %q", err, client.CheckedPage())
	}
}

// A site with a login form can show its check at the page of the form, or when the form goes
// out. Bloom has built the address of the page itself. Where the form leads, the site has said, and
// a key can be in that.
func TestSD9CheckBeforeALoginForm(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		before, want string
	}{
		"before the page": {http.MethodGet, "http://site.test/login.php"}, "before the form": {http.MethodPost, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
				if r.Method == test.before {
					checked(writer, r)
					return
				}
				write(writer, `<form id=login action="take.php?key=of-the-site"><input name=user><input type=password name=pass></form>`)
			})
			client := newClient(t, w, formSource(usualForm+usualEnd), func(config *Config) {
				config.Site.Settings, config.CallGap = map[string]string{"username": "me", "password": sitePassword}, time.Nanosecond
				config.Passes = &heldPass{}
			})
			sent, err := client.SignIn(t.Context())
			if kindOf(err) != needsHelper || sent || client.CheckedPage() != test.want {
				t.Errorf("%v with the page %q, and the password counts as sent: %t; want %q", err, client.CheckedPage(), sent, test.want)
			}
		})
	}
}

// A site can show a picture at its login, behind its bot check. Each call has the pass beside
// the cookies of the site. So the form for the answer has only those of the site, and the answer
// goes out with the pass of its own moment.
func TestSD9PictureBehindABotCheck(t *testing.T) {
	t.Parallel()
	var got []string
	w := newWorld(t, past(func(writer http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Path+" "+r.Header.Get("Cookie"))
		switch r.URL.Path {
		case "/login.php":
			writer.Header().Set("Set-Cookie", "guest=abcdefgh12345678; Path=/")
			write(writer, pictureForm)
		case "/image.php":
			write(writer, string(pictureOf(t, png.Encode, 120)))
		case "/takelogin.php":
			writer.Header().Set("Set-Cookie", "session=0123456789abcdef; Path=/")
		default:
			write(writer, signedOut)
		}
	}))
	behind := func(held *heldPass) *Client {
		return newClient(t, w, formSource(usualForm+usualPicture+usualEnd), func(config *Config) {
			config.Site.Settings, config.CallGap, config.Passes = nameAndPassword(), time.Nanosecond, held
		})
	}
	held := &heldPass{}
	client := behind(held)
	client.ShowPicture()
	if sent, err := client.SignIn(t.Context()); sent || kindOf(err) != needsHelper || len(got) != 0 {
		t.Fatalf("without a pass: sent %t, %v, and the site got %q", sent, err, got)
	}
	held.give()
	picture := askForPicture(t, client)
	if bytes.Contains(picture.Form, []byte(proof)) || !bytes.Contains(picture.Form, []byte("abcdefgh12345678")) {
		t.Errorf("the form of the picture is %s", picture.Form)
	}
	other := behind(held)
	if err := other.AnswerPicture(picture.Form, "aB3x"); err != nil {
		t.Fatal(err)
	}
	if sent, err := other.SignIn(t.Context()); !sent || err != nil {
		t.Errorf("with the answer: sent %t, %v", sent, err)
	}
	want := []string{
		"/login.php cf_clearance=" + proof, "/image.php guest=abcdefgh12345678; cf_clearance=" + proof,
		"/takelogin.php guest=abcdefgh12345678; cf_clearance=" + proof, "/index.php guest=abcdefgh12345678; session=0123456789abcdef; cf_clearance=" + proof,
	}
	if !slices.Equal(got, want) {
		t.Errorf("the site got %q, want %q", got, want)
	}
}
