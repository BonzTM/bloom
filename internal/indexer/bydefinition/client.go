// Package bydefinition calls sites without an API of their own kind, as their definition
// describes it (spec 0007).
package bydefinition

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/indexer/reply"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	maxResults     = 100
	maxSearchBytes = 10 << 20 // For all answers of one search together.
	maxRedirects   = 5
	formType       = "application/x-www-form-urlencoded"
)

// ErrNotSupported reports a definition that needs something that Bloom cannot do yet.
var ErrNotSupported = errors.New("the site is not supported yet")

// Config is one site.
type Config struct {
	Site definition.Site
	// CallGap is the least time between the end of a call and the next one.
	CallGap time.Duration
	// Hosts are other public hosts that the operator allowed for links and redirects.
	Hosts []string
	// Admit is asked before each further call, such as a redirect.
	Admit func(ctx context.Context) error
	// Passes is nil for a site without the helper for bot checks.
	Passes Passes
	// Reader is the one of the process.
	Reader *definition.Reader
	Clock  core.Clock
	// Resolver and Dialer replace the network in tests.
	Resolver outbound.Resolver
	Dialer   outbound.Dialer
}

// Client makes one attempt for each call. A search can need several calls.
type Client struct {
	site   definition.Site
	admit  func(ctx context.Context) error
	reader *definition.Reader
	clock  core.Clock
	guard  *outbound.Client
	gap    time.Duration
	// cookies is nil for a site that does not need any. pasted is how they began.
	cookies *outbound.Cookies
	pasted  []outbound.Cookie
	// begunAgain says that the one way back to pasted is used.
	begunAgain bool
	// stays keeps the session also when the site refuses it.
	stays bool
	// answeredBefore is the result for which the site has answered the call before a download.
	answeredBefore string
	// showsPicture says that a person waits for the picture of a login, and answered is their
	// answer to one. Each is for the next sign-in only.
	showsPicture bool
	answered     *answeredPicture
	passes       Passes
	// checkedPage is for CheckedPage.
	checkedPage string
	// query is the one of the last search.
	query core.IndexerQuery
}

var _ core.Indexer = (*Client)(nil)

// New checks the configuration. It makes no call.
func New(config Config) (*Client, error) {
	if config.Site.Definition == nil || config.Reader == nil || config.Clock == nil || config.CallGap <= 0 {
		return nil, fmt.Errorf("site with a definition: %w", core.ErrInvalidArgument)
	}
	if missing := config.Site.Definition.Missing(); missing != "" {
		return nil, fmt.Errorf("%w: %s", ErrNotSupported, missing)
	}
	pasted, err := config.Site.PastedCookies(context.Background(), config.Clock.Now())
	if err != nil {
		return nil, err
	}
	var cookies *outbound.Cookies
	if config.Site.ByCookie() || config.Site.SignsIn() {
		cookies = outbound.NewCookies(pasted, config.Clock.Now)
	}
	guard, err := outbound.New(outbound.Policy{
		Cookies: cookies,
		Address: config.Site.Address, Hosts: config.Hosts, Secrets: config.Site.Secrets(), Redirects: maxRedirects, Magnet: true,
		Admit: config.Admit, Resolver: config.Resolver, Dialer: config.Dialer,
	})
	if err != nil {
		return nil, fmt.Errorf("site address: %w", err)
	}
	return &Client{site: config.Site, admit: config.Admit, reader: config.Reader, clock: config.Clock, guard: guard, gap: config.CallGap, pasted: pasted, cookies: cookies, passes: config.Passes}, nil
}

// HoldsSecret reports whether a text has a credential of the site in it.
func (c *Client) HoldsSecret(text string) bool { return c.guard.HoldsSecret(text) }

// Capabilities is what the definition says. It makes the lightest call that shows whether
// the site answers and takes the key: the one of the definition for that, or else a search
// for what is new.
func (c *Client) Capabilities(ctx context.Context) (core.IndexerCapabilities, error) {
	offered := c.Offers()
	if c.isSignedOut() {
		return core.IndexerCapabilities{}, reply.Failure("login", core.IndexerSignedOut)
	}
	request, run, ok, err := c.site.LoginRequest(ctx, c.clock.Now())
	if err != nil {
		return core.IndexerCapabilities{}, fmt.Errorf("build the login: %w", err)
	}
	if ok {
		_, err = c.look(ctx, request, run)
	} else {
		_, err = c.Search(ctx, core.IndexerQuery{Mode: core.IndexerSearchText})
	}
	if err != nil {
		return core.IndexerCapabilities{}, err
	}
	return offered, nil
}

