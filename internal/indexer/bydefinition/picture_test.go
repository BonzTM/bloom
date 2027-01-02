package bydefinition

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const usualPicture = "  captcha: {type: image, selector: 'img[alt=\"CAPTCHA\"]', input: imagestring}\n"

// pictureForm is the form of a site whose picture belongs to a hidden field.
const pictureForm = `<form id=login action=/takelogin.php><input type=hidden name=imagehash value=h-41><input name=user><input type=password name=pass>` +
	`<img src="image.php?action=regimage&amp;imagehash=h-41" alt="CAPTCHA"><input name=imagestring></form>`

func pictureOf(t *testing.T, write func(io.Writer, image.Image) error, width int) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := write(&data, image.NewGray(image.Rect(0, 0, width, 30))); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func pictureClient(t *testing.T, w *world, source string, settings map[string]string) *Client {
	t.Helper()
	return newClient(t, w, source, func(config *Config) {
		config.Site.Settings, config.CallGap = settings, time.Nanosecond
	})
}

func nameAndPassword() map[string]string {
	return map[string]string{"username": "me-myself", "password": sitePassword}
}

// pictureSite is a site that shows a picture at its login.
type pictureSite struct {
	page, answer, index string
	picture             []byte
	status              int
	// pictureCookies come with the picture. The page has one of its own, or none.
	pictureCookies  []string
	pageHasNoCookie bool
	// got has each call after the host, with its cookie and its form.
	got []string
}

func (s *pictureSite) serve(t *testing.T) *world {
	t.Helper()
	return newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		sent, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		s.got = append(s.got, strings.TrimSpace(r.Host+r.URL.Path+" ["+r.Header.Get("Cookie")+"] "+string(sent)))
		switch r.URL.Path {
		case "/login.php":
			if !s.pageHasNoCookie {
				writer.Header().Set("Set-Cookie", "guest=abcdefgh12345678; Path=/")
			}
			write(writer, s.page)
		case "/image.php":
			for _, cookie := range s.pictureCookies {
				writer.Header().Add("Set-Cookie", cookie+"; Path=/")
			}
			if s.status != 0 {
				writer.WriteHeader(s.status)
			}
			write(writer, string(s.picture))
		case "/takelogin.php":
			writer.Header().Set("Set-Cookie", "session=0123456789abcdef; Path=/")
			write(writer, s.answer)
		default:
			write(writer, s.index)
		}
	})
}

func askForPicture(t *testing.T, client *Client) *core.IndexerPictureError {
	t.Helper()
	client.ShowPicture()
	sent, err := client.SignIn(t.Context())
	picture, ok := errors.AsType[*core.IndexerPictureError](err)
	if sent || !ok || kindOf(err) != core.IndexerNeedsPicture {
		t.Fatalf("sent %t, %v, want the picture", sent, err)
	}
	return picture
}

// SD-4: the picture goes to the person, and nothing else. Their answer goes out with the hidden
// field and the cookie that belong to the picture, also from another process.
func TestSD4PictureOfALogin(t *testing.T) {
	t.Parallel()
	site := &pictureSite{page: pictureForm, index: signedOut, picture: pictureOf(t, png.Encode, 120)}
	w := site.serve(t)
	source := formSource(usualForm + usualPicture + usualEnd)
	picture := askForPicture(t, pictureClient(t, w, source, nameAndPassword()))
	if picture.Type != "image/png" || !bytes.Equal(picture.Data, site.picture) || !slices.Equal(site.got, []string{"site.test/login.php []", "site.test/image.php [guest=abcdefgh12345678]"}) {
		t.Fatalf("a picture of %s with %d bytes after %q", picture.Type, len(picture.Data), site.got)
	}
	for _, secret := range []string{"me-myself", "s3cret", sitePassword} {
		if bytes.Contains(picture.Form, []byte(secret)) || strings.Contains(picture.Error(), secret) {
			t.Errorf("%q is in the form %s or the error %v", secret, picture.Form, picture)
		}
	}
	site.got = nil
	other := pictureClient(t, w, source, nameAndPassword())
	if err := other.AnswerPicture(picture.Form, " aB3+x "); err != nil {
		t.Fatal(err)
	}
	if sent, err := other.SignIn(t.Context()); !sent || err != nil {
		t.Fatalf("sent %t, %v", sent, err)
	}
	want := []string{
		"site.test/takelogin.php [guest=abcdefgh12345678] imagehash=h-41&user=me-myself&pass=s3cret+pass%26word&imagestring=aB3%2Bx",
		"site.test/index.php [guest=abcdefgh12345678; session=0123456789abcdef]",
	}
	if !slices.Equal(site.got, want) {
		t.Errorf("the site got %q, want %q", site.got, want)
	}
	if session, _, err := other.Session(); err != nil || !bytes.Contains(session, []byte("0123456789abcdef")) {
		t.Errorf("the session is %q, %v", session, err)
	}
	// An answer is good for one sending.
	site.got = nil
	if sent, err := other.SignIn(t.Context()); sent || kindOf(err) != core.IndexerNeedsPicture || len(site.got) != 1 {
		t.Errorf("once more: sent %t, %v after %q", sent, err, site.got)
	}
}

