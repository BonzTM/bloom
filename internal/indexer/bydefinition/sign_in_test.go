package bydefinition

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const sitePassword = "s3cret pass&word"

// postSource is a site with web pages that takes a name and a password.
var postSource = strings.Replace(strings.Replace(pageSource, "type: public\n", "type: private\nsettings:\n  - {name: username, type: text, label: Name}\n  - {name: password, type: password, label: Password}\n", 1),
	"search:\n  paths", "login: {path: takelogin.php, method: post, inputs: {user: \"{{ .Config.username }}\", pass: \"{{ .Config.password }}\", back: \"\"}, "+
		"error: [{selector: div.wrong}], test: {path: index.php, selector: a.logout}}\nsearch:\n  paths", 1)

func postClient(t *testing.T, w *world) *Client {
	t.Helper()
	return newClient(t, w, postSource, func(config *Config) {
		config.Site.Settings, config.CallGap = map[string]string{"username": "me", "password": sitePassword}, time.Nanosecond
	})
}

const (
	headForm  = `<form><input name=user><input type=password name=pass></form>`
	signedOut = `<a href=logout.php class=logout>Sign out</a>`
)

// SD-4: what each answer to a password means. Only what Bloom has read is a refusal.
func TestSD4AnswersToAPassword(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		status      int
		header      map[string]string
		page, index string
		indexStatus int
		want        core.IndexerErrorKind
		wait        time.Duration
		calls       int
	}{
		"good":                               {page: "Welcome", index: signedOut, calls: 2},
		"good with a form in the head":       {page: headForm + "Welcome", index: headForm + signedOut, calls: 2},
		"good after a redirect":              {status: http.StatusFound, header: map[string]string{"Location": "/index.php"}, index: signedOut, calls: 3},
		"a wrong password":                   {page: headForm + "<div class=wrong>No</div>", index: headForm, want: core.IndexerLoginRefused, calls: 1},
		"a wrong password with a bad status": {status: http.StatusUnauthorized, page: "<div class=wrong>No</div>", want: core.IndexerLoginRefused, calls: 1},
		"the form again":                     {page: headForm, index: headForm, want: core.IndexerLoginRefused, calls: 2},
		"another page":                       {page: "Are you a person?", index: "Are you a person?", want: core.IndexerLoginUnclear, calls: 2},
		"forbidden":                          {status: http.StatusForbidden, page: "no", want: core.IndexerLoginUnclear, calls: 1},
		"broken":                             {status: http.StatusBadGateway, page: "no", want: core.IndexerLoginUnclear, calls: 1},
		"broken with the message":            {status: http.StatusBadGateway, page: "<div class=wrong>No</div>", want: core.IndexerLoginUnclear, calls: 1},
		"the look is broken":                 {page: "Welcome", indexStatus: http.StatusBadGateway, index: headForm, want: core.IndexerLoginUnclear, calls: 2},
		"too many calls": {
			status: http.StatusTooManyRequests, page: "<div class=wrong>No</div>", header: map[string]string{"Retry-After": "3600"},
			want: core.IndexerLimited, wait: time.Hour, calls: 1,
		},
		"a wait beside the message": {
			page: "<div class=wrong>Too often</div>", header: map[string]string{"Retry-After": "60"}, want: core.IndexerLimited, wait: time.Minute, calls: 1,
		},
		"wants the password again": {status: http.StatusTemporaryRedirect, header: map[string]string{"Location": "/again"}, want: core.IndexerLoginUnclear, calls: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
				status, page := test.indexStatus, test.index
				if r.URL.Path != "/index.php" {
					status, page = test.status, test.page
					writer.Header().Set("Set-Cookie", "session=0123456789abcdef; Path=/")
					for key, value := range test.header {
						writer.Header().Set(key, value)
					}
				}
				if status != 0 {
					writer.WriteHeader(status)
				}
				write(writer, page)
			})
			client := postClient(t, w)
			sent, err := client.SignIn(t.Context())
			if !sent || kindOf(err) != test.want || test.want == "" && err != nil || retryOf(err) != test.wait {
				t.Errorf("sent %t, %v, wait %s; want %q", sent, err, retryOf(err), test.want)
			}
			calls := w.took()
			posts := slices.DeleteFunc(slices.Clone(calls), func(call string) bool { return !strings.HasPrefix(call, "POST") })
			if len(calls) != test.calls || len(posts) != 1 {
				t.Errorf("the site got %q, want %d calls", calls, test.calls)
			}
			session, _, err := client.Session()
			if err != nil || (session != nil) != (test.want == "") {
				t.Errorf("the session is %q, %v", session, err)
			}
		})
	}
}

