package bydefinition

import (
	"context"
	"net/url"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

// reasonElsewhere is for a check at a host that the operator allowed. Nobody can pass it for
// the site.
const reasonElsewhere = "bot_check_elsewhere"

// get, post, and signIn make every call of a site. A bot check in place of the site is an error here,
// so its status and its page never count as an answer of the site.
func (c *Client) get(ctx context.Context, request outbound.Request) (outbound.Response, error) {
	return c.pastBotCheck(c.guard.Get(ctx, request))
}

func (c *Client) post(ctx context.Context, post outbound.Post) (outbound.Response, error) {
	return c.pastBotCheck(c.guard.Post(ctx, post))
}

func (c *Client) signIn(ctx context.Context, post outbound.Post) (outbound.Response, error) {
	return c.pastBotCheck(c.guard.SignIn(ctx, post))
}

// pastBotCheck knows the check only by the header that Cloudflare documents for it: "the
// Challenge Page response will have the cf-mitigated header present and set to challenge".
// https://developers.cloudflare.com/cloudflare-challenges/challenge-types/challenge-pages/detect-response/
func (c *Client) pastBotCheck(response outbound.Response, err error) (outbound.Response, error) {
	if err != nil || response.Header.Get("Cf-Mitigated") != "challenge" {
		return response, err
	}
	failed := &core.IndexerError{
		Operation: "call", Kind: core.IndexerNeedsHelper, RetryAfter: outbound.RetryAfter(response.Header, c.clock.Now()),
	}
	if host := c.otherHost(response.Address.Reveal()); host != "" {
		failed.Kind, failed.Reason, failed.Host = core.IndexerBlocked, reasonElsewhere, host
	}
	return response, failed
}

// otherHost is empty for an address at the origin of the site.
func (c *Client) otherHost(address string) string {
	own, ownErr := outbound.Origin(c.site.Address)
	parsed, err := url.Parse(address)
	if err != nil || ownErr != nil || parsed.Scheme+"://"+parsed.Host == own {
		return ""
	}
	return parsed.Hostname()
}