// Often the script that makes the picture begins the session. So the cookie that belongs to the
// picture comes with it, and not with the page.
func TestCookieOfAPicture(t *testing.T) {
	t.Parallel()
	source := formSource(usualForm + usualPicture + usualEnd)
	for name, test := range map[string]struct {
		site pictureSite
		want string
	}{
		"the first one":        {pictureSite{pageHasNoCookie: true, pictureCookies: []string{"PHPSESSID=first123"}}, "PHPSESSID=first123"},
		"a new one":            {pictureSite{pictureCookies: []string{"guest=renewed1234"}}, "guest=renewed1234"},
		"one more":             {pictureSite{pictureCookies: []string{"shown=h41h41h41"}}, "guest=abcdefgh12345678; shown=h41h41h41"},
		"one that is taken":    {pictureSite{pictureCookies: []string{"guest=; Max-Age=0"}}, ""},
		"one with the account": {pictureSite{pictureCookies: []string{"last=me-myself", "shown=h41h41h41"}}, "guest=abcdefgh12345678; shown=h41h41h41"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			site := test.site
			site.page, site.index, site.picture = pictureForm, signedOut, pictureOf(t, png.Encode, 120)
			w := site.serve(t)
			picture := askForPicture(t, pictureClient(t, w, source, nameAndPassword()))
			if bytes.Contains(picture.Form, []byte("me-myself")) {
				t.Errorf("the name is in %s", picture.Form)
			}
			other := pictureClient(t, w, source, nameAndPassword())
			if err := other.AnswerPicture(picture.Form, "x1"); err != nil {
				t.Fatal(err)
			}
			if sent, err := other.SignIn(t.Context()); !sent || err != nil || !strings.HasPrefix(site.got[2], "site.test/takelogin.php ["+test.want+"] ") {
				t.Errorf("sent %t, %v after %q, want the cookies %q", sent, err, site.got, test.want)
			}
		})
	}
}

// Some sites write the value of their cookie into a hidden field, and compare both. The field goes
// back too.
func TestHiddenFieldWithTheCookie(t *testing.T) {
	t.Parallel()
	source := formSource(usualForm + usualPicture + usualEnd)
	site := &pictureSite{page: strings.Replace(pictureForm, "<input name=user>", "<input type=hidden name=csrf value=abcdefgh12345678><input name=user>", 1), index: signedOut, picture: pictureOf(t, png.Encode, 120)}
	client := pictureClient(t, site.serve(t), source, nameAndPassword())
	if err := client.AnswerPicture(askForPicture(t, client).Form, "x1"); err != nil {
		t.Fatal(err)
	}
	if sent, err := client.SignIn(t.Context()); !sent || err != nil || !strings.Contains(site.got[2], "&csrf=abcdefgh12345678&") {
		t.Errorf("sent %t, %v after %q", sent, err, site.got)
	}
}

