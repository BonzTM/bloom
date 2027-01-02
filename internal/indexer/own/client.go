package own

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/html"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/indexer/reply"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	maxResults     = 100
	maxSearchBytes = 10 << 20 // For all answers of one search together.
	maxRedirects   = 5
	jsonType       = "application/json"
	formType       = "application/x-www-form-urlencoded"
)

// speaker is how one site is asked, and how it answers.
type speaker struct {
	// search builds the requests of a search. Without a text or an ID, it asks for what is new.
	search func(a account, query core.IndexerQuery) []request
	// read finds the results in a good answer. It runs within the limits for an answer.
	read func(a account, data []byte) (listing, error)
	// readPage is there in place of read for a site that answers with a web page.
	readPage func(a account, data []byte, page *html.Node, now time.Time) (listing, error)
	// ticket is for a site that wants something more in the address of a file than the operator
	// enters. Bloom asks for it before each file, and does not keep it.
	ticket *ticket
	// file builds the request for the link of a result, and adds the login where the site wants
	// it there. A link that Bloom builds has no secret in it. One that the site names, as
	// BroadcastheNet does, can have one that Bloom does not know, so each link is a SecretText.
	file func(a account, link string) request
	// header goes along with each request.
	header func(a account) http.Header
	// trimmed are settings that go to the site without the spaces around them, which somebody
	// copies easily too.
	trimmed []string
	// secrets are other forms of the credentials, such as the one in a header.
	secrets func(a account) []string
	// login is for a site that gives a session for a name and a password.
	login *login
	// bareFiles says that the link of a file is enough, so nothing of the session goes along.
	bareFiles bool
	// nothing is the status of a narrow search that finds nothing, for a site that has one for it.
	nothing int
	// refuses has the statuses that mean something else here than elsewhere.
	refuses map[int]core.IndexerErrorKind
}

// ticket is one more credential, which the site tells an account.
type ticket struct {
	ask  func(a account) request
	read func(data []byte) (string, error)
}

// account is the site as its operator entered it.
type account struct {
	address string
	values  map[string]string
	about   definition.Site
	// ticket is there only for a file.
	ticket string
	// token is the session at a site that gives one in place of cookies.
	token string
}

// at returns an address of the site.
func (a account) at(path string, query url.Values) string {
	address := strings.TrimRight(a.address, "/") + "/" + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	return address
}

// request is a GET, or a POST when it has a body in JSON. The one of a login has a form.
type request struct {
	url  string
	body []byte
	// isNarrow says that there can be nothing to find. Without words or a category, a site
	// always has something new.
	isNarrow bool
}

func postJSON(address string, body any) request {
	data, err := json.Marshal(body)
	if err != nil {
		panic(err) // The sites build it from texts and numbers only.
	}
	return request{url: address, body: data}
}

// fullIMDb returns an ID of IMDb as most sites want it.
func fullIMDb(id string) string { return "tt" + strings.TrimPrefix(id, "tt") }

// Config is one site.
type Config struct {
	// Content is the line that the site keeps.
	Content     []byte
	Address     string
	Settings    map[string]string
	SecretNames []string
	// CallGap is the least time between the end of a call and the next one.
	CallGap time.Duration
	// Hosts are other public hosts that the operator allowed for links and redirects.
	Hosts []string
	// Admit is asked before each further call, such as a redirect.
	Admit func(ctx context.Context) error
	// Reader is the one of the process.
	Reader *definition.Reader
	Clock  core.Clock
	// Resolver and Dialer replace the network in tests.
	Resolver outbound.Resolver
	Dialer   outbound.Dialer
}

// Client makes one attempt for each call. A search can need several calls.
type Client struct {
	account account
	speaks  speaker
	admit   func(ctx context.Context) error
	reader  *definition.Reader
	clock   core.Clock
	guard   *outbound.Client
	policy  outbound.Policy
	gap     time.Duration
	session
}

var _ core.Indexer = (*Client)(nil)

