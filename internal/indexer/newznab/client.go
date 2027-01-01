// Package newznab calls sites that speak Newznab or Torznab. Both protocols have
// the same calls, and differ in what a release links to.
package newznab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	maxResults     = 100
	maxAnswerBytes = 10 << 20
	maxFileBytes   = 100 << 20
	maxItemBytes   = 256 << 10
	maxErrorBytes  = 64 << 10
	maxRedirects   = 5
	maxRetryAfter  = 24 * time.Hour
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
		return core.IndexerCapabilities{}, failure(operation, core.IndexerMalformed)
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
		return core.IndexerResults{}, failure(operation, core.IndexerMalformed)
	}
	return results, nil
}

// Fetch gets the file behind the link of a release. An answer that is not a whole
// file of the protocol is an error with the reason, such as web_page.
func (c *Client) Fetch(ctx context.Context, link core.SecretText) (core.IndexerFile, error) {
	const operation = "fetch"
	if c.protocol == core.IndexerTorznab && outbound.IsMagnet(link.Reveal()) {
		return magnetFile(operation, link)
	}
	response, err := c.get(ctx, operation, link.Reveal(), maxFileBytes)
	if err != nil {
		return core.IndexerFile{}, err
	}
	if response.Magnet != (core.SecretText{}) {
		return magnetFile(operation, response.Magnet)
	}
	if reason := notAFile(c.protocol, response.Body); reason != "" {
		failed := failure(operation, core.IndexerMalformed)
		failed.Reason = reason
		return core.IndexerFile{}, failed
	}
	return core.IndexerFile{Data: response.Body}, nil
}

func magnetFile(operation string, link core.SecretText) (core.IndexerFile, error) {
	if !isMagnet(link.Reveal()) {
		failed := failure(operation, core.IndexerMalformed)
		failed.Reason = "not_a_magnet_link"
		return core.IndexerFile{}, failed
	}
	return core.IndexerFile{Magnet: link}, nil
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
	response, err := c.get(ctx, operation, c.endpoint+"?"+parameters.Encode(), maxAnswerBytes)
	if err != nil {
		return nil, err
	}
	document, err := toUTF8(response.Body)
	if err != nil {
		return nil, failure(operation, core.IndexerMalformed)
	}
	return document, nil
}

func (c *Client) get(ctx context.Context, operation, address string, maxBytes int64) (outbound.Response, error) {
	response, err := c.guard.Get(ctx, outbound.Request{URL: address, MaxBytes: maxBytes})
	if err != nil {
		return outbound.Response{}, guardFailure(operation, err)
	}
	if response.Magnet != (core.SecretText{}) {
		return response, nil // It has no body, so a search reports it as malformed.
	}
	kind := errorKind(response.Status, response.Body)
	if kind == "" {
		return response, nil
	}
	failed := failure(operation, kind)
	failed.RetryAfter = retryAfter(response.Header.Get("Retry-After"), time.Now())
	return outbound.Response{}, failed
}

func failure(operation string, kind core.IndexerErrorKind) *core.IndexerError {
	return &core.IndexerError{Operation: operation, Kind: kind}
}

func guardFailure(operation string, err error) error {
	refused, ok := errors.AsType[*outbound.Error](err)
	if !ok {
		return failure(operation, core.IndexerUnavailable)
	}
	kind := core.IndexerBlocked
	switch refused.Reason {
	case outbound.FailedTimeout:
		kind = core.IndexerTimeout
	case outbound.FailedTooLarge:
		kind = core.IndexerTooLarge
	case outbound.FailedCanceled, outbound.FailedCertificate, outbound.FailedUnreachable:
		kind = core.IndexerUnavailable
	default: // Every other reason is a refused address.
	}
	return &core.IndexerError{
		Operation: operation, Kind: kind, Reason: string(refused.Reason), Host: refused.Host, Err: refused,
	}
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
	switch {
	case status >= 200 && status <= 299:
		return ""
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return core.IndexerUnauthorized
	case status == http.StatusTooManyRequests:
		return core.IndexerLimited
	case status >= http.StatusInternalServerError || status == http.StatusRequestTimeout:
		return core.IndexerUnavailable
	default:
		return core.IndexerMalformed
	}
}

// retryAfter reads seconds or a date. It returns 0 without a valid value.
func retryAfter(header string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseUint(header, 10, 31); err == nil {
		return min(time.Duration(seconds)*time.Second, maxRetryAfter)
	}
	if at, err := http.ParseTime(header); err == nil {
		return min(max(at.Sub(now), 0), maxRetryAfter)
	}
	return 0
}