// The largest form that goes to the person comes back, and one byte more is refused before the
// picture is asked for. A cookie of the picture counts too.
func TestLargestFormOfAPicture(t *testing.T) {
	t.Parallel()
	source := formSource(usualForm + usualPicture + usualEnd)
	siteOf := func(length int) *pictureSite {
		return &pictureSite{
			page:  strings.Replace(pictureForm, "<input name=user>", "<input type=hidden name=state value="+strings.Repeat("h", length)+"><input name=user>", 1),
			index: signedOut, picture: pictureOf(t, png.Encode, 120),
		}
	}
	most := core.MaxIndexerPictureForm - len(askForPicture(t, pictureClient(t, siteOf(1).serve(t), source, nameAndPassword())).Form) + 1
	site := siteOf(most)
	client := pictureClient(t, site.serve(t), source, nameAndPassword())
	picture := askForPicture(t, client)
	if len(picture.Form) != core.MaxIndexerPictureForm {
		t.Fatalf("the form has %d bytes, want %d", len(picture.Form), core.MaxIndexerPictureForm)
	}
	if err := client.AnswerPicture(picture.Form, "x1"); err != nil {
		t.Fatal(err)
	}
	if sent, err := client.SignIn(t.Context()); !sent || err != nil || !strings.Contains(site.got[2], strings.Repeat("h", most)) {
		t.Errorf("sent %t, %v", sent, err)
	}
	withCookie := siteOf(most)
	withCookie.pictureCookies = []string{"one=more"}
	for calls, site := range map[int]*pictureSite{1: siteOf(most + 1), 2: withCookie} {
		client = pictureClient(t, site.serve(t), source, nameAndPassword())
		client.ShowPicture()
		if sent, err := client.SignIn(t.Context()); sent || kindOf(err) != core.IndexerNoLoginForm || len(site.got) != calls {
			t.Errorf("above the limit: sent %t, %v after %d calls, want %d", sent, err, len(site.got), calls)
		}
	}
}

// While nobody is there, Bloom gets the form, and not the picture. A site that shows none takes
// the login at once.
func TestPictureThatNobodyWants(t *testing.T) {
	t.Parallel()
	source := formSource(usualForm + usualPicture + usualEnd)
	site := &pictureSite{page: pictureForm, index: signedOut}
	if sent, err := pictureClient(t, site.serve(t), source, nameAndPassword()).SignIn(t.Context()); sent || kindOf(err) != core.IndexerNeedsPicture || len(site.got) != 1 {
		t.Errorf("sent %t, %v after %q", sent, err, site.got)
	}
	site = &pictureSite{page: `<form id=login action=/takelogin.php><input name=user><input name=pass></form>`, index: signedOut}
	if sent, err := pictureClient(t, site.serve(t), source, nameAndPassword()).SignIn(t.Context()); !sent || err != nil || len(site.got) != 3 {
		t.Errorf("without a picture: sent %t, %v after %q", sent, err, site.got)
	}
}

// A definition has one rule for a wrong picture and a wrong password, so nobody can tell which
// one it was.
func TestWrongAnswerToAPicture(t *testing.T) {
	t.Parallel()
	for name, site := range map[string]*pictureSite{
		"the message":    {page: pictureForm, answer: "<div class=wrong>No</div>"},
		"the form again": {page: pictureForm, answer: "Hm", index: pictureForm},
	} {
		site.picture = pictureOf(t, png.Encode, 120)
		w, source := site.serve(t), formSource(usualForm+usualPicture+usualEnd)
		client := pictureClient(t, w, source, nameAndPassword())
		picture := askForPicture(t, client)
		if err := client.AnswerPicture(picture.Form, "nope"); err != nil {
			t.Fatal(err)
		}
		if sent, err := client.SignIn(t.Context()); !sent || kindOf(err) != core.IndexerLoginOrPictureRefused {
			t.Errorf("%s: sent %t, %v", name, sent, err)
		}
	}
}

