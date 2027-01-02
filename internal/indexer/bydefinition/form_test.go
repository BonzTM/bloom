package bydefinition

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// formSource is a site whose login form has to be read first.
func formSource(login string) string {
	return strings.Replace(postSource, "login: {path: takelogin.php, method: post, inputs: {user: \"{{ .Config.username }}\", pass: \"{{ .Config.password }}\", back: \"\"}, error: [{selector: div.wrong}], test: {path: index.php, selector: a.logout}}",
		"login:\n  path: login.php\n"+login, 1)
}

const (
	usualForm = "  form: form#login\n  inputs: {user: \"{{ .Config.username }}\", pass: \"{{ .Config.password }}\"}\n"
	usualEnd  = "  error: [{selector: div.wrong}]\n  test: {path: index.php, selector: a.logout}\n"
)

func formClient(t *testing.T, w *world, source string) *Client {
	t.Helper()
	return newClient(t, w, source, func(config *Config) {
		config.Site.Settings, config.CallGap = map[string]string{"username": "me", "password": sitePassword}, time.Nanosecond
		config.Hosts = []string{"api.test"}
	})
}

// SD-3: the site gets what a browser would send: the fields of the page, with the name and the
// password in them.
func TestSD3LoginForm(t *testing.T) {
	t.Parallel()
	const field = `<input name=user><input type=password name=pass>`
	for name, test := range map[string]struct {
		login, page string
		// body is the form that arrives, in its order, and path where.
		path, body string
	}{
		"hidden fields": {
			usualForm, `<form id=search><input name=q></form><form id=login action="take.php?a=1"><input type=hidden name=token value="a&amp;b">` + field + `</form>`,
			"/take.php?a=1", "token=a%26b&user=me&pass=s3cret+pass%26word",
		},
		"no action": {usualForm, `<form id=login>` + field + `</form>`, "/login.php", "user=me&pass=s3cret+pass%26word"},
		"all kinds of fields": {
			usualForm, `<form id=login action=/take.php>` + field +
				`<input type=checkbox name=keep value=1><input type=checkbox name=safe checked><input type=radio name=way value=a><input type=radio name=way value=b checked>` +
				`<select name=lang><option value=de>de<option value=en selected>en</select><select name=zone><option> UTC </select><textarea name=note>hi</textarea>` +
				`<input name=off value=x disabled><input value=nameless><input type=file name=file><input type=image name=picture><input type=submit name=go value=Login><button name=other value=x>x</button></form>`,
			"/take.php", "safe=on&way=b&lang=en&zone=UTC&note=hi&go=Login&user=me&pass=s3cret+pass%26word",
		},
		"a base of the page": {
			usualForm, `<base target=_top><base href="/members/"><base href="/other/"><form id=login action=take.php>` + field + `</form>`,
			"/members/take.php", "user=me&pass=s3cret+pass%26word",
		},
		"a base beside the page": {
			usualForm, `<base href="sub/"><form id=login action=take.php>` + field + `</form>`, "/sub/take.php", "user=me&pass=s3cret+pass%26word",
		},
		"a base and no action": {
			usualForm, `<base href="/members/"><form id=login action="">` + field + `</form>`, "/login.php", "user=me&pass=s3cret+pass%26word",
		},
		"a button without a name": {
			usualForm, `<form id=login action=/take.php>` + field + `<input type=submit value="Sign in"><input type=submit name=reset value=Forget></form>`,
			"/take.php", "user=me&pass=s3cret+pass%26word",
		},
		"hidden fields beside a form in a table": {
			usualForm, `<form id=top><input name=before value=1></form><table><form id=login action=/take.php><tr><td><input type=hidden name=lang value=en>` + field +
				`<input type=submit value="Sign in"><input type=submit name=reset value=Forget></form></table>` +
				`<form id=search><input name=q value=x></form><input name=after value=1>`,
			"/take.php", "lang=en&user=me&pass=s3cret+pass%26word",
		},
		"a form with its own fields takes none beside it": {
			usualForm, `<form id=login action=/take.php>` + field + `</form><input type=hidden name=beside value=1>`, "/take.php", "user=me&pass=s3cret+pass%26word",
		},
		"found by selectors": {
			"  form: form#login\n  selectors: true\n  inputs: {\"input[type=text]\": \"{{ .Config.username }}\", \"input[type=password]\": \"{{ .Config.password }}\"}\n",
			`<form id=login action=/take.php><input type=text name=n81><input type=password name=p17></form>`, "/take.php", "n81=me&p17=s3cret+pass%26word",
		},
		"a form in a table, as old pages have it": {
			"  form: form#login\n  selectors: true\n  inputs: {\"input.name\": \"{{ .Config.username }}\", \"input[type=password]\": \"{{ .Config.password }}\"}\n",
			`<table><form id=login action=/take.php><tr><td><input class=name name=n81><input type=password name=p17></form></table>`, "/take.php", "n81=me&p17=s3cret+pass%26word",
		},
		"a token in a script, and another path": {
			"  submitpath: ajax/take.php\n" + usualForm + "  selectorinputs: {key: {selector: \"script:contains(\\\"stKey\\\")\", filters: [{name: regexp, args: \"stKey: \\\"(.+?)\\\"\"}]}}\n",
			`<script>var x = {stKey: "k-81"}</script><form id=login action="http://api.test/take.php">` + field + `</form>`, "/ajax/take.php", "key=k-81&user=me&pass=s3cret+pass%26word",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var path, body, cookie, referer string
			w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPost:
					sent, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
					}
					path, body, cookie, referer = r.URL.RequestURI(), string(sent), r.Header.Get("Cookie"), r.Header.Get("Referer")
					writer.Header().Set("Set-Cookie", "session=0123456789abcdef; Path=/")
				case r.URL.Path == "/login.php":
					writer.Header().Set("Set-Cookie", "guest=abcdefgh12345678; Path=/")
					write(writer, test.page)
				default:
					write(writer, signedOut)
				}
			})
			source := formSource(test.login + "  cookies: [JAVA=OK]\n" + usualEnd)
			if sent, err := formClient(t, w, source).SignIn(t.Context()); err != nil || !sent {
				t.Fatalf("sent %t, %v after %q", sent, err, w.took())
			}
			if path != test.path || body != test.body || cookie != "JAVA=OK; guest=abcdefgh12345678" || referer != "http://site.test/login.php" {
				t.Errorf("%s got %q with the cookie %q from %q, want %s and %q", path, body, cookie, referer, test.path, test.body)
			}
			if calls := w.took(); len(calls) != 3 {
				t.Errorf("the site got %q", calls)
			}
		})
	}
}

