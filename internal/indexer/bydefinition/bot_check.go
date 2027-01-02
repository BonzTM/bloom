package bydefinition

import (
	"context"

	"github.com/BonzTM/bloom/internal/indexer/reply"
	"github.com/BonzTM/bloom/internal/outbound"
)

// Passes keeps what lets the calls of a site through its bot check. Only the service knows
// how to get one.
type Passes interface {
	// Open returns the pass of this moment. Its zero value is none.
	Open(ctx context.Context) outbound.Pass
	// Keep stores a pass that the site has changed.
	Keep(ctx context.Context, pass outbound.Pass)
	// Drop forgets the one of the last Open, because the check stands there again.
	Drop(ctx context.Context)
}

// get, post, and signIn make every call of a site. A bot check in place of the site is an error
// here.
func (c *Client) get(ctx context.Context, request outbound.Request) (outbound.Response, error) {
	return c.pastBotCheck(ctx, func() (outbound.Response, error) { return c.guard.Get(ctx, request) })
}

func (c *Client) post(ctx context.Context, post outbound.Post) (outbound.Response, error) {
	return c.pastBotCheck(ctx, func() (outbound.Response, error) { return c.guard.Post(ctx, post) })
}

func (c *Client) signIn(ctx context.Context, post outbound.Post) (outbound.Response, error) {
	return c.pastBotCheck(ctx, func() (outbound.Response, error) { return c.guard.SignIn(ctx, post) })
}

// pastBotCheck makes a call with the pass of the site, when there is one.
func (c *Client) pastBotCheck(ctx context.Context, call func() (outbound.Response, error)) (outbound.Response, error) {
	if c.passes != nil {
		c.guard.UsePass(c.passes.Open(ctx), c.clock.Now)
	}
	answer, err := call()
	response, checked := reply.PastBotCheck(answer, err, c.site.Address, c.clock.Now())
	if err != nil || checked == nil {
		c.keepPass(ctx)
		return response, checked
	}
	if !response.IsFrom(c.site.Address) {
		return response, checked // Nobody can pass the check of another host for the site.
	}
	c.checkedPage = ""
	if response.Redirects == 0 && !c.followsLink {
		c.checkedPage = response.Address.Reveal()
	}
	if c.passes != nil {
		c.passes.Drop(ctx)
	}
	return response, checked
}

func (c *Client) keepPass(ctx context.Context) {
	if c.passes == nil {
		return
	}
	if pass, changed := c.guard.Pass(); changed {
		c.passes.Keep(ctx, pass)
	}
}

// Passes is nil for a site without the helper.
func (c *Client) Passes() Passes { return c.passes }

// CheckedPage is the address that met the last bot check, when Bloom has built it from the
// definition. It is empty for a link or a redirect of the site.
func (c *Client) CheckedPage() string { return c.checkedPage }

// HoldsSecretInAddress reports whether an address has a credential of the site in it.
func (c *Client) HoldsSecretInAddress(address string) bool {
	return c.guard.HoldsSecretInAddress(address)
}