// The ticket of a person never has the name, the password, or a code, also when the site puts
// them into a hidden field or a cookie. A form above the limit gets no ticket.
func TestFormOfAPictureHasNoSecret(t *testing.T) {
	t.Parallel()
	hidden := strings.Replace(pictureForm, "<input name=user>", `<input type=hidden name=last value="me-myself"><input type=hidden name=back value="/x?u=me-myself&amp;p=s3cret+pass%26word">`+
		`<input type=hidden name=code value=314159><input type=hidden name=next value="/start?for=me-myself"><input name=user value="somebody">`, 1)
	source := strings.Replace(formSource(strings.Replace(usualForm, "{user:", "{otp: \"{{ .Config.2facode }}\", user:", 1)+usualPicture+usualEnd),
		"settings:\n", "settings:\n  - {name: 2facode, type: text, label: 2FA code}\n", 1)
	settings := nameAndPassword()
	settings["2facode"] = "314159"
	site := &pictureSite{page: hidden, index: signedOut, picture: pictureOf(t, png.Encode, 120)}
	client := pictureClient(t, site.serve(t), source, settings)
	picture := askForPicture(t, client)
	for _, secret := range []string{"me-myself", "s3cret", "314159", "somebody"} {
		if bytes.Contains(picture.Form, []byte(secret)) {
			t.Errorf("%q is in %s", secret, picture.Form)
		}
	}
	if !bytes.Contains(picture.Form, []byte("h-41")) {
		t.Errorf("control: the hidden field of the picture is not in %s", picture.Form)
	}
	site = &pictureSite{page: strings.Replace(pictureForm, "h-41", strings.Repeat("h", 33<<10), 1), picture: site.picture}
	client = pictureClient(t, site.serve(t), source, settings)
	client.ShowPicture()
	if sent, err := client.SignIn(t.Context()); sent || kindOf(err) != core.IndexerNoLoginForm || len(site.got) != 1 {
		t.Errorf("a long form: sent %t, %v after %q", sent, err, site.got)
	}
}

// SD-6: what Bloom shows is a small picture of a kind that runs nothing, whatever the site says.
func TestSD6PictureThatCannotBeShown(t *testing.T) {
	t.Parallel()
	good := pictureOf(t, png.Encode, 120)
	for name, test := range map[string]struct {
		picture []byte
		status  int
		want    core.IndexerErrorKind
	}{
		"a script":      {picture: []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), want: core.IndexerPictureUnusable},
		"a page":        {picture: []byte("<html><body>Sign in</body></html>"), want: core.IndexerPictureUnusable},
		"nothing":       {want: core.IndexerPictureUnusable},
		"wide":          {picture: pictureOf(t, png.Encode, 1001), want: core.IndexerPictureUnusable},
		"large":         {picture: append(slices.Clone(good), make([]byte, 256<<10)...), want: core.IndexerPictureUnusable},
		"gone":          {picture: good, status: http.StatusNotFound, want: core.IndexerPictureUnusable},
		"broken":        {picture: good, status: http.StatusBadGateway, want: core.IndexerUnavailable},
		"too often":     {picture: good, status: http.StatusTooManyRequests, want: core.IndexerLimited},
		"a good one":    {picture: good, want: core.IndexerNeedsPicture},
		"a good jpeg":   {picture: pictureOf(t, func(w io.Writer, m image.Image) error { return jpeg.Encode(w, m, nil) }, 120), want: core.IndexerNeedsPicture},
		"a good gif":    {picture: pictureOf(t, func(w io.Writer, m image.Image) error { return gif.Encode(w, m, nil) }, 120), want: core.IndexerNeedsPicture},
		"the last size": {picture: pictureOf(t, png.Encode, 1000), want: core.IndexerNeedsPicture},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			site := &pictureSite{page: pictureForm, picture: test.picture, status: test.status}
			client := pictureClient(t, site.serve(t), formSource(usualForm+usualPicture+usualEnd), nameAndPassword())
			client.ShowPicture()
			sent, err := client.SignIn(t.Context())
			if sent || kindOf(err) != test.want || len(site.got) != 2 {
				t.Errorf("sent %t, %v after %q, want %s", sent, err, site.got, test.want)
			}
			if picture, ok := errors.AsType[*core.IndexerPictureError](err); ok && picture.Type != http.DetectContentType(test.picture) {
				t.Errorf("the type is %s", picture.Type)
			}
		})
	}
}

