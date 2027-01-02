package bydefinition

import (
	"context"

	"github.com/BonzTM/bloom/internal/indexer/reply"
	"github.com/BonzTM/bloom/internal/outbound"
)

// get, post, and signIn make every call of a site. A bot check in place of the site is an error
// here.
func (c *Client) get(ctx context.Context, request outbound.Request) (outbound.Response, error) {
	return c.pastBotCheck(c.guard.Get(ctx, request))
}

func (c *Client) post(ctx context.Context, post outbound.Post) (outbound.Response, error) {
	return c.pastBotCheck(c.guard.Post(ctx, post))
}

func (c *Client) signIn(ctx context.Context, post outbound.Post) (outbound.Response, error) {
	return c.pastBotCheck(c.guard.SignIn(ctx, post))
}

func (c *Client) pastBotCheck(response outbound.Response, err error) (outbound.Response, error) {
	return reply.PastBotCheck(response, err, c.site.Address, c.clock.Now())
}
