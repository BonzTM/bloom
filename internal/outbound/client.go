package outbound

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	tracerName     = "github.com/BonzTM/bloom/internal/outbound"
	defaultTimeout = 30 * time.Second
	maxHeaderBytes = 64 << 10
	maxRedirects   = 5
	maxSecretBytes = 4 << 10
)

// Policy says what the calls for one site, download client, source, or helper may
// reach. Its zero values allow the least: no other host, redirect, or magnet link.
type Policy struct {
	// Address is what the operator entered. Its scheme, host, and port are the
	// origin: the only place that can be private, and that gets a credential.
	Address string
	// Hosts are other public hosts that the operator allowed.
	Hosts []string
	// Secrets are the credentials of the origin. They are removed from the query
	// of a call to another host. Elsewhere in its address, they refuse the call.
	Secrets []core.SecretText
	// Redirects is how many a call may follow, from 0 to 5.
	Redirects int
	// Magnet allows a redirect to a magnet link.
	Magnet bool
	// Timeout limits a call with its redirects and answer. The default is 30 seconds.
	Timeout time.Duration
	// Resolver and Dialer replace the network in tests.
	Resolver Resolver
	Dialer   Dialer
}

// Request is one GET.
type Request struct {
	URL string
	// Header goes to the origin only, so it can hold a key or a cookie.
	Header http.Header
	// MaxBytes limits the answer after decompression.
	MaxBytes int64
}

// Response is the last answer of a call.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
	// Magnet is the link that a redirect led to, instead of an answer.
	Magnet core.SecretText
}

// Client makes calls under one policy.
type Client struct {
	origin    *url.URL
	hosts     []string
	secrets   []*regexp.Regexp
	redirects int
	magnet    bool
	timeout   time.Duration
	transport *http.Transport
}

// New checks the address of the policy. It does not look up its name.
func New(policy Policy) (*Client, error) {
	if policy.Redirects < 0 || policy.Redirects > maxRedirects {
		return nil, fmt.Errorf("outbound redirects: %w", core.ErrInvalidArgument)
	}
	secrets, err := secretPatterns(policy.Secrets)
	if err != nil {
		return nil, err
	}
	origin, err := originOf(policy.Address)
	if err != nil {
		return nil, err
	}
	client := &Client{
		origin: origin, secrets: secrets, redirects: policy.Redirects, magnet: policy.Magnet, timeout: policy.Timeout,
	}
	if client.timeout <= 0 {
		client.timeout = defaultTimeout
	}
	for _, host := range policy.Hosts {
		client.hosts = append(client.hosts, strings.ToLower(strings.TrimSuffix(host, ".")))
	}
	client.transport = newTransport(dialWithinCall(SafeDialContext(policy.Resolver, policy.Dialer, client.checkAddress)))
	return client, nil
}

func originOf(address string) (*url.URL, error) {
	// The error of the check does not repeat the address, which can hold a key.
	_, err := core.ValidateMediaServerURL(address, strings.HasPrefix(address, "http:"))
	if err != nil {
		return nil, fmt.Errorf("outbound address: %w", core.ErrInvalidArgument)
	}
	parsed, err := url.Parse(address)
	if err != nil {
		return nil, fmt.Errorf("outbound address: %w", core.ErrInvalidArgument)
	}
	origin, refused := normalize(parsed)
	if refused != nil {
		return nil, refused
	}
	if literal, err := netip.ParseAddr(origin.Hostname()); err == nil && reachOf(literal) == reachForbidden {
		return nil, &Error{Reason: RefusedForbidden}
	}
	return origin, nil
}

func secretPatterns(secrets []core.SecretText) ([]*regexp.Regexp, error) {
	var patterns []*regexp.Regexp
	for _, secret := range secrets {
		if len(secret.Reveal()) > maxSecretBytes {
			return nil, fmt.Errorf("outbound credential: %w", core.ErrInvalidArgument)
		}
		if secret != (core.SecretText{}) {
			patterns = append(patterns, secretPattern(secret.Reveal()))
		}
	}
	return patterns, nil
}