// SD-5: a picture at another host gets no call until the operator allows it, and no cookie then.
func TestSD5PictureAtAnotherHost(t *testing.T) {
	t.Parallel()
	page := strings.Replace(pictureForm, `"image.php`, `"//api.test/image.php`, 1)
	source := formSource(usualForm + usualPicture + usualEnd)
	site := &pictureSite{page: page, picture: pictureOf(t, png.Encode, 120)}
	w := site.serve(t)
	client := pictureClient(t, w, source, nameAndPassword())
	client.ShowPicture()
	_, err := client.SignIn(t.Context())
	if failed, ok := errors.AsType[*core.IndexerError](err); !ok || failed.Kind != core.IndexerBlocked || failed.Host != "api.test" || len(site.got) != 1 {
		t.Errorf("%v after %q", err, site.got)
	}
	site.got = nil
	client = newClient(t, w, source, func(config *Config) {
		config.Site.Settings, config.CallGap, config.Hosts = nameAndPassword(), time.Nanosecond, []string{"api.test"}
	})
	if picture := askForPicture(t, client); len(picture.Data) == 0 {
		t.Error("the picture is empty")
	}
	if !slices.Contains(site.got, "api.test/image.php []") {
		t.Errorf("the calls are %q, want one without a cookie", site.got)
	}
	for _, address := range []string{"data:image/png;base64,AAAA", "", "javascript:go()"} {
		site = &pictureSite{page: strings.Replace(pictureForm, "image.php?action=regimage&amp;imagehash=h-41", address, 1)}
		client = pictureClient(t, site.serve(t), source, nameAndPassword())
		client.ShowPicture()
		if sent, err := client.SignIn(t.Context()); sent || kindOf(err) != core.IndexerPictureUnusable || len(site.got) != 1 {
			t.Errorf("%q: sent %t, %v after %q", address, sent, err, site.got)
		}
	}
}

// A page can say where its relative addresses start. The picture and the login follow that, also
// when the answer comes from another process. A base at another host gets no password.
func TestPictureOnAPageWithABase(t *testing.T) {
	t.Parallel()
	source := formSource(usualForm + usualPicture + usualEnd)
	relative := strings.Replace(pictureForm, "action=/takelogin.php", "action=takelogin.php", 1)
	for name, test := range map[string]struct {
		base string
		want []string
		kind core.IndexerErrorKind
	}{
		"a path":                {"/members/", []string{"site.test/members/image.php", "site.test/members/takelogin.php", "site.test/index.php"}, ""},
		"a relative one":        {"area/", []string{"site.test/area/image.php", "site.test/area/takelogin.php", "site.test/index.php"}, ""},
		"an allowed other host": {"http://api.test/", []string{"api.test/image.php"}, core.IndexerBlocked},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var got []string
			w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/login.php" {
					write(writer, `<head><base href="`+test.base+`"></head>`+relative)
					return
				}
				got = append(got, r.Host+r.URL.Path)
				if strings.HasSuffix(r.URL.Path, "/image.php") {
					write(writer, string(pictureOf(t, png.Encode, 120)))
					return
				}
				writer.Header().Set("Set-Cookie", "session=0123456789abcdef; Path=/")
				write(writer, signedOut)
			})
			made := func() *Client {
				return newClient(t, w, source, func(config *Config) {
					config.Site.Settings, config.CallGap, config.Hosts = nameAndPassword(), time.Nanosecond, []string{"api.test"}
				})
			}
			picture, answering := askForPicture(t, made()), made()
			if err := answering.AnswerPicture(picture.Form, "x1"); err != nil {
				t.Fatal(err)
			}
			sent, err := answering.SignIn(t.Context())
			if sent != (test.kind == "") || kindOf(err) != test.kind || !slices.Equal(got, test.want) {
				t.Errorf("sent %t, %v after %q, want %q", sent, err, got, test.want)
			}
			if failed, ok := errors.AsType[*core.IndexerError](err); ok && (failed.Reason != "login_elsewhere" || failed.Host != "api.test") {
				t.Errorf("the reason is %+v", failed)
			}
		})
	}
}

