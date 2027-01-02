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

// login is how a site knows the account by a session: by its cookies, or by a token.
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
	// token reads the one that the site gives for the login. Such a site has no cookies, and
	// needs no look after it. refused are the statuses for a login that it does not take.
	token   func(data []byte) string
	refused []int
}

// session is what the site knows the account by. A site with a key has an empty one. The token
// is in the account.
type session struct {
	login *login
	// hasNewToken says that the last calls changed it.
	hasNewToken bool
	// cookies is nil for a site with a key or a token. pasted is how they began: with the cookie of a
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
	if by.token != nil {
		return session{login: by}
	}
	pasted := outbound.PastedCookies(definition.PlainCookie(a.values[cookieSetting]))
	return session{login: by, pasted: pasted, cookies: outbound.NewCookies(pasted, clock.Now)}
}

// SignsIn reports whether the site takes a name and a password. It does not with the cookie of
// a browser.
func (c *Client) SignsIn() bool { return c.login != nil && c.login.ask != nil && len(c.pasted) == 0 }

// KeepsSession reports whether the site knows the account by something else than what the
// operator entered.
func (c *Client) KeepsSession() bool { return c.login != nil }

// Session returns it in the form for UseSession, and whether the last calls changed it. It is
// nil while it is only what the operator entered.
func (c *Client) Session() (text []byte, changed bool, err error) {
	if c.cookies == nil {
		if c.account.token == "" {
			return nil, c.hasNewToken, nil
		}
		return []byte(c.account.token), c.hasNewToken, nil
	}
	kept, changed := c.cookies.Kept()
	if slices.Equal(kept, c.pasted) {
		return nil, changed, nil
	}
	text, err = json.Marshal(kept)
	return text, changed, err
}

// UseSession goes on with the session of an earlier call, also of another process. No text
// begins with what the operator entered.
func (c *Client) UseSession(text []byte) error {
	if c.cookies == nil {
		c.useToken(string(text), false)
		return nil
	}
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

func (c *Client) useToken(token string, isNew bool) {
	c.account.token, c.hasNewToken = token, isNew
	if token != "" {
		c.guard.AddSecret(core.NewSecretText(token))
	}
}

// endSession is for a login that did not work.
func (c *Client) endSession() {
	if c.cookies == nil {
		c.useToken("", true)
		return
	}
	c.guard.ReplaceCookies(nil, true)
}

// BeginAgain goes back to the cookie that the operator entered, for the next call. It returns
// false when the site has not changed that, after the first time, and for a password.
func (c *Client) BeginAgain() bool {
	if c.stays || c.SignsIn() || c.begunAgain {
		return false
	}
	if kept, _ := c.cookies.Kept(); slices.Equal(kept, c.pasted) {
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
	if c.cookies == nil {
		return c.account.token == ""
	}
	kept, _ := c.cookies.Kept()
	return len(kept) == 0
}

// ofAccount finds out whether a failure is the one of the account, which then needs another
// session or cookie.
func (c *Client) ofAccount(ctx context.Context, kind core.IndexerErrorKind, response outbound.Response) core.IndexerErrorKind {
	switch {
	case !response.IsFrom(c.account.address) && kind == core.IndexerUnauthorized:
		return core.IndexerRejected // Another host never gets the login, so it refuses this call only.
	case c.login == nil || !response.IsFrom(c.account.address):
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
	if kind == core.IndexerUnauthorized && c.login != nil && !response.IsFrom(c.account.address) {
		return core.IndexerUnknownAnswer
	}
	return kind
}

// ofFile is ofAccount for a file. A link that is enough says nothing about the session.
func (c *Client) ofFile(ctx context.Context, kind core.IndexerErrorKind, response outbound.Response) core.IndexerErrorKind {
	if c.speaks.bareFiles && response.IsFrom(c.account.address) {
		return kind
	}
	return c.ofAccount(ctx, kind, response)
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
	other.values = c.speaks.prepared(values)
	return values[cookieSetting] == "" && bytes.Equal(c.login.ask(other).body, c.login.ask(c.account).body)
}

// SignIn sends the name and the password once, and then looks whether the site knows the
// account. sent is false when the site never got them. Only what Bloom knows as a refusal counts
// as one; the rest is IndexerLoginUnclear.
func (c *Client) SignIn(ctx context.Context) (sent bool, err error) {
	for _, setting := range c.account.about.Definition.Settings {
		if setting.Name != cookieSetting && c.account.values[setting.Name] == "" {
			return false, reply.Failure(loginOperation, core.IndexerMissingCredentials)
		}
	}
	c.endSession()
	sent, page, err := c.sendPassword(ctx)
	switch {
	case err != nil:
	case c.login.token != nil:
		err = c.takeToken(ctx, page)
	default:
		if err = reply.Pause(ctx, c.gap, c.admit); err == nil {
			err = c.lookAfterSignIn(ctx)
		}
	}
	if err != nil {
		c.endSession()
	}
	return sent, err
}

// sendPassword returns the answer when it is no refusal.
func (c *Client) sendPassword(ctx context.Context) (sent bool, page []byte, err error) {
	ctx, cancel := context.WithTimeout(ctx, signInCallTime)
	defer cancel()
	one := c.login.ask(c.account)
	done := func() {}
	defer func() { done() }()
	response, err := c.pastBotCheck(c.guard.SignIn(ctx, outbound.Post{
		URL: one.url, Header: http.Header{}, ContentType: formType, Body: one.body, MaxBytes: maxTicketBytes,
		Receive: func(ctx context.Context, body io.Reader) (data []byte, err error) {
			data, done, err = c.reader.Receive(ctx, body)
			return data, err
		},
	}))
	if refused, ok := errors.AsType[*outbound.Error](err); ok && !refused.Arrived {
		return false, nil, reply.GuardFailure(loginOperation, err)
	}
	if _, isChecked := errors.AsType[*core.IndexerError](err); isChecked && response.Redirects == 0 {
		return false, nil, reply.GuardFailure(loginOperation, err) // The check stood before the site, which never read them.
	}
	if err != nil {
		return true, nil, reply.Failure(loginOperation, core.IndexerLoginUnclear)
	}
	return true, bytes.Clone(response.Body), c.judgeLogin(ctx, response)
}

// judgeLogin reads the answer to the password. A wait comes first, whatever else it says.
func (c *Client) judgeLogin(ctx context.Context, response outbound.Response) error {
	switch {
	case response.Status == http.StatusTooManyRequests || outbound.RetryAfter(response.Header, c.clock.Now()) > 0:
		return reply.Refused(loginOperation, core.IndexerLimited, response.Header, c.clock.Now())
	case !response.IsFrom(c.account.address):
		return reply.Failure(loginOperation, core.IndexerLoginUnclear)
	case slices.Contains(c.login.refused, response.Status), response.Status < http.StatusInternalServerError && c.asksForPassword(ctx, response.Body):
		return reply.Failure(loginOperation, core.IndexerLoginRefused)
	case reply.StatusKind(response.Status) != "":
		return reply.Failure(loginOperation, core.IndexerLoginUnclear)
	}
	return nil
}

// takeToken keeps the one in a good answer.
func (c *Client) takeToken(ctx context.Context, data []byte) error {
	token := ""
	err := c.reader.ReadJSON(ctx, data, func() error {
		token = c.login.token(data)
		return nil
	})
	if err != nil || token == "" {
		return reply.Failure(loginOperation, core.IndexerLoginUnclear)
	}
	c.useToken(token, true)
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