// New checks the configuration. It makes no call.
func New(config Config) (*Client, error) {
	one, known := find(config.Content)
	if !known || config.Reader == nil || config.Clock == nil || config.CallGap <= 0 {
		return nil, fmt.Errorf("own site: %w", core.ErrInvalidArgument)
	}
	values := one.speaks.prepared(config.Settings)
	about := definition.Site{Definition: &one.about, Address: config.Address, Settings: values, SecretNames: config.SecretNames}
	a := account{address: config.Address, values: values, about: about}
	secrets := about.Secrets()
	if one.speaks.secrets != nil {
		for _, secret := range one.speaks.secrets(a) {
			secrets = append(secrets, core.NewSecretText(secret))
		}
	}
	policy := outbound.Policy{
		Address: config.Address, Hosts: config.Hosts, Secrets: secrets, Redirects: maxRedirects,
		Admit: config.Admit, Resolver: config.Resolver, Dialer: config.Dialer,
	}
	kept := newSession(one.speaks.login, a, config.Clock)
	policy.Cookies = kept.cookies
	guard, err := outbound.New(policy)
	if err != nil {
		return nil, fmt.Errorf("site address: %w", err)
	}
	return &Client{account: a, speaks: one.speaks, admit: config.Admit, reader: config.Reader, clock: config.Clock, guard: guard, policy: policy, gap: config.CallGap, session: kept}, nil
}

// prepared are the settings as they go to the site.
func (s speaker) prepared(settings map[string]string) map[string]string {
	values := maps.Clone(settings)
	for _, name := range s.trimmed {
		if value, entered := values[name]; entered {
			values[name] = strings.TrimSpace(value)
		}
	}
	return values
}

// HoldsSecret reports whether a text has a credential of the site in it.
func (c *Client) HoldsSecret(text string) bool { return c.guard.HoldsSecret(text) }

// Capabilities is what Bloom knows of the site. It asks for what is new, which shows whether
// the site answers and takes the key.
func (c *Client) Capabilities(ctx context.Context) (core.IndexerCapabilities, error) {
	if _, err := c.Search(ctx, core.IndexerQuery{Mode: core.IndexerSearchText}); err != nil {
		return core.IndexerCapabilities{}, err
	}
	return c.account.about.Definition.Offers(), nil
}

// Search returns at most 100 results, in the order of the requests. When one of several
// requests fails, the search fails, because nobody would know that a part is missing.
func (c *Client) Search(ctx context.Context, query core.IndexerQuery) (core.IndexerResults, error) {
	if c.isSignedOut() {
		return core.IndexerResults{}, reply.Failure(searchOperation, core.IndexerSignedOut)
	}
	results := core.IndexerResults{Protocol: core.IndexerTorznab, Skipped: map[core.IndexerSkip]int{}}
	left := int64(maxSearchBytes)
	for index, one := range c.speaks.search(c.account, query) {
		if len(results.Releases) == maxResults {
			break
		}
		if index > 0 {
			if err := reply.Pause(ctx, c.gap, c.admit); err != nil {
				return core.IndexerResults{}, err
			}
		}
		found, size, err := c.ask(ctx, one, left)
		if err != nil {
			return core.IndexerResults{}, err
		}
		left -= size
		c.collect(&results, found)
	}
	return results, nil
}

func (c *Client) ask(ctx context.Context, one request, maxBytes int64) (found listing, size int64, err error) {
	size, err = c.call(ctx, searchOperation, one, maxBytes, func(data []byte) (readErr error) {
		if c.speaks.readPage != nil {
			return c.reader.ReadPage(ctx, data, func(page *html.Node) error {
				found, readErr = c.speaks.readPage(c.account, data, page, c.clock.Now())
				return readErr
			})
		}
		return c.reader.ReadJSON(ctx, data, func() error {
			found, readErr = c.speaks.read(c.account, data)
			return readErr
		})
	})
	return found, size, err
}

// call makes one call, and lets read look at a good answer.
func (c *Client) call(ctx context.Context, operation string, one request, maxBytes int64, read func(data []byte) error) (int64, error) {
	done := func() {}
	defer func() { done() }()
	response, err := c.send(ctx, one, maxBytes, func(ctx context.Context, body io.Reader) (data []byte, err error) {
		data, done, err = c.reader.Receive(ctx, body)
		return data, err
	})
	if err != nil {
		return 0, reply.GuardFailure(operation, err)
	}
	if one.isNarrow && response.Status == c.speaks.nothing && response.IsFrom(c.account.address) {
		return 0, nil
	}
	kind := c.kindOf(response.Status, reply.StatusKind)
	if kind == "" {
		err = read(response.Body)
		if ctx.Err() != nil {
			return 0, context.Cause(ctx)
		}
		if err != nil {
			kind = c.kindOfPage(err, response)
		}
	}
	if kind != "" {
		return 0, reply.Refused(operation, c.ofAccount(ctx, kind, response), response.Header, c.clock.Now())
	}
	return int64(len(response.Body)), nil
}

func (c *Client) kindOf(status int, usual func(int) core.IndexerErrorKind) core.IndexerErrorKind {
	if kind, special := c.speaks.refuses[status]; special {
		return kind
	}
	return usual(status)
}