// A bot check can stand before the picture alone. That is the reason, and not the picture, because
// a helper can pass it. The next picture of the same form works.
func TestSD9BotCheckBeforeAPicture(t *testing.T) {
	t.Parallel()
	isChecked := true
	w := newWorld(t, func(writer http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/login.php":
			write(writer, pictureForm)
		case isChecked:
			checked(writer, r)
		default:
			write(writer, string(pictureOf(t, png.Encode, 120)))
		}
	})
	client := pictureClient(t, w, formSource(usualForm+usualPicture+usualEnd), nameAndPassword())
	client.ShowPicture()
	if sent, err := client.SignIn(t.Context()); sent || kindOf(err) != core.IndexerNeedsHelper {
		t.Errorf("sent %t, %v", sent, err)
	}
	if calls := w.took(); !slices.Equal(calls, []string{"GET site.test/login.php", "GET site.test/image.php?action=regimage&imagehash=h-41"}) {
		t.Errorf("calls = %q", calls)
	}
	isChecked = false
	if picture := askForPicture(t, client); len(picture.Data) == 0 {
		t.Error("the picture is empty")
	}
}

// Some definitions find the field for the answer by a selector, and a page can have it beside
// its form. A page without that field is not the one of the definition.
func TestFieldForTheAnswer(t *testing.T) {
	t.Parallel()
	bySelector := formSource("  form: form#login\n  selectors: true\n  inputs: {\"input[name=user]\": \"{{ .Config.username }}\", \"input[type=password]\": \"{{ .Config.password }}\"}\n" +
		"  captcha: {type: image, selector: 'img[alt=\"CAPTCHA\"]', input: 'input[name^=\"cap_\"]'}\n" + usualEnd)
	site := &pictureSite{page: strings.Replace(pictureForm, "name=imagestring", "name=cap_77", 1), index: signedOut, picture: pictureOf(t, png.Encode, 120)}
	client := pictureClient(t, site.serve(t), bySelector, nameAndPassword())
	picture := askForPicture(t, client)
	if err := client.AnswerPicture(picture.Form, "x1"); err != nil {
		t.Fatal(err)
	}
	if sent, err := client.SignIn(t.Context()); !sent || err != nil || !strings.HasSuffix(site.got[2], "&cap_77=x1") {
		t.Errorf("sent %t, %v after %q", sent, err, site.got)
	}
	site = &pictureSite{page: strings.Replace(pictureForm, "name=imagestring", "name=another", 1)}
	client = pictureClient(t, site.serve(t), bySelector, nameAndPassword())
	client.ShowPicture()
	if sent, err := client.SignIn(t.Context()); sent || kindOf(err) != core.IndexerNoLoginForm || len(site.got) != 1 {
		t.Errorf("without the field: sent %t, %v after %q", sent, err, site.got)
	}
}

func TestAnswerThatIsNone(t *testing.T) {
	t.Parallel()
	site := &pictureSite{page: pictureForm, picture: pictureOf(t, png.Encode, 120)}
	client := pictureClient(t, site.serve(t), formSource(usualForm+usualPicture+usualEnd), nameAndPassword())
	for _, form := range []string{"", "{", `{"page":""}`, `{"page":"http://site.test/","form":{"picture":{"field":"` + strings.Repeat("x", 40<<10) + `"}}}`} {
		if err := client.AnswerPicture([]byte(form), "x"); err == nil {
			t.Errorf("%.20q is taken", form)
		}
	}
	if sent, err := client.SignIn(context.WithoutCancel(t.Context())); sent || kindOf(err) != core.IndexerNeedsPicture {
		t.Errorf("afterwards: sent %t, %v", sent, err)
	}
}
