package helper

import (
	"encoding/json"
	"math"
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

// This file has everything that Bloom takes from a helper. The rules for its cookies are those
// of outbound.NewPass.

type passAnswer struct {
	Status   string
	Solution *struct {
		// URL is where the browser ended.
		URL       string
		UserAgent string
		Cookies   []browserCookie
	}
}

// browserCookie is how a browser tells one. Its end is Expiry in the driver of the browser, and
// Expires in the guide of the helper, in seconds since 1970. Without one, or with a negative
// one, it ends with the browser.
type browserCookie struct {
	Name, Value, Domain, Path string
	Secure                    bool
	Expiry, Expires           *float64
}

// passOf reads the answer for a site. A browser that ended at another origin shows nothing
// about this one, so nothing of it counts.
func passOf(response outbound.Response, home string, now time.Time) (outbound.Pass, time.Time, error) {
	failed := func(reason core.IndexerHelperReason) (outbound.Pass, time.Time, error) {
		return outbound.Pass{}, time.Time{}, &core.IndexerHelperError{Reason: reason}
	}
	var said passAnswer
	if json.Unmarshal(response.Body, &said) != nil || said.Status == "" {
		return failed(core.HelperOther)
	}
	if response.Status != http.StatusOK || said.Status != "ok" || said.Solution == nil {
		return failed(core.HelperFailed)
	}
	ended, endedErr := outbound.Origin(withoutQuery(said.Solution.URL))
	asked, askedErr := outbound.Origin(home)
	if endedErr != nil || askedErr != nil || ended != asked {
		return failed(core.HelperFailed)
	}
	cookies := make([]*http.Cookie, 0, len(said.Solution.Cookies))
	for _, one := range said.Solution.Cookies {
		cookies = append(cookies, one.cookie(now))
	}
	pass, ends, err := outbound.NewPass(home, cookies, said.Solution.UserAgent, now)
	if err != nil {
		return failed(core.HelperFailed)
	}
	return pass, ends, nil
}

func (b browserCookie) cookie(now time.Time) *http.Cookie {
	cookie := &http.Cookie{Name: b.Name, Value: b.Value, Domain: b.Domain, Path: b.Path, Secure: b.Secure} //nolint:gosec // Bloom reads this cookie, and sets none.
	end := b.Expiry
	if end == nil {
		end = b.Expires
	}
	if end == nil || *end < 0 {
		return cookie
	}
	left := *end - float64(now.Unix())
	if cookie.MaxAge = int(math.Min(left, 1<<30)); left < 1 {
		cookie.MaxAge = -1 // It is over already.
	}
	return cookie
}
