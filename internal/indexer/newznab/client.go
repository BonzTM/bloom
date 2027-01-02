// Package newznab calls sites that speak Newznab or Torznab. Both protocols have
// the same calls, and differ in what a release links to.
package newznab

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/reply"
	"github.com/BonzTM/bloom/internal/outbound"
)

const fetchOperation = "fetch"

const (
	maxResults     = 100
	maxAnswerBytes = 10 << 20
	maxItemBytes   = 256 << 10
	maxErrorBytes  = 64 << 10
	maxRedirects   = 5
)

// Config is one site.
type Config struct {
	Protocol core.IndexerProtocol
	// Address is the site, with or without the final /api.
	Address string
	APIKey  core.SecretText
	// Hosts are other public hosts that the operator allowed for links and redirects.
	Hosts []string
	// Admit is asked before each redirect.
	Admit func(ctx context.Context) error
	// Resolver and Dialer replace the network in tests.
	Resolver outbound.Resolver
	Dialer   outbound.Dialer
}

// Client makes one attempt for each call. The limits of a site count every call,
// so the caller decides when to try again.
type Client struct {
	protocol core.IndexerProtocol
	endpoint string
	apiKey   core.SecretText
	guard    *outbound.Client
}

var _ core.Indexer = (*Client)(nil)

// New checks the configuration. It makes no call.
func New(config Config) (*Client, error) {
	if !config.Protocol.Valid() {
		return nil, fmt.Errorf("indexer protocol: %w", core.ErrInvalidArgument)
	}
	guard, err := outbound.New(outbound.Policy{
		Address: config.Address, Hosts: config.Hosts, Secrets: []core.SecretText{config.APIKey},
		Redirects: maxRedirects, Magnet: config.Protocol == core.IndexerTorznab, Admit: config.Admit,
		Resolver: config.Resolver, Dialer: config.Dialer,
	})
	if err != nil {
		return nil, fmt.Errorf("indexer address: %w", err)
	}
	endpoint := strings.TrimRight(config.Address, "/")
	if !strings.HasSuffix(endpoint, "/api") {
		endpoint += "/api"
	}
	return &Client{protocol: config.Protocol, endpoint: endpoint, apiKey: config.APIKey, guard: guard}, nil
}

// HoldsSecret reports whether a text has the key of the site in it.
func (c *Client) HoldsSecret(text string) bool { return c.guard.HoldsSecret(text) }

// Capabilities asks what the site offers.
func (c *Client) Capabilities(ctx context.Context) (core.IndexerCapabilities, error) {
	const operation = "capabilities"
	document, err := c.call(ctx, operation, url.Values{"t": {"caps"}})
	if err != nil {
		return core.IndexerCapabilities{}, err
	}
	capabilities, err := parseCapabilities(document, c.guard.HoldsSecret)
	if err != nil {
		return core.IndexerCapabilities{}, reply.Failure(operation, core.IndexerMalformed)
	}
	return capabilities, nil
}

// Search returns at most the first 100 results of the site.
func (c *Client) Search(ctx context.Context, query core.IndexerQuery) (core.IndexerResults, error) {
	const operation = "search"
	parameters, err := searchParameters(query)
	if err != nil {
		return core.IndexerResults{}, err
	}
	document, err := c.call(ctx, operation, parameters)
	if err != nil {
		return core.IndexerResults{}, err
	}
	results := parseFeed(document, c.protocol, c.guard.HoldsSecret)
	results.Protocol = spokenProtocol(document)
	if rootOf(document) != "rss" || len(results.Releases) == 0 && results.Skipped[core.IndexerSkipCutOff] > 0 {
		return core.IndexerResults{}, reply.Failure(operation, core.IndexerMalformed)
	}
	return results, nil
}

