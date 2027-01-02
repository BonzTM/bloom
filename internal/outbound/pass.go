package outbound

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	maxBrowserBytes = 512
	maxPassTime     = 24 * time.Hour
	clearanceCookie = "cf_clearance"
)

// ErrNoPass reports an answer of a helper that Bloom cannot use. It never has a part of it.
var ErrNoPass = errors.New("the answer has no usable pass for a bot check")

// Pass lets the calls to an origin through its bot check: the cookies of the check, and the
// name of the browser that got them. Both go to the origin only. The zero value is none.
type Pass struct {
	Cookies []Cookie `json:"cookies"`
	Browser string   `json:"browser"`
}

// isCheckCookie knows the cookies of a bot check by the names that Cloudflare documents. So
// one of the site itself, such as its session, never mixes with them.
// https://developers.cloudflare.com/fundamentals/reference/policies-compliances/cloudflare-cookies/
func isCheckCookie(name string) bool {
	return name == clearanceCookie || name == "__cf_bm" || strings.HasPrefix(name, "cf_chl_")
}

// NewPass takes from the cookies of another browser what belongs to the check of this origin,
// by the same rules as for an answer of the origin. ends is when it is over: with the proof of
// the check, and after a day at the latest.
func NewPass(origin string, found []*http.Cookie, browser string, now time.Time) (pass Pass, ends time.Time, err error) {
	target, err := originOf(origin)
	if err != nil {
		return Pass{}, time.Time{}, err
	}
	if browser == "" || len(browser) > maxBrowserBytes || strings.ContainsFunc(browser, func(r rune) bool { return r < ' ' || r > '~' }) {
		return Pass{}, time.Time{}, ErrNoPass
	}
	kept := NewCookies(nil, func() time.Time { return now })
	for _, one := range found {
		if one.Valid() != nil || !isCheckCookie(one.Name) {
			continue
		}
		if cookie, ok := cookieOf(one, target, now); ok {
			kept.put(cookie, now)
		}
	}
	pass.Cookies, _ = kept.Kept()
	pass.Browser, ends = browser, now.Add(maxPassTime)
	for _, cookie := range pass.Cookies {
		if cookie.Name == clearanceCookie && !cookie.Expires.IsZero() && cookie.Expires.Before(ends) {
			ends = cookie.Expires
		}
	}
	return pass, ends, nil
}

// UsePass puts a pass in the place of the one before. Its cookies are secrets from now on, and
// now tells when one of them is over.
func (c *Client) UsePass(pass Pass, now func() time.Time) {
	for _, cookie := range pass.Cookies {
		c.addSecret(cookie.Value)
	}
	c.passMu.Lock()
	defer c.passMu.Unlock()
	c.pass, c.browser = NewCookies(pass.Cookies, now), pass.Browser
}

// Pass returns the one in use, and whether the origin has changed it since UsePass.
func (c *Client) Pass() (pass Pass, changed bool) {
	cookies, browser := c.passInUse()
	if cookies == nil || browser == "" {
		return Pass{}, false
	}
	pass.Browser = browser
	pass.Cookies, changed = cookies.Kept()
	return pass, changed
}

func (c *Client) passInUse() (*Cookies, string) {
	c.passMu.Lock()
	defer c.passMu.Unlock()
	return c.pass, c.browser
}

// introduce is the one place that tells the origin who calls: by the cookies of its session,
// by those of a pass, and by the name of the browser. No other host gets any of it.
func (c *Client) introduce(request *http.Request) {
	pass, browser := c.passInUse()
	hasPass := browser != ""
	cookies := request.Header.Values("Cookie")
	if c.cookies != nil {
		cookies = []string{c.cookies.header(request.URL, func(name string) bool { return hasPass && isCheckCookie(name) })}
	}
	if hasPass {
		cookies = append(slices.Clone(cookies), pass.header(request.URL, nil))
		request.Header.Set("User-Agent", browser)
	}
	request.Header.Del("Cookie")
	if text := strings.Join(slices.DeleteFunc(cookies, func(one string) bool { return one == "" }), "; "); text != "" {
		request.Header.Set("Cookie", text)
	}
}

// keepCookies is the one place that takes what the origin sets. What belongs to the check goes
// into the pass, and never into the session.
func (c *Client) keepCookies(request *http.Request, header http.Header) {
	pass, browser := c.passInUse()
	var values []string
	if browser != "" {
		values = pass.take(request.URL, header, func(name string) bool { return !isCheckCookie(name) })
	}
	if c.cookies != nil {
		values = append(values, c.cookies.take(request.URL, header, func(name string) bool { return browser != "" && isCheckCookie(name) })...)
	}
	for _, value := range values {
		c.addSecret(value)
	}
}

// HoldsSecretInAddress finds a credential of the origin anywhere in an address, by the rules
// for the address of another host.
func (c *Client) HoldsSecretInAddress(address string) bool {
	target, refused := c.target(c.origin, address, false)
	if refused != nil {
		return true // Nobody should get such an address.
	}
	return c.secretInAddress(target) || slices.ContainsFunc(strings.Split(target.RawQuery, "&"), c.secretInParameter) ||
		c.holdsSecret(target.Fragment)
}