// LooksAtLogin reports whether a page of the site shows if it still knows the account. A
// search does not show that when the site knows it by the cookie of a browser: with an old
// one, it can look like an empty list.
func (c *Client) LooksAtLogin() bool {
	return (c.site.ByCookie() || c.site.SignsIn()) && c.site.Definition.Login.Test != nil
}

// LookAtLogin makes one call to that page, and a second one when the site only takes what the
// operator entered and not what it has changed since. begun says that this was so.
func (c *Client) LookAtLogin(ctx context.Context) (begun bool, err error) {
	if c.isSignedOut() {
		return false, reply.Failure("login", core.IndexerSignedOut)
	}
	request, run, _, err := c.site.LoginRequest(ctx, c.clock.Now())
	if err != nil {
		return false, fmt.Errorf("build the look at the login: %w", err)
	}
	return c.look(ctx, request, run)
}

// look has one way back from a changed session to the one of the operator, whatever the site
// sets meanwhile: many sites give each guest a cookie. A session that the site refuses is none.
func (c *Client) look(ctx context.Context, request definition.Request, run definition.Run) (begun bool, err error) {
	changed := c.hasChangedSession()
	err = c.login(ctx, request, run)
	if !c.needsCookie(err) {
		return false, err
	}
	if c.stays || c.site.ByCookie() && waits(err) {
		return false, err
	}
	canBeginAgain := changed && !c.begunAgain && !c.site.SignsIn()
	c.guard.ReplaceCookies(c.pasted, changed)
	if !canBeginAgain {
		return false, err
	}
	c.begunAgain = true
	if err = c.pause(ctx); err != nil {
		return false, err
	}
	if err = c.login(ctx, request, run); c.needsCookie(err) {
		c.guard.ReplaceCookies(c.pasted, true)
	}
	return err == nil, err
}

// waits tells that the site wants no call for now.
func waits(err error) bool {
	failed, ok := errors.AsType[*core.IndexerError](err)
	return ok && failed.RetryAfter > 0
}

func (c *Client) needsCookie(err error) bool {
	failed, ok := errors.AsType[*core.IndexerError](err)
	return ok && (failed.Kind == core.IndexerNeedsCookie || failed.Kind == core.IndexerSignedOut) && c.cookies != nil
}

// login looks only for a refusal. What else the answer has does not matter.
func (c *Client) login(ctx context.Context, request definition.Request, run definition.Run) error {
	const operation = "login"
	response, done, err := c.receive(ctx, request, maxSearchBytes)
	defer done()
	if err != nil {
		return reply.GuardFailure(operation, err)
	}
	kind := reply.StatusKind(response.Status)
	if c.site.ByCookie() || c.site.SignsIn() {
		if kind == "" {
			kind = c.kindOfLook(ctx, run, response.Body)
		}
		if kind == "" {
			return nil
		}
		return c.failure(operation, kind, response)
	}
	refused, err := c.reader.RefusesLogin(ctx, c.site.Definition, run, response.Body)
	switch {
	case err == nil && refused:
		kind = core.IndexerUnauthorized
	case kind == "" && errors.Is(err, definition.ErrTooSlow):
		kind = core.IndexerTimeout
	case kind == "" && err != nil:
		return fmt.Errorf("look for a refused login: %w", err)
	case kind == "":
		return nil
	}
	return c.failure(operation, kind, response)
}

// kindOfLook judges a good answer to a look at the login. Only a page that Bloom has read
// whole can show that the site does not know the account.
func (c *Client) kindOfLook(ctx context.Context, run definition.Run, page []byte) core.IndexerErrorKind {
	known, err := c.reader.KnowsLogin(ctx, c.site.Definition, run, page)
	switch {
	case err != nil:
		return kindOfReading(err)
	case !known:
		return core.IndexerUnauthorized
	}
	return ""
}