// newTransport has no proxy, because a proxy would choose the address. It keeps
// no connection, so every call checks the addresses again.
func newTransport(dial func(context.Context, string, string) (net.Conn, error)) *http.Transport {
	return &http.Transport{
		DialContext: dial, DisableKeepAlives: true, TLSHandshakeTimeout: 5 * time.Second,
		MaxResponseHeaderBytes: maxHeaderBytes, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	}
}

func (c *Client) checkAddress(target string, address netip.Addr) error {
	if target == endpoint(c.origin) {
		if reachOf(address) == reachForbidden {
			return &Error{Reason: RefusedForbidden}
		}
		return nil
	}
	host, _, err := net.SplitHostPort(target)
	if err != nil {
		return &Error{Reason: RefusedAddress}
	}
	if refused := refusedOther(host, address); refused != nil {
		return refused
	}
	return nil
}

// Get makes one call and follows its redirects. Every error is an *Error.
//
// The span names the origin and nothing else: the address of a call can hold a key,
// so the HTTP tracing of the other adapters, which records it, must not be used here.
func (c *Client) Get(ctx context.Context, request Request) (Response, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	ctx, span := otel.Tracer(tracerName).Start(ctx, "outbound GET", trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("server.address", c.origin.Hostname())))
	defer span.End()
	response, refused := c.follow(ctx, request)
	if refused != nil {
		span.SetAttributes(attribute.String("error.type", string(refused.Reason)))
		span.SetStatus(codes.Error, string(refused.Reason))
		return Response{}, refused
	}
	span.SetAttributes(attribute.Int("http.response.status_code", response.Status))
	return response, nil
}

// follow handles redirects itself. The standard client would put the address of
// the call, with its key, into the Referer header for the next host.
func (c *Client) follow(ctx context.Context, request Request) (Response, *Error) {
	base, next := c.origin, request.URL
	afterHTTPS := c.origin.Scheme == "https"
	for redirects := 0; ; redirects++ {
		if c.magnet && redirects > 0 && IsMagnet(next) {
			return Response{Magnet: core.NewSecretText(next)}, nil
		}
		target, refused := c.target(base, next, afterHTTPS)
		if refused != nil {
			return Response{}, refused
		}
		response, err := c.send(ctx, target, request)
		if err != nil {
			return Response{}, safeError(ctx, err)
		}
		next = redirectOf(response)
		if next == "" {
			return response, nil
		}
		if redirects == c.redirects {
			return Response{}, &Error{Reason: RefusedRedirects}
		}
		base, afterHTTPS = target, afterHTTPS || target.Scheme == "https"
	}
}

func (c *Client) send(ctx context.Context, target *url.URL, request Request) (Response, error) {
	call, err := http.NewRequestWithContext(context.WithValue(ctx, callKey{}, ctx), http.MethodGet, target.String(), http.NoBody)
	if err != nil {
		return Response{}, &Error{Reason: RefusedAddress}
	}
	if request.Header != nil && sameOrigin(target, c.origin) {
		call.Header = request.Header.Clone()
	}
	call.Header.Set("User-Agent", "Bloom")
	answer, err := c.transport.RoundTrip(call)
	if err != nil {
		return Response{}, err
	}
	defer func() { _ = answer.Body.Close() }()
	response := Response{Status: answer.StatusCode, Header: answer.Header}
	if redirectOf(response) != "" {
		return response, nil
	}
	response.Body, err = io.ReadAll(io.LimitReader(answer.Body, request.MaxBytes+1))
	if err != nil {
		return Response{}, err
	}
	if int64(len(response.Body)) > request.MaxBytes {
		return Response{}, &Error{Reason: FailedTooLarge}
	}
	return response, nil
}

func redirectOf(response Response) string {
	switch response.Status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return response.Header.Get("Location")
	default:
		return ""
	}
}

// IsMagnet reports whether a link is a magnet link.
func IsMagnet(link string) bool {
	scheme, _, found := strings.Cut(link, ":")
	return found && strings.EqualFold(scheme, magnetScheme)
}