// kindOfReading never lets an answer pass that Bloom does not understand: an empty list would
// look as if there was nothing to find.
func kindOfReading(err error) core.IndexerErrorKind {
	if said, ok := errors.AsType[*refusal](err); ok {
		return said.kind
	}
	if errors.Is(err, definition.ErrTooSlow) {
		return core.IndexerTimeout
	}
	return core.IndexerUnknownAnswer
}

func (c *Client) send(ctx context.Context, one request, maxBytes int64, receive outbound.Receiver) (outbound.Response, error) {
	header := http.Header{}
	if c.speaks.header != nil {
		header = c.speaks.header(c.account)
	}
	header.Set("Accept", jsonType)
	if c.speaks.readPage != nil {
		header.Set("Accept", "text/html")
	}
	if one.body != nil {
		return c.pastBotCheck(c.guard.Post(ctx, outbound.Post{URL: one.url, Header: header, ContentType: jsonType, Body: one.body, MaxBytes: maxBytes, Receive: receive}))
	}
	return c.pastBotCheck(c.guard.Get(ctx, outbound.Request{URL: one.url, Header: header, MaxBytes: maxBytes, Receive: receive}))
}

// pastBotCheck is around every call of a site.
func (c *Client) pastBotCheck(response outbound.Response, err error) (outbound.Response, error) {
	return reply.PastBotCheck(response, err, c.account.address, c.clock.Now())
}

// collect leaves out a result that shows a credential.
func (c *Client) collect(results *core.IndexerResults, found listing) {
	for skip, count := range found.skipped {
		results.Skipped[skip] += count
	}
	for _, release := range found.releases {
		switch {
		case len(results.Releases) == maxResults:
			return
		case c.HoldsSecret(release.Title):
			results.Skipped[core.IndexerSkipSecret]++
		default:
			results.Releases = append(results.Releases, release)
		}
	}
}

const (
	searchOperation = "search"
	fetchOperation  = "fetch"
)

// Fetch gets the file behind the link of a release. Some sites need a call before it, in the
// same turn.
func (c *Client) Fetch(ctx context.Context, link core.SecretText) (core.IndexerFile, error) {
	if !c.speaks.bareFiles && c.isSignedOut() {
		return core.IndexerFile{}, reply.Failure(fetchOperation, core.IndexerSignedOut)
	}
	a, guard := c.account, c.guard
	if c.speaks.ticket != nil {
		var err error
		if a.ticket, guard, err = c.getTicket(ctx); err != nil {
			return core.IndexerFile{}, err
		}
		if err = reply.Pause(ctx, c.gap, c.admit); err != nil {
			return core.IndexerFile{}, err
		}
	}
	one := request{url: link.Reveal()}
	if c.speaks.file != nil {
		one = c.speaks.file(a, link.Reveal())
	}
	header := http.Header{}
	if c.speaks.header != nil && !c.speaks.bareFiles {
		header = c.speaks.header(a)
	}
	response, err := c.pastBotCheck(guard.Get(ctx, outbound.Request{
		URL: one.url, Header: header, MaxBytes: outbound.MaxFileBytes, Receive: outbound.ReceiveFile, Uncompressed: true,
	}))
	if err != nil {
		return core.IndexerFile{}, reply.GuardFailure(fetchOperation, err)
	}
	if kind := c.kindOf(response.Status, reply.FileKind); kind != "" {
		return core.IndexerFile{}, reply.Refused(fetchOperation, c.ofFile(ctx, kind, response), response.Header, c.clock.Now())
	}
	file, err := reply.File(fetchOperation, core.IndexerTorznab, response)
	if err != nil {
		if kind := c.ofFile(ctx, core.IndexerMalformed, response); kind != core.IndexerMalformed {
			err = reply.Refused(fetchOperation, kind, response.Header, c.clock.Now())
		}
	}
	return file, err
}

// maxTicketBytes limits the answer with a ticket.
const maxTicketBytes = 1 << 20

// getTicket also returns a guard that keeps the ticket from every other host.
func (c *Client) getTicket(ctx context.Context) (string, *outbound.Client, error) {
	var value string
	_, err := c.call(ctx, fetchOperation, c.speaks.ticket.ask(c.account), maxTicketBytes, func(data []byte) error {
		return c.reader.ReadJSON(ctx, data, func() (readErr error) {
			value, readErr = c.speaks.ticket.read(data)
			return readErr
		})
	})
	if err != nil {
		return "", nil, err
	}
	policy := c.policy
	policy.Secrets = append(slices.Clone(policy.Secrets), core.NewSecretText(value))
	guard, err := outbound.New(policy)
	return value, guard, err
}
