package helper_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/helper"
)

const (
	siteAddress = "https://site.test"
	passkey     = "0123456789abcdef"
	chrome      = "Mozilla/5.0 (X11; Linux x86_64) Chrome/143.0.0.0"
)

// checkOf is a check at a site with this passkey.
func checkOf(page string) helper.Check {
	return helper.Check{Home: siteAddress + "/", Page: page, HoldsSecret: func(address string) bool { return strings.Contains(address, passkey) }}
}

func solution(change func(map[string]any)) http.HandlerFunc {
	found := map[string]any{
		"url": siteAddress + "/list.php?q=a", "status": 200, "userAgent": chrome, "headers": map[string]string{}, "response": "",
		"cookies": []map[string]any{
			{"name": "cf_clearance", "value": "proof-0123456789", "domain": ".site.test", "path": "/", "secure": true, "httpOnly": true, "sameSite": "None", "expiry": 1798894800}, // 13:00
		},
	}
	if change != nil {
		change(found)
	}
	text, err := json.Marshal(map[string]any{"status": "ok", "message": "Challenge solved!", "solution": found, "startTimestamp": 1, "endTimestamp": 2, "version": "3.5.2"})
	if err != nil {
		panic(err)
	}
	return says(http.StatusOK, string(text))
}

func passing(t *testing.T, answer http.HandlerFunc) *fixture {
	t.Helper()
	f := newFixture(t, answer)
	f.stored = &core.IndexerHelper{ID: "one", Address: home}
	return f
}

// SD-9: the whole body of a call. A page goes out only when Bloom has built its address and no
// credential is in it, and else the address of the site.
func TestSD9WhatTheHelperGets(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ page, want string }{
		"the page of a search":         {siteAddress + "/list.php?q=a+film&c=1", siteAddress + "/list.php?q=a+film&c=1"},
		"a link of the site":           {"", siteAddress + "/"},
		"a passkey in the query":       {siteAddress + "/list.php?q=a&passkey=" + passkey, siteAddress + "/"},
		"a passkey in the path":        {siteAddress + "/rss/" + passkey + "/list", siteAddress + "/"},
		"a page of another host":       {"https://files.test/list.php", siteAddress + "/"},
		"another port of the site":     {"https://site.test:8443/list.php", siteAddress + "/"},
		"the site without its HTTPS":   {"http://site.test/list.php", siteAddress + "/"},
		"a page that is no address":    {"list.php", siteAddress + "/"},
		"a name that begins with site": {"https://site.test.example/list.php", siteAddress + "/"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := passing(t, solution(nil))
			if _, _, err := f.Pass(t.Context(), checkOf(test.page)); err != nil {
				t.Fatal(err)
			}
			want := `POST /v1 application/json {"cmd":"request.get","url":"` + test.want + `","maxTimeout":25000,"returnOnlyCookies":true}`
			if !slices.Equal(f.calls(), []string{want}) {
				t.Errorf("the helper got %q, want %q", f.calls(), want)
			}
		})
	}
	f := passing(t, solution(nil))
	check := checkOf("")
	check.Home = siteAddress + "/" + passkey
	if _, _, err := f.Pass(t.Context(), check); reasonOf(err) != "helper_failed" || len(f.calls()) != 0 {
		t.Errorf("a site with a credential in its own address: %v, and the calls %q", err, f.calls())
	}
}