func retryOf(err error) time.Duration {
	failed, ok := err.(*core.IndexerError) //nolint:errorlint // SignIn returns it as it is.
	if !ok {
		return 0
	}
	return failed.RetryAfter
}

// SD-5: the sign-in begins without the old cookies. The form has all fields, and the search
// goes on with the new cookie. The password is in no address.
func TestSD5SessionOfAPassword(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/takelogin.php":
			if err := r.ParseForm(); err != nil || r.PostForm.Encode() != "back=&pass=s3cret+pass%26word&user=me" || r.Header.Get("Cookie") != "" {
				t.Errorf("the form is %q with the cookie %q, %v", r.PostForm.Encode(), r.Header.Get("Cookie"), err)
			}
			writer.Header().Set("Set-Cookie", "session=0123456789abcdef; Path=/")
		case "/index.php":
			write(writer, signedOut)
		default:
			if r.Header.Get("Cookie") != "session=0123456789abcdef" {
				writer.WriteHeader(http.StatusUnauthorized)
			}
		}
	})
	client := postClient(t, w)
	if err := client.UseSession([]byte(`[{"Name":"session","Value":"an-old-session","Path":"/"}]`)); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Search(t.Context(), text("x")); kindOf(err) != core.IndexerSignedOut || client.BeginAgain() {
		t.Errorf("a search with an old session: %v", err)
	}
	if sent, err := client.SignIn(t.Context()); err != nil || !sent {
		t.Fatal(sent, err)
	}
	if _, err := client.Search(t.Context(), text("x")); err != nil {
		t.Errorf("the search afterwards: %v", err)
	}
	if !client.HoldsSecret("http://other.test/?a=0123456789abcdef") || !client.HoldsSecret("s3cret%20pass%26word") {
		t.Error("the session and the password are no secrets")
	}
	for _, call := range w.took() {
		if strings.Contains(call, "s3cret") {
			t.Errorf("the password is in the address %q", call)
		}
	}
}

// A page can have a link to the site and one to a mirror. When the site has ended the session,
// a mirror without the file must not hide it, because then nobody would sign in again.
func TestSignedOutBetweenTwoLinks(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/takelogin.php":
			writer.Header().Set("Set-Cookie", "session=0123456789abcdef; Path=/")
		case "/index.php":
			write(writer, signedOut)
		case "/show/1":
			write(writer, `<a class=first href="/get/1">get</a><a class=second href="/mirror/1">mirror</a>`)
		case "/get/1":
			writer.WriteHeader(http.StatusUnauthorized)
		case "/mirror/1":
			writer.WriteHeader(http.StatusNotFound)
		}
	})
	client := newClient(t, w, postSource+"download:\n"+twoLinks, func(config *Config) {
		config.Site.Settings, config.CallGap = map[string]string{"username": "me", "password": sitePassword}, time.Nanosecond
	})
	if sent, err := client.SignIn(t.Context()); err != nil || !sent {
		t.Fatal(sent, err)
	}
	w.took()
	if _, err := client.Fetch(t.Context(), core.NewSecretText("http://site.test/show/1")); kindOf(err) != core.IndexerSignedOut {
		t.Errorf("the file: %v, want %q", err, core.IndexerSignedOut)
	}
	if calls := w.took(); len(calls) != 2 {
		t.Errorf("the site got %q, want the page and one link", calls)
	}
}

