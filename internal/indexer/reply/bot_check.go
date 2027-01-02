package reply

import (
	"net/url"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

// reasonElsewhere is for a check at a host that the operator allowed. Nobody can pass it for
// the site.
const reasonElsewhere = "bot_check_elsewhere"

// PastBotCheck makes an error of a bot check in place of the site, so its status and its page
// never count as an answer of the site. Every call of a site goes through it. address is the one
// of the site. It knows the check only by the header that Cloudflare documents for it: "the
// Challenge Page response will have the cf-mitigated header present and set to challenge".
// https://developers.cloudflare.com/cloudflare-challenges/challenge-types/challenge-pages/detect-response/
func PastBotCheck(response outbound.Response, err error, address string, now time.Time) (outbound.Response, error) {
	if err != nil || response.Header.Get("Cf-Mitigated") != "challenge" {
		return response, err
	}
	failed := &core.IndexerError{Operation: "call", Kind: core.IndexerNeedsHelper, RetryAfter: outbound.RetryAfter(response.Header, now)}
	if !response.IsFrom(address) {
		failed.Kind, failed.Reason, failed.Host = core.IndexerBlocked, reasonElsewhere, hostOf(response.Address.Reveal())
	}
	return response, failed
}

func hostOf(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}