// SD-9: what Bloom takes from the helper, and from when on it counts no more.
func TestSD9WhatBloomTakes(t *testing.T) {
	t.Parallel()
	cookie := func(name, domain string, more ...any) map[string]any {
		one := map[string]any{"name": name, "value": name + "-0123456789", "domain": domain, "path": "/", "secure": true}
		for index := 0; index < len(more); index += 2 {
			one[fmt.Sprint(more[index])] = more[index+1]
		}
		return one
	}
	cookies := func(all ...map[string]any) func(map[string]any) {
		return func(found map[string]any) { found["cookies"] = all }
	}
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		change func(map[string]any)
		want   []string
		ends   time.Duration
	}{
		"the proof with its end":            {nil, []string{"cf_clearance"}, time.Hour},
		"the end as the guide writes it":    {cookies(cookie("cf_clearance", ".site.test", "expires", 1798893000.5)), []string{"cf_clearance"}, 30 * time.Minute},
		"a proof for a year":                {cookies(cookie("cf_clearance", ".site.test", "expiry", 1830294000)), []string{"cf_clearance"}, 24 * time.Hour},
		"a proof until the browser ends":    {cookies(cookie("cf_clearance", "site.test", "expires", -1)), []string{"cf_clearance"}, 24 * time.Hour},
		"a proof that is over":              {cookies(cookie("cf_clearance", ".site.test", "expiry", 1798891100)), nil, 24 * time.Hour},
		"the other cookies of the check":    {cookies(cookie("__cf_bm", ".site.test"), cookie("cf_chl_rc_m", "site.test")), []string{"__cf_bm", "cf_chl_rc_m"}, 24 * time.Hour},
		"a guest session of the site":       {cookies(cookie("session", "site.test"), cookie("cf_clearance", ".site.test")), []string{"cf_clearance"}, 24 * time.Hour},
		"a proof for another host":          {cookies(cookie("cf_clearance", ".other.test")), nil, 24 * time.Hour},
		"a proof for a host below the site": {cookies(cookie("cf_clearance", "files.site.test")), nil, 24 * time.Hour},
		"a value with a line in it":         {cookies(cookie("cf_clearance", "site.test", "value", "a\r\nX-Evil: 1")), nil, 24 * time.Hour},
		"no cookie at all":                  {cookies(), nil, 24 * time.Hour},
		"a page with a mark":                {func(found map[string]any) { found["url"] = siteAddress + "/index.php#top" }, []string{"cf_clearance"}, time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pass, ends, err := passing(t, solution(test.change)).Pass(t.Context(), checkOf(""))
			if err != nil {
				t.Fatal(err)
			}
			names := make([]string, 0, len(pass.Cookies))
			for _, one := range pass.Cookies {
				names = append(names, one.Name)
			}
			if !slices.Equal(names, test.want) || pass.Browser != chrome || ends.Sub(now).Round(time.Second) != test.ends {
				t.Errorf("the pass has %q of %q for %s, want %q for %s", names, pass.Browser, ends.Sub(now), test.want, test.ends)
			}
		})
	}
}

// SD-9: an answer that says nothing about the site is a failure of the helper, without its text.
func TestSD9AnswersWithoutAPass(t *testing.T) {
	t.Parallel()
	change := func(name string, value any) http.HandlerFunc {
		return solution(func(found map[string]any) { found[name] = value })
	}
	for name, test := range map[string]struct {
		answer http.HandlerFunc
		want   string
	}{
		"the browser ended at another host": {change("url", "https://other.test/"), "helper_failed"},
		"the browser ended without HTTPS":   {change("url", "http://site.test/"), "helper_failed"},
		"no name of the browser":            {change("userAgent", ""), "helper_failed"},
		"a name with a line in it":          {change("userAgent", "Chrome\r\nX-Evil: 1"), "helper_failed"},
		"a name that is a book":             {change("userAgent", strings.Repeat("x", 513)), "helper_failed"},
		"its time is over":                  {says(http.StatusInternalServerError, `{"status":"error","message":"Error: Error solving the challenge. Timeout after 25.0 seconds.","version":"3.5.2"}`), "helper_failed"},
		"no solution":                       {says(http.StatusOK, `{"status":"ok","version":"3.5.2"}`), "helper_failed"},
		"a web page":                        {says(http.StatusOK, "<html>Router</html>"), "not_a_helper"},
		"a redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
		}, "not_a_helper"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := passing(t, test.answer)
			pass, _, err := f.Pass(t.Context(), checkOf(""))
			if reasonOf(err) != test.want || pass.Browser != "" || len(pass.Cookies) != 0 || len(f.calls()) != 1 || strings.Contains(err.Error(), "site.test") {
				t.Errorf("%v with %+v after %d calls, want %s", err, pass, len(f.calls()), test.want)
			}
		})
	}
}

// SD-9: the page of a site does not open in the browser. The real helper then answers later than
// Bloom waits. It is not away, so it is not the one to start again.
func TestSD9PageThatDoesNotOpen(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		isThere bool
		want    string
	}{
		"the helper answers other calls": {true, "helper_failed"},
		"the helper hangs":               {false, "timeout"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var opened atomic.Bool
			f := passing(t, func(w http.ResponseWriter, r *http.Request) {
				if opened.Swap(true) && test.isThere {
					says(http.StatusOK, ready)(w, r)
					return
				}
				<-r.Context().Done()
			})
			f.PassLimit = 500 * time.Millisecond
			if _, _, err := f.Pass(t.Context(), checkOf("")); reasonOf(err) != test.want || len(f.calls()) != 2 {
				t.Errorf("%v after %q, want %s", err, f.calls(), test.want)
			}
		})
	}
}

// IX-10 for a pass: a helper whose name leads to this machine by now gets nothing.
func TestSD9PassKeepsTheAddressRules(t *testing.T) {
	t.Parallel()
	f := passing(t, solution(nil))
	f.names["helper.test"] = []string{"127.0.0.1"}
	if _, _, err := f.Pass(t.Context(), checkOf("")); reasonOf(err) != "forbidden_address" || len(f.dialed()) != 0 {
		t.Errorf("%v, and connections to %q", err, f.dialed())
	}
}
