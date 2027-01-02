package bydefinition

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/indexer/reply"
	"github.com/BonzTM/bloom/internal/outbound"
)

// signInCallTime bounds each call of a sign-in, so that all of them fit into its turn.
const signInCallTime = 20 * time.Second

// SignsIn reports whether the site takes a name and a password.
func (c *Client) SignsIn() bool { return c.site.SignsIn() }

// Offers is what the definition says, without a call.
func (c *Client) Offers() core.IndexerCapabilities { return c.site.Definition.Offers() }

// isSignedOut tells that a call would be for nothing, because there is no session yet.
func (c *Client) isSignedOut() bool {
	if !c.site.SignsIn() {
		return false
	}
	kept, _ := c.cookies.Kept()
	return len(kept) == 0
}

// Login is what the site gets for a sign-in. Two clients with the same one have the same
// login.
func (c *Client) Login(ctx context.Context) (core.SecretText, error) {
	request, _, err := c.site.WithoutCode().SignInRequest(ctx, c.clock.Now())
	if err != nil {
		return core.SecretText{}, fmt.Errorf("build the sign-in: %w", err)
	}
	return core.NewSecretText(request.URL + "\n" + string(request.Form)), nil
}

// SignIn sends the name and the password once, and then looks whether the site knows the
// account. sent is false when the site never got them. The session of before is gone. Only
// what Bloom has read counts as a refusal; the rest is IndexerLoginUnclear.
func (c *Client) SignIn(ctx context.Context) (sent bool, err error) {
	if c.site.UsedCode() {
		return false, reply.Failure("login", core.IndexerNeedsCode)
	}
	request, run, err := c.site.SignInRequest(ctx, c.clock.Now())
	if err != nil {
		return false, fmt.Errorf("build the sign-in: %w", err)
	}
	c.guard.ReplaceCookies(nil, true)
	if sent, err = c.sendPassword(ctx, request, run); err == nil {
		if err = c.pause(ctx); err == nil {
			err = c.lookAfterSignIn(ctx)
		}
	}
	if err != nil {
		c.guard.ReplaceCookies(nil, true)
	}
	return sent, err
}

func (c *Client) sendPassword(ctx context.Context, request definition.Request, run definition.Run) (sent bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, signInCallTime)
	defer cancel()
	done := func() {}
	response, err := c.signIn(ctx, outbound.Post{
		URL: request.URL, Header: request.Header, ContentType: formType, Body: request.Form, MaxBytes: maxSearchBytes,
		Receive: func(ctx context.Context, body io.Reader) (data []byte, err error) {
			data, done, err = c.reader.Receive(ctx, body)
			return data, err
		},
	})
	defer func() { done() }()
	if refused, ok := errors.AsType[*outbound.Error](err); ok && !refused.Arrived {
		return false, reply.GuardFailure("login", err)
	}
	if _, isChecked := errors.AsType[*core.IndexerError](err); isChecked && response.Redirects == 0 {
		return false, reply.GuardFailure("login", err) // The check stood before the site, which never read them.
	}
	if err != nil {
		return true, reply.Failure("login", core.IndexerLoginUnclear)
	}
	if limited := c.limitOf(response); limited != nil {
		return true, limited
	}
	if response.Status < http.StatusInternalServerError {
		if refused, readErr := c.reader.RefusesLogin(ctx, c.site.Definition, run, response.Body); readErr == nil && refused {
			return true, reply.Failure("login", core.IndexerLoginRefused)
		}
	}
	if reply.StatusKind(response.Status) != "" {
		return true, reply.Failure("login", core.IndexerLoginUnclear)
	}
	return true, nil
}

// limitOf is for a site that wants no call for now, whatever else its answer says.
func (c *Client) limitOf(response outbound.Response) error {
	wait := outbound.RetryAfter(response.Header, c.clock.Now())
	if wait <= 0 && response.Status != http.StatusTooManyRequests {
		return nil
	}
	return c.failure("login", core.IndexerLimited, response)
}

// lookAfterSignIn decides. Many sites have a form for the login in the head of each page, so
// the form says something only without the element of a signed-in person.
func (c *Client) lookAfterSignIn(ctx context.Context) error {
	unclear := reply.Failure("login", core.IndexerLoginUnclear)
	request, run, _, err := c.site.LoginRequest(ctx, c.clock.Now())
	if err != nil {
		return fmt.Errorf("build the look at the login: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, signInCallTime)
	defer cancel()
	response, done, err := c.receive(ctx, request, maxSearchBytes)
	defer done()
	if err != nil {
		return unclear
	}
	if limited := c.limitOf(response); limited != nil {
		return limited
	}
	if reply.StatusKind(response.Status) != "" {
		return unclear
	}
	known, err := c.reader.KnowsLogin(ctx, c.site.Definition, run, response.Body)
	if err != nil {
		return unclear
	}
	if known {
		return nil
	}
	if form, err := c.reader.ShowsLoginForm(ctx, c.site.Definition, run, response.Body); err != nil || !form {
		return unclear
	}
	return reply.Failure("login", core.IndexerLoginRefused)
}