// failure is the error of an answer. A refused cookie or session has its own kind, because
// something else has to be done than for a key.
func (c *Client) failure(operation string, kind core.IndexerErrorKind, response outbound.Response) *core.IndexerError {
	if kind == core.IndexerUnauthorized && c.site.ByCookie() {
		kind = core.IndexerNeedsCookie
	}
	if kind == core.IndexerUnauthorized && c.site.SignsIn() {
		kind = core.IndexerSignedOut
	}
	failed := reply.Failure(operation, kind)
	failed.RetryAfter = outbound.RetryAfter(response.Header, c.clock.Now())
	return failed
}

// Search returns at most 100 results, in the order of the requests, and asks no further when
// it has them. When one of several requests fails, the search fails, because nobody would
// know that a part is missing.
func (c *Client) Search(ctx context.Context, query core.IndexerQuery) (core.IndexerResults, error) {
	if c.isSignedOut() {
		return core.IndexerResults{}, reply.Failure("search", core.IndexerSignedOut)
	}
	c.query = query
	requests, run, err := c.site.Requests(ctx, query, c.clock.Now())
	if err != nil {
		return core.IndexerResults{}, fmt.Errorf("build the search: %w", err)
	}
	results := core.IndexerResults{Protocol: core.IndexerTorznab, Skipped: map[core.IndexerSkip]int{}}
	left := int64(maxSearchBytes)
	for index, request := range requests {
		if len(results.Releases) == maxResults {
			break
		}
		if index > 0 {
			if err := c.pause(ctx); err != nil {
				return core.IndexerResults{}, err
			}
		}
		answer, err := c.ask(ctx, request, run, left)
		if err != nil {
			return core.IndexerResults{}, err
		}
		left -= answer.size
		c.collect(&results, c.linkBase(answer.address), answer.Answer)
	}
	return results, nil
}

