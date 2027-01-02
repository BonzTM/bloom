package outbound

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

var cookieNow = time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)

func jarAt(now *time.Time, kept ...Cookie) *Cookies {
	return NewCookies(kept, func() time.Time { return *now })
}

func set(t *testing.T, jar *Cookies, address string, cookies ...string) {
	t.Helper()
	target, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	jar.take(target, http.Header{"Set-Cookie": cookies}, nil)
}

func sent(t *testing.T, jar *Cookies, address string) string {
	t.Helper()
	target, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	return jar.header(target, nil)
}

// Each rule for a cookie that a site sets: when it replaces another one, where it goes, and
// when it ends.
func TestCookiesOfASite(t *testing.T) {
	t.Parallel()
	const root = "https://site.test/"
	for name, test := range map[string]struct {
		at    string
		set   []string
		to    string
		later time.Duration
		want  string
	}{
		"kept in their order":                 {root, []string{"b=1", "a=2"}, root, 0, "b=1; a=2"},
		"the same name again":                 {root, []string{"a=1", "b=2", "a=3"}, root, 0, "a=3; b=2"},
		"the same name for another path":      {root + "x/y", []string{"a=1; Path=/", "a=2; Path=/x"}, root + "x/z", 0, "a=2; a=1"},
		"only below its path":                 {root, []string{"a=1; Path=/forum"}, root + "forums", 0, ""},
		"at its path":                         {root, []string{"a=1; Path=/forum"}, root + "forum/list.php?q=1", 0, "a=1"},
		"without a path, below its directory": {root + "forum/login.php", []string{"a=1"}, root + "list.php", 0, ""},
		"without a path, in its directory":    {root + "forum/login.php", []string{"a=1"}, root + "forum/list.php", 0, "a=1"},
		"over HTTPS only":                     {root, []string{"a=1; Secure"}, root, 0, "a=1"},
		"secure, over HTTP":                   {"http://site.test/", []string{"a=1; Secure"}, "http://site.test/", 0, ""},
		"for its parent domain":               {"https://www.site.test/", []string{"a=1; Domain=.site.test"}, "https://www.site.test/", 0, "a=1"},
		"for another domain":                  {root, []string{"a=1; Domain=other.test"}, root, 0, ""},
		"for a part of its name":              {"https://mysite.test/", []string{"a=1; Domain=site.test"}, "https://mysite.test/", 0, ""},
		"before its end":                      {root, []string{"a=1; Max-Age=60"}, root, 59 * time.Second, "a=1"},
		"after its end":                       {root, []string{"a=1; Max-Age=60"}, root, time.Minute, ""},
		"Max-Age before Expires":              {root, []string{"a=1; Max-Age=60; Expires=Fri, 01 Jan 2027 00:00:00 GMT"}, root, 0, "a=1"},
		"Expires":                             {root, []string{"a=1; Expires=Sat, 02 Jan 2027 12:00:30 GMT"}, root, time.Minute, ""},
		"taken away by Max-Age":               {root, []string{"a=1", "b=2", "a=; Max-Age=0"}, root, 0, "b=2"},
		"taken away by Expires":               {root, []string{"a=1", "a=gone; Expires=Thu, 01 Jan 1970 00:00:00 GMT"}, root, 0, ""},
		"taken away in an old form":           {root, []string{"a=1", "a=; Expires=Thu, 01-Jan-70 00:00:00 GMT"}, root, 0, ""},
		"taken away with a short day":         {root, []string{"a=1", "a=; Expires=Thu, 1 Jan 1970 00:00:00 GMT"}, root, 0, ""},
		"an end that nobody can read":         {root, []string{"a=1; Expires=soon"}, root, 1000 * time.Hour, "a=1"},
		"an escaped path":                     {root, []string{"a=1; Path=/a%20b"}, root + "a%20b/c", 0, "a=1"},
		"an escaped directory":                {root + "a%2Fb/login.php", []string{"a=1"}, root + "a%2Fb/list.php", 0, "a=1"},
		"an escaped slash is no directory":    {root + "a%2Fb", []string{"a=1"}, root + "a/c", 0, "a=1"},
		"for a whole top domain":              {root, []string{"a=1; Domain=test"}, root, 0, ""},
		"for a host below":                    {root, []string{"a=1; Domain=www.site.test"}, root, 0, ""},
		"control characters in the value":     {root, []string{"a=1\x01", "b=2\x7f", "c=3\r\nX: y", "d=4"}, root, 0, "d=4"},
		"no cookie":                           {root, []string{"", "=x", "a\x01=1", "b=2"}, root, 0, "b=2"},
	} {
		now := cookieNow
		jar := jarAt(&now)
		set(t, jar, test.at, test.set...)
		now = now.Add(test.later)
		if got := sent(t, jar, test.to); got != test.want {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
	}
}

// A site cannot fill the memory of Bloom with cookies. What is there stays.
func TestCookiesHaveALimit(t *testing.T) {
	t.Parallel()
	now := cookieNow
	jar := jarAt(&now)
	set(t, jar, "https://site.test/", "session=first")
	for index := range 100 {
		set(t, jar, "https://site.test/", "c"+strings.Repeat("x", index)+"=1")
	}
	if kept, _ := jar.Kept(); len(kept) != maxCookies || kept[0].Value != "first" {
		t.Errorf("%d cookies are kept, and the first is %q", len(kept), kept[0].Value)
	}
	// A header of exactly the limit fits, and one more byte does not.
	for more, want := range map[int]int{0: MaxSecretBytes, 1: len("a=1")} {
		jar = jarAt(&now)
		set(t, jar, "https://site.test/", "a=1", "b="+strings.Repeat("x", MaxSecretBytes-len("a=1; b=")+more))
		if got := len(sent(t, jar, "https://site.test/")); got != want {
			t.Errorf("with %d bytes more than the limit, %d are sent, want %d", more, got, want)
		}
	}
	jar = jarAt(&now)
	set(t, jar, "https://site.test/", "session=first", "big="+strings.Repeat("x", MaxSecretBytes), "small=1")
	if got := sent(t, jar, "https://site.test/"); got != "session=first; small=1" {
		t.Errorf("sent %.60q", got)
	}
}

// The cookie that a person copied from a browser has no paths. It goes out as it is, and what
// the site sets comes in its place.
func TestPastedCookieIsTheBeginning(t *testing.T) {
	t.Parallel()
	now := cookieNow
	const pasted = `uid=7; pass="a b"; odd; x==; =y`
	jar := jarAt(&now, PastedCookies(pasted)...)
	if got := sent(t, jar, "http://site.test/forum/"); got != pasted {
		t.Errorf("sent %q, want %q", got, pasted)
	}
	if _, changed := jar.Kept(); changed {
		t.Error("nothing has changed yet")
	}
	set(t, jar, "http://site.test/forum/x", "pass=new; Path=/forum")
	if got := sent(t, jar, "http://site.test/forum/"); got != "pass=new; uid=7; odd; x==; =y" {
		t.Errorf("sent %q", got)
	}
	if got := sent(t, jar, "http://site.test/"); strings.Contains(got, "a b") {
		t.Errorf("the old value is still sent: %q", got)
	}
	if _, changed := jar.Kept(); !changed {
		t.Error("the change is not seen")
	}
}

// A browser sends two cookies with one name when they have two paths. Which one the site sets
// anew is not known, so the new one stands for both.
func TestPastedCookieWithANameTwice(t *testing.T) {
	t.Parallel()
	now := cookieNow
	jar := jarAt(&now, PastedCookies("s=1; a=2; s=3")...)
	set(t, jar, "https://site.test/", "s=4; Path=/")
	if got := sent(t, jar, "https://site.test/"); got != "s=4; a=2" {
		t.Errorf("sent %q", got)
	}
}

// A cookie that the site sets again with the same value is no change to store.
func TestSameCookieIsNoChange(t *testing.T) {
	t.Parallel()
	now := cookieNow
	jar := jarAt(&now, Cookie{Name: "a", Value: "1", Path: "/"})
	set(t, jar, "https://site.test/", "a=1; Path=/")
	if _, changed := jar.Kept(); changed {
		t.Error("the same cookie is a change")
	}
}

// Most sites move the end of their cookie with each answer. That is stored when it matters, and
// not at each call.
func TestRenewedCookie(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		left time.Duration // until the stored end, or 0 for none
		line string
		want bool
		ends time.Duration
	}{
		"a little later":               {left: 50 * time.Minute, line: "a=1; Path=/; Max-Age=3600", ends: 50 * time.Minute},
		"more than a quarter later":    {left: 45 * time.Minute, line: "a=1; Path=/; Max-Age=3600", want: true, ends: time.Hour},
		"less than an hour of a month": {left: 30*24*time.Hour - 50*time.Minute, line: "a=1; Path=/; Max-Age=2592000", ends: 30*24*time.Hour - 50*time.Minute},
		"an hour of a month":           {left: 30*24*time.Hour - time.Hour, line: "a=1; Path=/; Max-Age=2592000", want: true, ends: 30 * 24 * time.Hour},
		"earlier":                      {left: 50 * time.Minute, line: "a=1; Path=/; Max-Age=2990", want: true, ends: 2990 * time.Second},
		"without an end":               {left: 50 * time.Minute, line: "a=1; Path=/", want: true},
		"with an end now":              {line: "a=1; Path=/; Max-Age=3600", want: true, ends: time.Hour},
	} {
		now := cookieNow
		stored := Cookie{Name: "a", Value: "1", Path: "/"}
		if test.left > 0 {
			stored.Expires = now.Add(test.left)
		}
		jar := jarAt(&now, stored)
		set(t, jar, "https://site.test/", test.line)
		kept, changed := jar.Kept()
		ends := time.Time{}
		if test.ends > 0 {
			ends = now.Add(test.ends)
		}
		if changed != test.want || len(kept) != 1 || !kept[0].Expires.Equal(ends) {
			t.Errorf("%s: changed %t, and the cookie is %+v, want %t and its end at %s", name, changed, kept, test.want, ends)
		}
	}
}

