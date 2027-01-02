package outbound

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// maxCookies is how many cookies of one site Bloom keeps. Together they have at most
	// MaxSecretBytes.
	maxCookies = 50
	// minCookieSecret is from where on a value is a secret. A shorter one, such as a language
	// or the number of an account, is in ordinary links too.
	minCookieSecret = 8
)

// Cookie is one that a site has set, or a part of one that a person copied from a browser.
type Cookie struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Domain is empty for the host alone.
	Domain string `json:"domain,omitempty"`
	Path   string `json:"path"`
	Secure bool   `json:"secure,omitempty"`
	// Expires is zero for one that lasts as long as the session.
	Expires time.Time `json:"expires,omitzero"`
	// Pasted is the text from a browser as it is. Nobody knows its path, so each new cookie
	// with its name takes its place.
	Pasted string `json:"pasted,omitempty"`
}

// PastedCookies takes the value of a Cookie header apart.
func PastedCookies(text string) []Cookie {
	var cookies []Cookie
	for part := range strings.SplitSeq(text, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, value, _ := strings.Cut(part, "=")
		cookies = append(cookies, Cookie{Name: name, Value: value, Path: "/", Pasted: part})
	}
	return cookies
}

// Cookies are the ones of one origin. They go only there, and only the origin sets them.
type Cookies struct {
	now func() time.Time

	mu      sync.Mutex
	kept    []Cookie
	changed bool
}

// NewCookies begins with these.
func NewCookies(kept []Cookie, now func() time.Time) *Cookies {
	return &Cookies{now: now, kept: slices.Clone(kept)}
}

// Kept returns the cookies, and whether the site has changed them.
func (c *Cookies) Kept() (kept []Cookie, changed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.kept), c.changed
}

func (c *Cookies) replace(kept []Cookie, changed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.kept, c.changed = slices.Clone(kept), changed
}

// header is the Cookie header for a call to the origin. One with a longer path comes first,
// as in a browser. It leaves out those whose name without tells, which can be nil.
func (c *Cookies) header(target *url.URL, without func(name string) bool) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	fitting := slices.DeleteFunc(slices.Clone(c.kept), func(one Cookie) bool {
		return without != nil && without(one.Name) || one.isOver(now) || one.Secure && target.Scheme != "https" || !pathFits(one.Path, target.EscapedPath())
	})
	slices.SortStableFunc(fitting, func(a, b Cookie) int { return len(b.Path) - len(a.Path) })
	return headerOf(fitting)
}

func headerOf(cookies []Cookie) string {
	parts := make([]string, 0, len(cookies))
	for _, one := range cookies {
		if one.Pasted != "" {
			parts = append(parts, one.Pasted)
			continue
		}
		parts = append(parts, one.Name+"="+one.Value)
	}
	return strings.Join(parts, "; ")
}

func (c Cookie) isOver(now time.Time) bool { return !c.Expires.IsZero() && !now.Before(c.Expires) }

// pathFits follows RFC 6265, section 5.1.4.
func pathFits(path, target string) bool {
	if target == "" {
		target = "/"
	}
	rest, below := strings.CutPrefix(target, path)
	return below && (rest == "" || strings.HasSuffix(path, "/") || rest[0] == '/')
}

// take keeps what an answer of the origin sets, and returns the new values. It leaves out
// those whose name without tells.
func (c *Cookies) take(target *url.URL, header http.Header, without func(name string) bool) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	var values []string
	for _, line := range header.Values("Set-Cookie") {
		parsed, err := http.ParseSetCookie(line)
		if err != nil || without != nil && without(parsed.Name) {
			continue // A browser leaves a broken one out too.
		}
		if cookie, ok := cookieOf(parsed, target, now); ok && c.put(cookie, now) {
			values = append(values, cookie.Value)
		}
	}
	return values
}

