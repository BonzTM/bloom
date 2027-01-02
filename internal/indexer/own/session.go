package own

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"time"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/indexer/reply"
	"github.com/BonzTM/bloom/internal/outbound"
)

// login is how a site knows the account by its cookies.
type login struct {
	// ask sends the name and the password. It is nil for a site that only takes the cookie of a
	// browser.
	ask func(a account) request
	// look is a call that only an account gets a good answer to, and isGood reads it.
	look   func(a account) request
	isGood func(data []byte) bool
	// page is the name of the page with the form. Somebody without a session ends there.
	page string
	// signedIn is in each page for somebody who is signed in.
	signedIn string
}

// session is what the site knows the account by. A site with a key has an empty one.
type session struct {
	login *login
	// cookies is nil for a site with a key. pasted is how they began: with the cookie of a
	// browser, which somebody can enter in place of a name and a password, or with none.
	cookies *outbound.Cookies
	pasted  []outbound.Cookie
	// begunAgain says that the one way back to pasted is used.
	begunAgain bool
	// stays keeps the session also when the site refuses it.
	stays bool
}

func newSession(by *login, a account, clock core.Clock) session {
	if by == nil {
		return session{}
	}
	pasted := outbound.PastedCookies(definition.PlainCookie(a.values[cookieSetting]))
	return session{login: by, pasted: pasted, cookies: outbound.NewCookies(pasted, clock.Now)}
}

// SignsIn reports whether the site takes a name and a password. It does not with the cookie of
// a browser.
func (c *Client) SignsIn() bool { return c.login != nil && c.login.ask != nil && len(c.pasted) == 0 }

// KeepsSession reports whether the site knows the account by cookies, which it can change
// with each answer.
func (c *Client) KeepsSession() bool { return c.cookies != nil }

// Session returns the cookies in the form for UseSession, and whether the last calls changed
// them. It is nil while they are only what the operator entered.
func (c *Client) Session() (text []byte, changed bool, err error) {
	kept, changed := c.cookies.Kept()
	if slices.Equal(kept, c.pasted) {
		return nil, changed, nil
	}
	text, err = json.Marshal(kept)
	return text, changed, err
}

// UseSession goes on with the cookies of an earlier call, also of another process. No text
// begins with what the operator entered.
func (c *Client) UseSession(text []byte) error {
	kept := c.pasted
	if len(text) > 0 {
		kept = nil
		if err := json.Unmarshal(text, &kept); err != nil {
			return errors.New("the session is not valid JSON") // Without its text.
		}
	}
	c.guard.ReplaceCookies(kept, false)
	return nil
}

// BeginAgain goes back to the cookie that the operator entered, for the next call. It returns
// false when the site has not changed that, after the first time, and for a password.
func (c *Client) BeginAgain() bool {
	kept, _ := c.cookies.Kept()
	if c.stays || c.SignsIn() || c.begunAgain || slices.Equal(kept, c.pasted) {
		return false
	}
	c.begunAgain = true
	c.guard.ReplaceCookies(c.pasted, true)
	return true
}

// StayInSession is for a try, whose refusal does not end the session.
func (c *Client) StayInSession() { c.stays = true }

// Offers is what Bloom knows of the site, without a call.
func (c *Client) Offers() core.IndexerCapabilities { return c.account.about.Definition.Offers() }

// isSignedOut tells that a call would be for nothing, because there is no session yet.
func (c *Client) isSignedOut() bool {
	if !c.SignsIn() {
		return false
	}
	kept, _ := c.cookies.Kept()
	return len(kept) == 0
}

// ofAccount finds out whether a failure is the one of the account, which then needs another
// session or cookie.
func (c *Client) ofAccount(ctx context.Context, kind core.IndexerErrorKind, response outbound.Response) core.IndexerErrorKind {
	if c.login == nil || !c.isOfSite(response) {
		return kind
	}
	isOpen := kind == core.IndexerUnknownAnswer || kind == core.IndexerMalformed
	if kind != core.IndexerUnauthorized && (!isOpen || !c.isForStrangers(ctx, response)) {
		return kind
	}
	if c.SignsIn() {
		return core.IndexerSignedOut
	}
	return core.IndexerNeedsCookie
}

// kindOfPage: the page of another host can look like one for strangers, and says nothing about
// the account.
func (c *Client) kindOfPage(err error, response outbound.Response) core.IndexerErrorKind {
	kind := kindOfReading(err)
	if kind == core.IndexerUnauthorized && c.login != nil && !c.isOfSite(response) {
		return core.IndexerUnknownAnswer
	}
	return kind
}

// isOfSite tells that the site itself gave the answer, and not another host after a redirect.
func (c *Client) isOfSite(response outbound.Response) bool {
	from, err := url.Parse(response.Address.Reveal())
	if err != nil {
		return false
	}
	origin, err := outbound.Origin(from.Scheme + "://" + from.Host)
	own, ownErr := outbound.Origin(c.account.address)
	return err == nil && ownErr == nil && origin == own
}