// SD-5: a new cookie is a secret at once, for the redirect that comes with it too. The cookies
// go to the site and nowhere else, and another host cannot set one.
func TestSD5CookiesStayWithTheirSite(t *testing.T) {
	t.Parallel()
	const secret = "fresh-0123456789"
	n := newNetwork()
	n.name("site.test", "10.0.0.5")
	n.name("cdn.test", "203.0.113.5")
	cdn := n.serve(t, "203.0.113.5:80", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Set-Cookie", "session=of-the-other-host")
		w.WriteHeader(http.StatusOK)
	})
	origin := n.serve(t, "10.0.0.5:80", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/leak":
			w.Header().Add("Set-Cookie", "session="+secret+"; Path=/")
			w.Header().Set("Location", "http://cdn.test/f?s="+secret+"&id=7")
			w.WriteHeader(http.StatusFound)
		case "/hide":
			w.Header().Set("Location", "http://cdn.test/"+secret+"/f")
			w.WriteHeader(http.StatusFound)
		}
	})
	now := cookieNow
	jar := jarAt(&now)
	client := n.client(t, Policy{Address: "http://site.test", Hosts: []string{"cdn.test"}, Redirects: 2, Cookies: jar})
	if client.HoldsSecret(secret) {
		t.Fatal("the value is a secret before it came")
	}
	header := http.Header{"Cookie": {"old=from-the-caller"}}
	if _, err := client.Get(t.Context(), Request{URL: "http://site.test/leak", Header: header, MaxBytes: limit}); err != nil {
		t.Fatal(err)
	}
	if calls := cdn.received(); len(calls) != 1 || calls[0].uri != "/f?id=7" || calls[0].header.Get("Cookie") != "" {
		t.Errorf("the other host got %+v", calls)
	}
	if _, err := client.Get(t.Context(), Request{URL: "http://site.test/hide", Header: header, MaxBytes: limit}); reasonOf(t, err) != RefusedSecret || len(cdn.received()) != 1 {
		t.Errorf("the value in a path: %v", err)
	}
	calls := origin.received()
	got := make([]string, 0, len(calls))
	for _, call := range calls {
		got = append(got, call.header.Get("Cookie"))
	}
	if want := []string{"", "session=" + secret}; !slices.Equal(got, want) {
		t.Errorf("the site got the cookies %q, want %q", got, want)
	}
	if kept, changed := jar.Kept(); len(kept) != 1 || kept[0].Value != secret || !changed || !client.HoldsSecret("x"+secret) {
		t.Errorf("kept %+v", kept)
	}
}