// Only a failure that is certain to come before the password is none of the sendings. What
// breaks afterwards counts, because the site can have read the password.
func TestPasswordThatMayHaveArrived(t *testing.T) {
	t.Parallel()
	breaks := func(w http.ResponseWriter, _ *http.Request) {
		connection, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = connection.Close()
	}
	waits := func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	for name, test := range map[string]struct {
		address string
		answer  http.HandlerFunc
		closed  bool
		sent    bool
		want    core.IndexerErrorKind
	}{
		"no name":                          {address: "http://nobody.test", want: core.IndexerUnavailable},
		"no connection":                    {address: "http://site.test", closed: true, want: core.IndexerUnavailable},
		"no TLS":                           {address: "https://site.test", want: core.IndexerUnavailable},
		"the connection breaks afterwards": {address: "http://site.test", answer: breaks, sent: true, want: core.IndexerLoginUnclear},
		"no answer in time":                {address: "http://site.test", answer: waits, sent: true, want: core.IndexerLoginUnclear},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
				if _, err := io.Copy(io.Discard, r.Body); err != nil {
					t.Error(err)
				}
				if test.answer != nil {
					test.answer(writer, r)
				}
			})
			if test.closed {
				w.server.Close()
			}
			client := newClient(t, w, postSource, func(config *Config) {
				config.Site.Settings, config.CallGap = map[string]string{"username": "me", "password": sitePassword}, time.Nanosecond
				config.Site.Address = test.address
			})
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			sent, err := client.SignIn(ctx)
			if sent != test.sent || kindOf(err) != test.want {
				t.Errorf("sent %t, %v; want %t and %q", sent, err, test.sent, test.want)
			}
			if calls := len(w.took()); calls != map[bool]int{true: 1}[test.sent] {
				t.Errorf("the site got %d requests", calls)
			}
		})
	}
}

// A code of an app goes out with the login, and is no part of it. Without a new one, nothing
// goes out.
func TestCodeOfAnApp(t *testing.T) {
	t.Parallel()
	source := strings.Replace(strings.Replace(postSource, "label: Password}\n", "label: Password}\n  - {name: 2fa_code, type: text, label: 2FA code}\n", 1),
		"back: \"\"", "code: \"{{ .Config.2fa_code }}\"", 1)
	var got []string
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			got = append(got, r.PostFormValue("code"))
			writer.Header().Set("Set-Cookie", "session=0123456789abcdef; Path=/")
		}
		write(writer, signedOut)
	})
	client := func(code ...string) *Client {
		return newClient(t, w, source, func(config *Config) {
			config.CallGap, config.Site.Settings = time.Nanosecond, map[string]string{"username": "me", "password": sitePassword}
			for _, one := range code {
				config.Site.Settings["2fa_code"] = one
			}
		})
	}
	for _, test := range []struct {
		code []string
		sent bool
		want core.IndexerErrorKind
	}{{[]string{"481516"}, true, ""}, {[]string{""}, false, core.IndexerNeedsCode}, {nil, true, ""}} {
		one := client(test.code...)
		if sent, err := one.SignIn(t.Context()); sent != test.sent || kindOf(err) != test.want || test.want == "" && err != nil {
			t.Errorf("%q: sent %t, %v", test.code, sent, err)
		}
		if !one.SameLogin(map[string]string{"username": "me", "password": sitePassword, "2fa_code": "1"}) || one.SameLogin(map[string]string{"username": "you", "password": sitePassword}) {
			t.Errorf("%q: the login is not the name and the password", test.code)
		}
	}
	if !slices.Equal(got, []string{"481516", ""}) {
		t.Errorf("the site got the codes %q", got)
	}
}

