package bydefinition

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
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

// SameLogin tells that these settings have the same name and password for the site. A code of an
// app is no part of them, and neither is what else the form has.
func (c *Client) SameLogin(values map[string]string) bool {
	return maps.Equal(c.site.Login(), c.site.With(values).Login())
}

// SignIn sends the name and the password once, and then looks whether the site knows the
// account. sent is false when the site never got them. The session of before is gone. Only
// what Bloom has read counts as a refusal; the rest is IndexerLoginUnclear.
func (c *Client) SignIn(ctx context.Context) (sent bool, err error) {
	if c.site.UsedCode() {
		return false, reply.Failure("login", core.IndexerNeedsCode)
	}
	c.guard.ReplaceCookies(outbound.PastedCookies(strings.Join(c.site.Definition.Login.Cookies, "; ")), true)
	shows, answered := c.showsPicture, c.answered
	c.showsPicture, c.answered = false, nil
	request, run, err := c.signInRequest(ctx, shows, answered)
	if err != nil {
		c.guard.ReplaceCookies(nil, true)
		return false, err
	}
	if sent, err = c.sendPassword(ctx, request, run); err == nil && c.site.Definition.Login.Test != nil {
		if err = reply.Pause(ctx, c.gap, c.admit); err == nil {
			err = c.lookAfterSignIn(ctx)
		}
	}
	if err != nil {
		c.guard.ReplaceCookies(nil, true)
	}
	if failed, ok := errors.AsType[*core.IndexerError](err); ok && answered != nil && failed.Kind == core.IndexerLoginRefused {
		err = reply.Failure("login", core.IndexerLoginOrPictureRefused)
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
		return false, notSent(refused)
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
	if c.site.Definition.Login.Test == nil {
		return true, c.judgeWithoutTest(ctx, run, response.Body)
	}
	return true, nil
}

// notSent is the reason of a sign-in that ended before the password went out. A form can lead
// to another host. To allow that host does not help, because only the origin gets a password.
func notSent(refused *outbound.Error) error {
	failed := reply.GuardFailure("login", refused)
	if blocked, ok := errors.AsType[*core.IndexerError](failed); ok && refused.Reason == outbound.RefusedHost {
		blocked.Reason = reasonLoginElsewhere
	}
	return failed
}

// reasonLoginElsewhere is for a login form that leads to another host.
const reasonLoginElsewhere = "login_elsewhere"

// judgeWithoutTest is for the few definitions that do not say how a signed-in person is known.
// A page without a form, and with a cookie of the site, is all that they show.
func (c *Client) judgeWithoutTest(ctx context.Context, run definition.Run, page []byte) error {
	form, err := c.reader.ShowsLoginForm(ctx, c.site.Definition, run, page)
	kept, _ := c.cookies.Kept()
	switch {
	case err != nil || !form && len(kept) <= len(c.site.Definition.Login.Cookies):
		return reply.Failure("login", core.IndexerLoginUnclear)
	case form:
		return reply.Failure("login", core.IndexerLoginRefused)
	}
	return nil
}

// signInRequest has the name and the password. A site with a form is asked for its page first.
func (c *Client) signInRequest(ctx context.Context, showsPicture bool, answered *answeredPicture) (definition.Request, definition.Run, error) {
	if !c.site.ByForm() {
		request, run, err := c.site.SignInRequest(ctx, c.clock.Now())
		if err != nil {
			return request, run, fmt.Errorf("build the sign-in: %w", err)
		}
		return request, run, nil
	}
	request, run, err := c.site.FormRequest(ctx, c.clock.Now())
	if err != nil {
		return request, run, fmt.Errorf("build the page of the login form: %w", err)
	}
	if answered != nil {
		c.guard.ReplaceCookies(answered.Cookies, true)
		request, err = c.fillAndSubmit(ctx, run, answered.Form, answered.Page, answered.text)
		return request, run, err
	}
	form, page, err := c.readForm(ctx, request, run)
	if err != nil {
		return request, run, err
	}
	if form.Picture != nil && !showsPicture {
		return request, run, reply.Failure("login", core.IndexerNeedsPicture)
	}
	if err = reply.Pause(ctx, c.gap, c.admit); err != nil {
		return request, run, err
	}
	if form.Picture != nil {
		return request, run, c.showPicture(ctx, run, form, page)
	}
	request, err = c.fillAndSubmit(ctx, run, form, page, "")
	return request, run, err
}

func (c *Client) fillAndSubmit(ctx context.Context, run definition.Run, form definition.Form, page, answer string) (definition.Request, error) {
	form, err := c.site.FillForm(ctx, run, form, answer)
	if errors.Is(err, definition.ErrTooMuchOutput) {
		return definition.Request{}, reply.Failure("login", core.IndexerTooLarge)
	}
	if err != nil {
		return definition.Request{}, err
	}
	request, err := c.site.SubmitRequest(ctx, run, form, page)
	if errors.Is(err, definition.ErrNoForm) {
		err = reply.Failure("login", core.IndexerNoLoginForm)
	}
	return request, err
}

func (c *Client) readForm(ctx context.Context, request definition.Request, run definition.Run) (form definition.Form, page string, err error) {
	ctx, cancel := context.WithTimeout(ctx, signInCallTime)
	defer cancel()
	response, done, err := c.receive(ctx, request, maxSearchBytes)
	defer done()
	if err != nil {
		return form, "", reply.GuardFailure("login", err)
	}
	if limited := c.limitOf(response); limited != nil {
		return form, "", limited
	}
	if kind := reply.StatusKind(response.Status); kind == core.IndexerUnauthorized {
		return form, "", reply.Failure("login", core.IndexerNoLoginForm) // It wants something else before the form.
	} else if kind != "" {
		return form, "", reply.Failure("login", kind)
	}
	form, err = c.reader.ReadForm(ctx, c.site.Definition, run, response.Body)
	if errors.Is(err, definition.ErrNoForm) {
		return form, "", reply.Failure("login", core.IndexerNoLoginForm)
	}
	if err != nil {
		return form, "", reply.Failure("login", kindOfReading(err))
	}
	return form, response.Address.Reveal(), nil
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