// cookieOf applies the rules of RFC 6265, section 5.3, for one origin.
func cookieOf(parsed *http.Cookie, target *url.URL, now time.Time) (Cookie, bool) {
	cookie := Cookie{Name: parsed.Name, Value: parsed.Value, Path: parsed.Path, Secure: parsed.Secure}
	if date, ok := cookieDate(parsed.RawExpires); ok {
		cookie.Expires = date
	}
	if parsed.Quoted {
		cookie.Value = `"` + parsed.Value + `"`
	}
	host := target.Hostname()
	if domain := strings.ToLower(strings.TrimPrefix(parsed.Domain, ".")); domain != "" && domain != host {
		// A browser also refuses a whole top domain. A longer public suffix, such as co.uk, does
		// not matter here: the cookie goes only to the origin in any case.
		if !strings.Contains(domain, ".") || !strings.HasSuffix(host, "."+domain) {
			return Cookie{}, false
		}
		cookie.Domain = domain
	}
	if !strings.HasPrefix(cookie.Path, "/") {
		cookie.Path = directoryOf(target.EscapedPath())
	}
	switch {
	case parsed.MaxAge > 0:
		cookie.Expires = core.NormalizeTime(now.Add(time.Duration(min(parsed.MaxAge, 1<<30)) * time.Second))
	case parsed.MaxAge < 0:
		cookie.Expires = now
	}
	return cookie, !cookie.Secure || target.Scheme == "https"
}

// directoryOf is the path of a cookie that names none.
func directoryOf(path string) string {
	if last := strings.LastIndexByte(path, '/'); last > 0 {
		return path[:last]
	}
	return "/"
}

// put reports whether the cookie is there afterwards and was not before. One over the limits
// is left out.
func (c *Cookies) put(cookie Cookie, now time.Time) bool {
	isSame := func(one Cookie) bool {
		return one.Name == cookie.Name && (one.Pasted != "" || one.Domain == cookie.Domain && one.Path == cookie.Path)
	}
	at := slices.IndexFunc(c.kept, isSame)
	if cookie.isOver(now) {
		c.kept = slices.DeleteFunc(c.kept, isSame)
		c.changed = c.changed || at >= 0
		return false
	}
	if at >= 0 && c.kept[at].Pasted == "" && c.kept[at].Value == cookie.Value && c.kept[at].Secure == cookie.Secure {
		if movesEnd(c.kept[at].Expires, cookie.Expires, now) {
			c.kept[at].Expires, c.changed = cookie.Expires, true
		}
		return false
	}
	next := slices.DeleteFunc(slices.Clone(c.kept), func(one Cookie) bool { return one.isOver(now) })
	if at = slices.IndexFunc(next, isSame); at < 0 {
		at, next = len(next), append(next, cookie)
	}
	next = append(next[:at:at], slices.DeleteFunc(next[at:], isSame)...) // A pasted one can be there twice.
	next = slices.Insert(next, at, cookie)
	if len(next) > maxCookies || len(headerOf(next)) > MaxSecretBytes {
		return false
	}
	c.kept, c.changed = next, true
	return true
}

// movesEnd tells that the end of a cookie has changed enough to store it. Most sites move it a
// little with each answer, and storing it each time would be a write for each call. Until the
// next such move, the stored end counts, which is the earlier one.
func movesEnd(stored, next, now time.Time) bool {
	if stored.IsZero() || next.IsZero() || next.Before(stored) {
		return !next.Equal(stored)
	}
	return next.Sub(stored) >= min(time.Hour, stored.Sub(now)/4)
}

// CookieSecrets returns what of the value of a cookie is a secret: the value and its decoded
// form, when they are long enough. A page can repeat either of them in a link.
func CookieSecrets(value string) []core.SecretText {
	value = strings.Trim(strings.TrimSpace(value), `"`)
	var secrets []core.SecretText
	if len(value) >= minCookieSecret {
		secrets = append(secrets, core.NewSecretText(value))
	}
	if decoded, err := url.PathUnescape(value); err == nil && decoded != value && len(decoded) >= minCookieSecret {
		secrets = append(secrets, core.NewSecretText(decoded))
	}
	return secrets
}
