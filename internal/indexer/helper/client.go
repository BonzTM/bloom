// Package helper calls the program of the operator that passes the bot check of a site
// (spec 0007). It speaks the public API of FlareSolverr.
package helper

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	apiPath        = "/v1"
	maxAnswerBytes = 1 << 20
	maxVersion     = 50
	// versionLimit bounds a call that opens no browser.
	versionLimit = 10 * time.Second
	// passLimit bounds a call that opens a page, with the start of the browser.
	passLimit = 30 * time.Second
	// answerLimit bounds the question after that, whether the helper is there at all. Both fit
	// into the turn of the site.
	answerLimit = 5 * time.Second
)

// Config is one helper.
type Config struct {
	// Address is the program, with or without the final /v1.
	Address string
	// Gate starts each call. Nil lets each of them out.
	Gate core.ModuleGate
	// Timeout is the one of a call for the version by default.
	Timeout time.Duration
	// Resolver and Dialer replace the network in tests.
	Resolver outbound.Resolver
	Dialer   outbound.Dialer
}

// Client makes one attempt for each call. The helper gets no credential and no redirect.
type Client struct {
	endpoint string
	guard    *outbound.Client
}

// New checks the address. It makes no call.
func New(config Config) (*Client, error) {
	guard, err := outbound.New(outbound.Policy{
		Address: config.Address, Timeout: cmp.Or(config.Timeout, versionLimit), Gate: config.Gate, Resolver: config.Resolver, Dialer: config.Dialer,
	})
	if err != nil {
		return nil, fmt.Errorf("helper address: %w", err)
	}
	endpoint := strings.TrimRight(config.Address, "/")
	if !strings.HasSuffix(endpoint, apiPath) {
		endpoint += apiPath
	}
	return &Client{endpoint: endpoint, guard: guard}, nil
}

type answer struct {
	Status  string
	Version string
	// Sessions is in the answer also when there are none. Many programs answer with a status
	// and a version, and only a helper with this.
	Sessions *[]string
}

// Version asks for the open sessions, because that opens no browser. Each answer has the
// version.
func (c *Client) Version(ctx context.Context) (string, error) {
	response, err := c.ask(ctx, []byte(`{"cmd":"sessions.list"}`))
	if err != nil {
		return "", err
	}
	var said answer
	if json.Unmarshal(response.Body, &said) != nil {
		return "", &core.IndexerHelperError{Reason: core.HelperOther}
	}
	if response.Status == http.StatusInternalServerError && said.Status == "error" && isVersion(said.Version) {
		return "", &core.IndexerHelperError{Reason: core.HelperFailed}
	}
	if response.Status != http.StatusOK || said.Status != "ok" || said.Sessions == nil || !isVersion(said.Version) {
		return "", &core.IndexerHelperError{Reason: core.HelperOther}
	}
	return said.Version, nil
}

// Pass lets the helper open the page of a site, and returns what lets Bloom through, and until
// when.
func (c *Client) Pass(ctx context.Context, check Check, now time.Time) (outbound.Pass, time.Time, error) {
	question, err := check.question()
	if err != nil {
		return outbound.Pass{}, time.Time{}, err
	}
	response, err := c.ask(ctx, question)
	if err != nil {
		return outbound.Pass{}, time.Time{}, err
	}
	return passOf(response, check.Home, now)
}

// ask makes every call.
func (c *Client) ask(ctx context.Context, question []byte) (outbound.Response, error) {
	response, err := c.guard.Post(ctx, outbound.Post{URL: c.endpoint, ContentType: "application/json", Body: question, MaxBytes: maxAnswerBytes})
	if err != nil {
		return outbound.Response{}, callFailure(err)
	}
	return response, nil
}

// isVersion keeps a long or strange text of another program off the page.
func isVersion(text string) bool {
	return text != "" && len(text) <= maxVersion &&
		!strings.ContainsFunc(text, func(r rune) bool { return r > unicode.MaxASCII || !unicode.IsGraphic(r) })
}

// callFailure returns why Bloom itself ended the call, such as core.ErrModuleOff, or what is
// wrong with the helper.
func callFailure(err error) error {
	refused, ok := errors.AsType[*outbound.Error](err)
	if !ok {
		return err
	}
	if refused.Reason == outbound.RefusedStopped || refused.Reason == outbound.FailedCanceled {
		return refused.Err
	}
	reason := core.HelperOther // For example a redirect, or a large page.
	switch refused.Reason {
	case outbound.FailedUnreachable:
		reason = core.HelperUnreachable
	case outbound.FailedTimeout:
		reason = core.HelperTimeout
	case outbound.FailedCertificate:
		reason = core.HelperCertificate
	case outbound.RefusedForbidden:
		reason = core.HelperForbidden
	default:
	}
	return &core.IndexerHelperError{Reason: reason, Err: refused}
}