// Wherever the login has the name, another one is another account. Otherwise the site would go on
// with the session of the account before.
func TestAnotherNameIsAnotherLogin(t *testing.T) {
	t.Parallel()
	const name = "{{ .Config.username }}"
	for place, login := range map[string]string{
		"the form":      "path: in.php, method: post, inputs: {user: \"" + name + "\", pass: \"{{ .Config.password }}\"}",
		"the path":      "path: \"in/" + name + "\", method: post, inputs: {pass: \"{{ .Config.password }}\"}",
		"a header":      "path: in.php, method: post, headers: {X-User: [\"" + name + "\"]}, inputs: {pass: \"{{ .Config.password }}\"}",
		"where it goes": "path: in.php, method: form, submitpath: \"in/" + name + "\", inputs: {pass: \"{{ .Config.password }}\"}",
		"a selector":    "path: in.php, method: form, selectorinputs: {user: {selector: \"option:contains('" + name + "')\"}}, inputs: {pass: \"{{ .Config.password }}\"}",
		"a fixed text":  "path: in.php, method: form, selectorinputs: {user: {text: \"" + name + "\"}}, inputs: {pass: \"{{ .Config.password }}\"}",
		"a filter":      "path: in.php, method: form, selectorinputs: {user: {selector: b, filters: [{name: prepend, args: \"" + name + "\"}]}}, inputs: {pass: \"{{ .Config.password }}\"}",
	} {
		source := strings.Replace(postSource, "login: {path: takelogin.php, method: post, inputs: {user: \"{{ .Config.username }}\", pass: \"{{ .Config.password }}\", back: \"\"}", "login: {"+login, 1)
		if source == postSource {
			t.Fatal("the login of the source was not replaced")
		}
		client := newClient(t, newWorld(t, nil), source, func(config *Config) {
			config.Site.Settings = map[string]string{"username": "me", "password": sitePassword}
		})
		if !client.SameLogin(map[string]string{"username": "me", "password": sitePassword}) {
			t.Errorf("%s: the same login is another one", place)
		}
		if client.SameLogin(map[string]string{"username": "you", "password": sitePassword}) {
			t.Errorf("%s: another name is the same login", place)
		}
	}
}

// A page that takes too long to read before the password is a timeout, and nothing was sent. After
// the password it is unclear, as any other answer that Bloom cannot judge. So the service never
// takes it for a login that it can simply try again.
func TestSlowPagesAroundAPassword(t *testing.T) {
	t.Parallel()
	quick, never := Config{}, Config{}
	patient(&quick)
	slow(&never)
	form, withoutTest := formSource(usualForm+usualEnd), formSource(usualForm+"  error: [{selector: div.wrong}]\n")
	for name, test := range map[string]struct {
		source        string
		before, after Config // The reader until the password is there, and from then on.
		sent          bool
		want          core.IndexerErrorKind
	}{
		"nothing is slow":                 {form, quick, quick, true, ""},
		"the form":                        {form, never, never, false, core.IndexerTimeout},
		"after a form":                    {form, quick, never, true, core.IndexerLoginUnclear},
		"after a form, without a test":    {withoutTest, quick, never, true, core.IndexerLoginUnclear},
		"after a password without a form": {postSource, quick, never, true, core.IndexerLoginUnclear},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var client *Client
			w := newWorld(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					client.reader = test.after.Reader
					http.SetCookie(w, &http.Cookie{Name: "session", Value: "0123456789abcdef"})
					write(w, "<p>Welcome</p>")
					return
				}
				write(w, `<form id=login action=/take.php><input name=user><input type=password name=pass></form>`+signedOut)
			})
			client = newClient(t, w, test.source, func(config *Config) {
				config.Site.Settings, config.CallGap = map[string]string{"username": "me", "password": sitePassword}, time.Nanosecond
				config.Reader = test.before.Reader
			})
			sent, err := client.SignIn(t.Context())
			calls := w.took()
			posts := strings.Count(strings.Join(calls, "\n"), "POST ")
			if sent != test.sent || (posts == 1) != test.sent || posts > 1 || kindOf(err) != test.want || test.want == "" && err != nil {
				t.Errorf("sent %t, %v after %q, want sent %t and %q", sent, err, calls, test.sent, test.want)
			}
		})
	}
}