// SD-5 and SD-6: a page without the form, a form that leads elsewhere, and a hostile one. None
// of them gets the password, and none of them counts as a sending.
func TestSD5FormThatGetsNoPassword(t *testing.T) {
	t.Parallel()
	const field = `<input name=user><input type=password name=pass>`
	for name, test := range map[string]struct {
		status       int
		page         string
		want         core.IndexerErrorKind
		reason, host string
	}{
		"no form":                   {page: "<p>Are you a person?</p>", want: core.IndexerNoLoginForm},
		"another form":              {page: "<form id=search><input name=q></form>", want: core.IndexerNoLoginForm},
		"forbidden":                 {status: http.StatusForbidden, page: "no", want: core.IndexerNoLoginForm},
		"broken":                    {status: http.StatusBadGateway, page: "no", want: core.IndexerUnavailable},
		"an allowed host":           {page: `<form id=login action="http://api.test/take">` + field + `</form>`, want: core.IndexerBlocked, reason: "login_elsewhere", host: "api.test"},
		"another host":              {page: `<form id=login action="//evil.test/take">` + field + `</form>`, want: core.IndexerBlocked, reason: "login_elsewhere", host: "evil.test"},
		"a base at an allowed host": {page: `<base href="http://api.test/"><form id=login action="take">` + field + `</form>`, want: core.IndexerBlocked, reason: "login_elsewhere", host: "api.test"},
		"a base at another host":    {page: `<base href="//evil.test/a/"><form id=login action="take">` + field + `</form>`, want: core.IndexerBlocked, reason: "login_elsewhere", host: "evil.test"},
		"another port":              {page: `<form id=login action="http://site.test:81/take">` + field + `</form>`, want: core.IndexerBlocked, reason: "other_port", host: "site.test:81"},
		"a script as address":       {page: `<form id=login action="javascript:go()">` + field + `</form>`, want: core.IndexerBlocked, reason: "invalid_address"},
		"a broken address":          {page: `<form id=login action="http://%zz/">` + field + `</form>`, want: core.IndexerNoLoginForm},
		"thousands of fields":       {page: `<form id=login>` + field + strings.Repeat("<input name=a value=b>", 5000) + `</form>`, want: core.IndexerTooLarge},
		"one very large field":      {page: `<form id=login>` + field + "<input name=a value=" + strings.Repeat("b", 70<<10) + `></form>`, want: core.IndexerTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, func(writer http.ResponseWriter, _ *http.Request) {
				if test.status != 0 {
					writer.WriteHeader(test.status)
				}
				write(writer, test.page)
			})
			sent, err := formClient(t, w, formSource(usualForm+usualEnd)).SignIn(t.Context())
			failed, ok := errors.AsType[*core.IndexerError](err)
			if sent || !ok || failed.Kind != test.want || test.reason != "" && (failed.Reason != test.reason || failed.Host != test.host && test.host != "") {
				t.Errorf("sent %t, %+v, want %s %s %s", sent, failed, test.want, test.reason, test.host)
			}
			if calls := w.took(); !slices.Equal(calls, []string{"GET site.test/login.php"}) {
				t.Errorf("calls = %q", calls)
			}
		})
	}
}