// Fetch gets the file behind the link of a release.
func (c *Client) Fetch(ctx context.Context, link core.SecretText) (core.IndexerFile, error) {
	const operation = fetchOperation
	if c.protocol == core.IndexerTorznab && outbound.IsMagnet(link.Reveal()) {
		return reply.Magnet(operation, link)
	}
	response, err := c.get(ctx, operation, outbound.Request{URL: link.Reveal(), MaxBytes: outbound.MaxFileBytes, Receive: outbound.ReceiveFile, Uncompressed: true})
	if err != nil {
		return core.IndexerFile{}, err
	}
	return reply.File(operation, c.protocol, response)
}

func searchParameters(query core.IndexerQuery) (url.Values, error) {
	functions := map[core.IndexerSearchMode]string{
		core.IndexerSearchText: "search", core.IndexerSearchSeries: "tvsearch", core.IndexerSearchMovie: "movie",
	}
	function, ok := functions[query.Mode]
	if !ok {
		return nil, fmt.Errorf("indexer search mode: %w", core.ErrInvalidArgument)
	}
	parameters := url.Values{"t": {function}, "limit": {strconv.Itoa(maxResults)}, "extended": {"1"}}
	categories := make([]string, 0, len(query.Categories))
	for _, category := range query.Categories {
		categories = append(categories, strconv.Itoa(category))
	}
	season := ""
	if query.Season != nil {
		season = strconv.Itoa(*query.Season)
	}
	for name, value := range map[string]string{
		"q": query.Text, "imdbid": strings.TrimPrefix(query.IMDbID, "tt"), "tmdbid": query.TMDBID,
		"tvdbid": query.TVDBID, "season": season, "ep": query.Episode, "cat": strings.Join(categories, ","),
	} {
		if value != "" {
			parameters.Set(name, value)
		}
	}
	return parameters, nil
}

// call asks the API and returns its answer in UTF-8.
func (c *Client) call(ctx context.Context, operation string, parameters url.Values) ([]byte, error) {
	if c.apiKey != (core.SecretText{}) {
		parameters.Set("apikey", c.apiKey.Reveal())
	}
	response, err := c.get(ctx, operation, outbound.Request{URL: c.endpoint + "?" + parameters.Encode(), MaxBytes: maxAnswerBytes})
	if err != nil {
		return nil, err
	}
	document, err := toUTF8(response.Body)
	if err != nil {
		return nil, reply.Failure(operation, core.IndexerMalformed)
	}
	return document, nil
}

func (c *Client) get(ctx context.Context, operation string, request outbound.Request) (outbound.Response, error) {
	response, err := c.guard.Get(ctx, request)
	if err != nil {
		return outbound.Response{}, reply.GuardFailure(operation, err)
	}
	if response.Magnet != (core.SecretText{}) {
		return response, nil // It has no body, so a search reports it as malformed.
	}
	kind := errorKind(response.Status, response.Body)
	if operation == fetchOperation && isGone(response.Status, response.Body) {
		kind = core.IndexerGone
	}
	if kind == "" {
		return response, nil
	}
	failed := reply.Failure(operation, kind)
	failed.RetryAfter = outbound.RetryAfter(response.Header, time.Now())
	return outbound.Response{}, failed
}

// errorKind reads the error document first, because sites send it with any status.
// It returns "" for a good answer.
func errorKind(status int, body []byte) core.IndexerErrorKind {
	if code, ok := errorCode(body); ok {
		switch {
		case code >= 100 && code <= 199:
			return core.IndexerUnauthorized
		case code == 429 || code == 500 || code == 501: // too many calls or downloads
			return core.IndexerLimited
		case code >= 900:
			return core.IndexerUnavailable
		default:
			return core.IndexerRejected
		}
	}
	return reply.StatusKind(status)
}

// isGone reads the code of the protocol too. The same answer to a search means a wrong
// address.
func isGone(status int, body []byte) bool {
	if code, ok := errorCode(body); ok {
		return code == 300 // no such item
	}
	return reply.FileKind(status) == core.IndexerGone
}