// pause keeps the gap between two calls, which a site can want to be longer, and asks
// whether there may be another one.
func (c *Client) pause(ctx context.Context) error {
	select {
	case <-time.After(c.gap):
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	if c.admit != nil {
		return c.admit(ctx)
	}
	return nil
}

// asked is the answer to one request of a search, with its size and where it came from.
type asked struct {
	definition.Answer

	size    int64
	address string
}

// ask makes one request of a search. Its answer has at most maxBytes.
func (c *Client) ask(ctx context.Context, request definition.Request, run definition.Run, maxBytes int64) (asked, error) {
	const operation = "search"
	response, done, err := c.receive(ctx, request, maxBytes)
	defer done()
	if err != nil {
		return asked{}, reply.GuardFailure(operation, err)
	}
	kind := reply.StatusKind(response.Status)
	answer := asked{size: int64(len(response.Body)), address: response.Address.Reveal()}
	if kind == "" {
		answer.Answer, err = c.reader.ReadAnswer(ctx, c.site.Definition, request.Path, run, response.Body)
		if ctx.Err() != nil || err == nil && len(answer.Results) > 0 {
			return answer, err
		}
		if err != nil {
			kind = kindOfReading(err)
		}
	}
	// Some sites send their login page, or a message beside an empty list, with a good status.
	refused, err := c.reader.RefusesLogin(ctx, c.site.Definition, run, response.Body)
	if err == nil && !refused && kind == "" && c.site.SignsIn() && !c.LooksAtLogin() {
		refused, err = c.reader.ShowsLoginForm(ctx, c.site.Definition, run, response.Body)
	}
	switch {
	case err == nil && refused && response.IsFrom(c.site.Address):
		kind = core.IndexerUnauthorized
	case err == nil && refused: // The login of another host is no list.
		kind = cmp.Or(kind, core.IndexerMalformed)
	case kind == "" && errors.Is(err, definition.ErrTooSlow):
		kind = core.IndexerTimeout
	case kind == "" && err != nil:
		return asked{}, fmt.Errorf("look for a refused login: %w", err)
	case kind == "":
		return answer, nil
	}
	return asked{}, c.failure(operation, c.judged(kind, response), response)
}

// kindOfReading says why there are no results in an answer that arrived. Only an answer of
// another shape points to a wrong address.
func kindOfReading(err error) core.IndexerErrorKind {
	switch {
	case errors.Is(err, definition.ErrTooSlow):
		return core.IndexerTimeout
	case errors.Is(err, definition.ErrSiteFailed):
		return core.IndexerUnavailable
	case errors.Is(err, definition.ErrTooMuchOutput):
		return core.IndexerTooLarge
	default:
		return core.IndexerMalformed
	}
}

// receive gets an answer. It keeps its room in memory until the caller is done with it.
func (c *Client) receive(ctx context.Context, request definition.Request, maxBytes int64) (outbound.Response, func(), error) {
	done := func() {}
	response, err := c.send(ctx, request, maxBytes, func(ctx context.Context, body io.Reader) (data []byte, err error) {
		data, done, err = c.reader.Receive(ctx, body)
		return data, err
	})
	return response, done, err
}

func (c *Client) send(ctx context.Context, request definition.Request, maxBytes int64, receive outbound.Receiver) (outbound.Response, error) {
	if request.Method == http.MethodPost {
		return c.post(ctx, outbound.Post{
			URL: request.URL, Header: request.Header, ContentType: formType, Body: request.Form, MaxBytes: maxBytes, Receive: receive,
		})
	}
	return c.get(ctx, outbound.Request{URL: request.URL, Header: request.Header, MaxBytes: maxBytes, Receive: receive})
}

// collect adds the results with whole links. One that shows a credential on a page is left
// out. Its links may hold one.
func (c *Client) collect(results *core.IndexerResults, base string, answer definition.Answer) {
	for skip, count := range answer.Skipped {
		results.Skipped[skip] += count
	}
	for _, found := range answer.Results {
		if len(results.Releases) == maxResults {
			return
		}
		link := c.link(base, found)
		switch {
		case link == "":
			results.Skipped[core.IndexerSkipLink]++
		case c.HoldsSecret(found.Title):
			results.Skipped[core.IndexerSkipSecret]++
		default:
			id := whole(base, found.Details)
			if id == "" {
				id = link
			}
			results.Releases = append(results.Releases, core.IndexerRelease{
				Title: found.Title, ID: core.NewSecretText(id), Link: core.NewSecretText(link), Size: found.Size,
				PublishedAt: found.PublishedAt, Categories: found.Categories, Seeders: found.Seeders, Peers: found.Peers, Seeding: found.Seeding,
			})
		}
	}
}

// link prefers the file. A private site wants only its own tracker in a torrent, so a hash
// alone is no way to its file.
func (c *Client) link(base string, found definition.Result) string {
	for _, candidate := range []string{found.Download, found.Magnet} {
		if outbound.IsMagnet(candidate) {
			if reply.IsMagnet(candidate) {
				return candidate
			}
			continue
		}
		if address := whole(base, candidate); address != "" {
			return address
		}
	}
	if c.site.Definition.Type == "private" {
		return ""
	}
	return reply.MagnetFor(found.InfoHash, found.Title)
}

// linkBase is where a relative link of an answer starts: in a web page at the page that came,
// as in a browser, and otherwise at the site.
func (c *Client) linkBase(page string) string {
	if c.site.Definition.Search.Answer == definition.AnswerHTML {
		return page
	}
	return strings.TrimRight(c.site.Address, "/") + "/"
}

// whole returns a link with its host. It is empty for no link.
func whole(start, link string) string {
	if link == "" {
		return ""
	}
	base, err := url.Parse(start)
	if err != nil {
		return ""
	}
	reference, err := url.Parse(link)
	if err != nil {
		return ""
	}
	return base.ResolveReference(reference).String()
}

// refuses reports whether an answer that is no file is what the site shows for a wrong key.
// When it cannot be read, the call keeps the reason that it has.
func (c *Client) refuses(ctx context.Context, run definition.Run, response outbound.Response) bool {
	if !response.IsFrom(c.site.Address) {
		return false
	}
	refused, err := c.reader.RefusesLogin(ctx, c.site.Definition, run, response.Body)
	return err == nil && refused
}

// judged is the kind of an answer of any host. Another one, such as a store of files, never gets
// the login, so what it refuses is this call and not the account.
func (c *Client) judged(kind core.IndexerErrorKind, response outbound.Response) core.IndexerErrorKind {
	if kind == core.IndexerUnauthorized && !response.IsFrom(c.site.Address) {
		return core.IndexerRejected
	}
	return kind
}