// A few definitions do not say how a signed-in person is known. Then a page without the form and
// with a cookie of the site is a success, and a search that shows the form again is none.
func TestFormWithoutATest(t *testing.T) {
	t.Parallel()
	const page = `<form id=login action=/take.php><input name=user><input type=password name=pass></form>`
	for name, test := range map[string]struct {
		answer, cookie string
		want           core.IndexerErrorKind
	}{
		"good":      {"Welcome", "session=0123456789abcdef; Path=/", ""},
		"the form":  {page, "session=0123456789abcdef; Path=/", core.IndexerLoginRefused},
		"no cookie": {"Welcome", "", core.IndexerLoginUnclear},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					if test.cookie != "" {
						writer.Header().Set("Set-Cookie", test.cookie)
					}
					write(writer, test.answer)
					return
				}
				write(writer, page)
			})
			client := formClient(t, w, formSource(usualForm))
			if sent, err := client.SignIn(t.Context()); !sent || kindOf(err) != test.want || test.want == "" && err != nil {
				t.Fatalf("sent %t, %v, want %q", sent, err, test.want)
			}
			if test.want != "" {
				return
			}
			if _, err := client.Search(t.Context(), text("x")); kindOf(err) != core.IndexerSignedOut {
				t.Errorf("a search that shows the form: %v", err)
			}
		})
	}
}

// The name and the password are written as the page is, and not in UTF-8.
func TestLoginFormInAnotherEncoding(t *testing.T) {
	t.Parallel()
	var body string
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			sent, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			body = string(sent)
			writer.Header().Set("Set-Cookie", "session=0123456789abcdef; Path=/")
			return
		}
		write(writer, "<form id=login><input type=hidden name=say value=\"\xcf\xf0\"><input name=user><input name=pass type=password></form>"+signedOut)
	})
	source := strings.Replace(formSource(usualForm+usualEnd), "type: private\n", "type: private\nencoding: windows-1251\n", 1)
	client := newClient(t, w, source, func(config *Config) {
		config.Site.Settings, config.CallGap = map[string]string{"username": "Иван", "password": "пароль"}, time.Nanosecond
	})
	if _, err := client.SignIn(t.Context()); err != nil || !strings.EqualFold(body, "say=%CF%F0&user=%C8%E2%E0%ED&pass=%EF%E0%F0%EE%EB%FC") {
		t.Errorf("the site got %q, %v", body, err)
	}
}

// A call before a download that would send the password is left out: that goes out only within
// its own limits. An ordinary one is made.
func TestCallBeforeADownloadSendsNoPassword(t *testing.T) {
	t.Parallel()
	for inputs, want := range map[string][]string{
		"{user: \"{{ .Config.username }}\", pass: \"{{ .Config.password }}\"}": {"GET site.test/files/1.torrent"},
		"{thanks: 1, by: \"{{ .Config.username }}\"}":                          {"POST site.test/before.php", "GET site.test/files/1.torrent"},
	} {
		w := newWorld(t, func(writer http.ResponseWriter, _ *http.Request) { write(writer, torrent) })
		client := formClient(t, w, formSource(usualForm+usualEnd)+"download:\n  before: {path: before.php, method: post, inputs: "+inputs+"}\n")
		if err := client.UseSession([]byte(`[{"Name":"session","Value":"0123456789abcdef","Path":"/"}]`)); err != nil {
			t.Fatal(err)
		}
		if _, err := client.Fetch(t.Context(), core.NewSecretText("http://site.test/files/1.torrent")); err != nil {
			t.Error(err)
		}
		if calls := w.took(); !slices.Equal(calls, want) {
			t.Errorf("%s: %q, want %q", inputs, calls, want)
		}
	}
}