var passwordField = cascadia.MustCompile(`input[type="password"]`)

// isForStrangers tells that the site has led a call to the page for the login.
func (c *Client) isForStrangers(ctx context.Context, response outbound.Response) bool {
	address, err := url.Parse(response.Address.Reveal())
	return err == nil && path.Base(address.Path) == c.login.page || c.asksForPassword(ctx, response.Body)
}

// asksForPassword reports whether a page has the form for the login and nothing of an account.
func (c *Client) asksForPassword(ctx context.Context, data []byte) bool {
	found := false
	err := c.reader.ReadPage(ctx, data, func(page *html.Node) error {
		found = passwordField.MatchFirst(page) != nil
		return nil
	})
	return err == nil && found && !bytes.Contains(data, []byte(c.login.signedIn))
}

// signInCallTime bounds each call of a sign-in, so that all of them fit into its turn.
const signInCallTime = 20 * time.Second

const loginOperation = "login"

// cookieSetting is the cookie of a browser, which stands in place of a login.
const cookieSetting = "cookie"

// SameLogin tells that these settings have the same name and password for the site. They do not
// when the cookie of a browser stood in place of them.
func (c *Client) SameLogin(values map[string]string) bool {
	other := c.account
	other.values = values
	return values[cookieSetting] == "" && bytes.Equal(c.login.ask(other).body, c.login.ask(c.account).body)
}

// SignIn sends the name and the password once, and then looks whether the site knows the
// account. sent is false when the site never got them. Only the form for the login in the
// answer counts as a refusal; the rest is IndexerLoginUnclear.
func (c *Client) SignIn(ctx context.Context) (sent bool, err error) {
	if c.account.values["username"] == "" || c.account.values["password"] == "" {
		return false, reply.Failure(loginOperation, core.IndexerMissingCredentials)
	}
	c.guard.ReplaceCookies(nil, true)
	if sent, err = c.sendPassword(ctx); err == nil {
		if err = reply.Pause(ctx, c.gap, c.admit); err == nil {
			err = c.lookAfterSignIn(ctx)
		}
	}
	if err != nil {
		c.guard.ReplaceCookies(nil, true)
	}
	return sent, err
}

func (c *Client) sendPassword(ctx context.Context) (sent bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, signInCallTime)
	defer cancel()
	one := c.login.ask(c.account)
	done := func() {}
	defer func() { done() }()
	response, err := c.guard.SignIn(ctx, outbound.Post{
		URL: one.url, Header: http.Header{}, ContentType: formType, Body: one.body, MaxBytes: maxSearchBytes,
		Receive: func(ctx context.Context, body io.Reader) (data []byte, err error) {
			data, done, err = c.reader.Receive(ctx, body)
			return data, err
		},
	})
	if refused, ok := errors.AsType[*outbound.Error](err); ok && !refused.Arrived {
		return false, reply.GuardFailure(loginOperation, err)
	}
	if err != nil {
		return true, reply.Failure(loginOperation, core.IndexerLoginUnclear)
	}
	return true, c.judgeLogin(ctx, response)
}

// judgeLogin reads the page after the password. A wait comes first, whatever else it says.
func (c *Client) judgeLogin(ctx context.Context, response outbound.Response) error {
	switch {
	case response.Status == http.StatusTooManyRequests || outbound.RetryAfter(response.Header, c.clock.Now()) > 0:
		return reply.Refused(loginOperation, core.IndexerLimited, response.Header, c.clock.Now())
	case !c.isOfSite(response):
		return reply.Failure(loginOperation, core.IndexerLoginUnclear)
	case response.Status < http.StatusInternalServerError && c.asksForPassword(ctx, response.Body):
		return reply.Failure(loginOperation, core.IndexerLoginRefused)
	case reply.StatusKind(response.Status) != "":
		return reply.Failure(loginOperation, core.IndexerLoginUnclear)
	}
	return nil
}

// lookAfterSignIn decides. Without a good answer, nobody knows what the site wants: it can be a
// second factor, or a message that a person has to read.
func (c *Client) lookAfterSignIn(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, signInCallTime)
	defer cancel()
	_, err := c.call(ctx, loginOperation, c.login.look(c.account), maxTicketBytes, func(data []byte) error {
		return c.reader.ReadJSON(ctx, data, func() error {
			if !c.login.isGood(data) {
				return errUnknownAnswer
			}
			return nil
		})
	})
	if failed, ok := errors.AsType[*core.IndexerError](err); ok && (failed.Kind == core.IndexerLimited || failed.RetryAfter > 0) {
		return &core.IndexerError{Operation: loginOperation, Kind: core.IndexerLimited, RetryAfter: failed.RetryAfter}
	}
	if err != nil {
		return reply.Failure(loginOperation, core.IndexerLoginUnclear)
	}
	return nil
}