// A process goes on with the cookies that another one has stored. The values of both are
// secrets then: an answer can still repeat the old one.
func TestReplacedCookies(t *testing.T) {
	t.Parallel()
	const first, second = "first-0123456789", "second-0123456789"
	n := newNetwork()
	n.name("site.test", "10.0.0.5")
	origin := n.serve(t, "10.0.0.5:80", answer("x"))
	now := cookieNow
	client := n.client(t, Policy{Address: "http://site.test", Cookies: jarAt(&now, Cookie{Name: "s", Value: first, Path: "/"})})
	client.ReplaceCookies([]Cookie{{Name: "s", Value: second, Path: "/"}}, true)
	if _, err := client.Get(t.Context(), Request{URL: "http://site.test/", MaxBytes: limit}); err != nil {
		t.Fatal(err)
	}
	if got := origin.received()[0].header.Get("Cookie"); got != "s="+second || !client.HoldsSecret(first) || !client.HoldsSecret(second) {
		t.Errorf("the site got %q", got)
	}
}

// The value of a cookie counts as it is and decoded, and without its quotes.
func TestSecretsOfACookie(t *testing.T) {
	t.Parallel()
	for value, want := range map[string][]string{
		"7": nil, "12345678": {"12345678"}, `"quoted-12"`: {"quoted-12"}, "ab%2Fcd%3D12345": {"ab%2Fcd%3D12345", "ab/cd=12345"}, "%41%42%43": {"%41%42%43"}, "100%-of-it": {"100%-of-it"},
	} {
		var got []string
		for _, secret := range CookieSecrets(value) {
			got = append(got, secret.Reveal())
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", value, got, want)
		}
	}
}
