package outbound

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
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
	// MaxSecretBytes limits a credential. The cookie of a browser is the longest one.
	MaxSecretBytes = 8 << 10
	// maxBodyBytes has room for the largest file of a release as base64, and its parameters.
	maxBodyBytes = MaxFileBytes/3*4 + 4<<20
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
	// Admit is asked before each redirect, because it is a new call. Its error ends the
	// call. Nil admits all of them. The caller itself decides about the first one.
	Admit func(ctx context.Context) error
	// Gate starts each call and each redirect, when it is set. A client that makes several
	// calls for one task needs it, because the module can go off between them (ADR 0013).
	Gate core.ModuleGate
	// Cookies are the ones of the origin, which also sets them. They stand in place of a Cookie
	// header of the caller. Nil keeps none.
	Cookies *Cookies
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
	// Receive reads the answer, when its caller limits the memory of many calls together.
	// It gets at most one byte more than MaxBytes. Nil reads all of it.
	Receive Receiver
	// Uncompressed asks for the answer as it is, so that the other side can say how long it
	// is. One that is compressed in any case is still read.
	Uncompressed bool
}

// Receiver takes the body of an answer. It can wait before it reads.
type Receiver func(ctx context.Context, body io.Reader) ([]byte, error)

// Post is one POST to the origin.
type Post struct {
	URL         string
	ContentType string
	// Header goes along, so it can hold a key or a cookie.
	Header http.Header
	// Body can hold the credential. It goes to the origin and nowhere else.
	Body []byte
	// MaxBytes limits the answer after decompression.
	MaxBytes int64
	// Receive is the same as for a Request.
	Receive Receiver
}

// Response is the last answer of a call.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
	// Magnet is the link that a redirect led to, instead of an answer.
	Magnet core.SecretText
	// Address is where the answer came from, after the redirects. It can hold a key.
	Address core.SecretText
	// Redirects is how many led there. Without one, the answer is the one to the first call.
	Redirects int
}

// call is what Get and Post have in common.
type call struct {
	method       string
	header       http.Header
	body         []byte
	maxBytes     int64
	receive      Receiver
	uncompressed bool
}

// Client makes calls under one policy.
type Client struct {
	origin  *url.URL
	hosts   []string
	cookies *Cookies
	// secrets grows with each cookie that the origin sets.
	secrets   []*regexp.Regexp
	secretsMu sync.RWMutex
	redirects int
	magnet    bool
	admit     func(context.Context) error
	gate      core.ModuleGate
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
		origin: origin, secrets: secrets, redirects: policy.Redirects, magnet: policy.Magnet,
		admit: policy.Admit, gate: policy.Gate, timeout: policy.Timeout,
	}
	if client.timeout <= 0 {
		client.timeout = defaultTimeout
	}
	for _, host := range policy.Hosts {
		client.hosts = append(client.hosts, strings.ToLower(strings.TrimSuffix(host, ".")))
	}
	if client.cookies = policy.Cookies; client.cookies != nil {
		kept, _ := client.cookies.Kept()
		for _, cookie := range kept {
			client.addSecret(cookie.Value)
		}
	}
	client.transport = newTransport(dialWithinCall(SafeDialContext(policy.Resolver, policy.Dialer, client.checkAddress)))
	return client, nil
}

// ReplaceCookies puts others in the place of the ones of the policy, for example those that
// another process has stored. Their values are secrets from now on, and so are the old ones.
func (c *Client) ReplaceCookies(kept []Cookie, changed bool) {
	for _, cookie := range kept {
		c.addSecret(cookie.Value)
	}
	c.cookies.replace(kept, changed)
}

// AddSecret is for a credential that the site gives later, such as a token. From now on, no
// other host gets it.
func (c *Client) AddSecret(secret core.SecretText) { c.addSecret(secret.Reveal()) }

// IsFrom tells whether the answer came from the origin of this address, and not from another host
// after a redirect. Only the origin gets a credential, so only its answer can judge one.
func (r Response) IsFrom(address string) bool {
	from, err := url.Parse(r.Address.Reveal())
	if err != nil {
		return false
	}
	answered, err := Origin(from.Scheme + "://" + from.Host)
	own, ownErr := Origin(address)
	return err == nil && ownErr == nil && answered == own
}

// Origin returns the scheme, host, and port of an address in one spelling. A
// credential belongs to one origin.
func Origin(address string) (string, error) {
	origin, err := originOf(address)
	if err != nil {
		return "", err
	}
	return origin.Scheme + "://" + origin.Host, nil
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
		if len(secret.Reveal()) > MaxSecretBytes {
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
	return c.traced(ctx, http.MethodGet, func(ctx context.Context) (Response, *Error) {
		get := call{method: http.MethodGet, header: request.Header, maxBytes: request.MaxBytes, receive: request.Receive, uncompressed: request.Uncompressed}
		return c.follow(ctx, request.URL, get)
	})
}

// Post sends a body to the origin, once. It goes to no other host and follows no
// redirect, because the body can hold the credential and the call can change something.
// Error.Arrived tells whether the origin can have acted on a call that failed.
func (c *Client) Post(ctx context.Context, post Post) (Response, error) {
	return c.traced(ctx, http.MethodPost, func(ctx context.Context) (Response, *Error) { return c.post(ctx, post) })
}

func (c *Client) post(ctx context.Context, post Post) (Response, *Error) {
	response, _, refused := c.postOnce(ctx, post)
	if refused == nil && redirectOf(response) != "" {
		return Response{}, &Error{Reason: RefusedRedirects, Arrived: true}
	}
	return response, refused
}

// postOnce returns the first answer, which can be a redirect, and where it came from.
func (c *Client) postOnce(ctx context.Context, post Post) (Response, *url.URL, *Error) {
	if len(post.Body) > maxBodyBytes {
		return Response{}, nil, &Error{Reason: RefusedBody}
	}
	target, refused := c.target(c.origin, post.URL, c.origin.Scheme == "https")
	if refused != nil {
		return Response{}, nil, refused
	}
	if !sameOrigin(target, c.origin) {
		return Response{}, nil, &Error{Reason: RefusedHost, Host: target.Hostname()}
	}
	arrived := false
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { arrived = true }})
	header := post.Header.Clone()
	if header == nil {
		header = http.Header{}
	}
	header.Set("Content-Type", post.ContentType)
	response, err := c.send(ctx, target, call{method: http.MethodPost, header: header, body: post.Body, maxBytes: post.MaxBytes, receive: post.Receive})
	if err != nil {
		failed := *safeError(ctx, err)
		failed.Arrived = arrived
		return Response{}, nil, &failed
	}
	response.Address = core.NewSecretText(target.String())
	return response, target, nil
}

// SignIn sends a password to the origin, once, and returns the page that the origin leads to.
// A good sign-in is often a redirect, whose cookies count: that goes on with a GET by the
// ordinary rules, without the body. A redirect that wants the body again is refused. Every
// error after the origin has got the password has Arrived.
func (c *Client) SignIn(ctx context.Context, post Post) (Response, error) {
	return c.traced(ctx, http.MethodPost, func(ctx context.Context) (Response, *Error) {
		answer, target, refused := c.postOnce(ctx, post)
		if refused != nil {
			return Response{}, refused
		}
		next := redirectOf(answer)
		switch {
		case next == "":
			return answer, nil
		case answer.Status == http.StatusTemporaryRedirect || answer.Status == http.StatusPermanentRedirect:
			return Response{}, &Error{Reason: RefusedRedirects, Arrived: true}
		}
		header := post.Header.Clone()
		header.Del("Content-Type")
		page, refused := c.followFrom(ctx, target, next, 1, call{method: http.MethodGet, header: header, maxBytes: post.MaxBytes, receive: post.Receive})
		if refused != nil {
			failed := *refused
			failed.Arrived = true
			return Response{}, &failed
		}
		return page, nil
	})
}

func (c *Client) traced(ctx context.Context, method string, send func(context.Context) (Response, *Error)) (Response, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	ctx, span := otel.Tracer(tracerName).Start(ctx, "outbound "+method, trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("server.address", c.origin.Hostname())))
	defer span.End()
	response, refused := send(ctx)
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
func (c *Client) follow(ctx context.Context, first string, get call) (Response, *Error) {
	return c.followFrom(ctx, c.origin, first, 0, get)
}

// followFrom begins at a link of base, after some redirects of the same call.
func (c *Client) followFrom(ctx context.Context, base *url.URL, next string, redirects int, get call) (Response, *Error) {
	afterHTTPS := c.origin.Scheme == "https"
	for ; ; redirects++ {
		if c.magnet && redirects > 0 && IsMagnet(next) {
			return Response{Magnet: core.NewSecretText(next)}, nil
		}
		target, refused := c.target(base, next, afterHTTPS)
		if refused != nil {
			return Response{}, refused
		}
		if redirects > 0 && c.admit != nil {
			if err := c.admit(ctx); err != nil {
				return Response{}, &Error{Reason: RefusedStopped, Err: err}
			}
		}
		response, err := c.send(ctx, target, get)
		if err != nil {
			return Response{}, safeError(ctx, err)
		}
		next = redirectOf(response)
		if next == "" {
			response.Address, response.Redirects = core.NewSecretText(target.String()), redirects
			return response, nil
		}
		if redirects == c.redirects {
			return Response{}, &Error{Reason: RefusedRedirects}
		}
		base, afterHTTPS = target, afterHTTPS || target.Scheme == "https"
	}
}

// send asks the gate, when there is one, and makes the call in the time that it gives.
func (c *Client) send(ctx context.Context, target *url.URL, one call) (Response, error) {
	if c.gate == nil {
		return c.transmit(ctx, target, one)
	}
	started := false
	var response Response
	err := c.gate.Do(ctx, func(ctx context.Context) error {
		started = true
		var callErr error
		response, callErr = c.transmit(ctx, target, one)
		return callErr
	})
	if err != nil && !started && ctx.Err() == nil {
		err = &Error{Reason: RefusedStopped, Err: err}
	}
	return response, err
}

func (c *Client) transmit(ctx context.Context, target *url.URL, one call) (Response, error) {
	request, err := http.NewRequestWithContext(context.WithValue(ctx, callKey{}, ctx), one.method, target.String(), bytes.NewReader(one.body))
	if err != nil {
		return Response{}, &Error{Reason: RefusedAddress}
	}
	atOrigin := sameOrigin(target, c.origin)
	if one.header != nil && atOrigin {
		request.Header = one.header.Clone()
	}
	if c.cookies != nil {
		request.Header.Del("Cookie")
		if cookie := c.cookies.header(target); atOrigin && cookie != "" {
			request.Header.Set("Cookie", cookie)
		}
	}
	if request.Header.Get("User-Agent") == "" {
		request.Header.Set("User-Agent", "Bloom")
	}
	if one.uncompressed {
		request.Header.Set("Accept-Encoding", "identity")
	}
	answer, err := c.transport.RoundTrip(request)
	if err != nil {
		return Response{}, err
	}
	defer func() { _ = answer.Body.Close() }()
	if c.cookies != nil && atOrigin {
		for _, value := range c.cookies.take(target, answer.Header) {
			c.addSecret(value)
		}
	}
	response := Response{Status: answer.StatusCode, Header: answer.Header}
	if redirectOf(response) != "" {
		return response, nil
	}
	receive := one.receive
	if receive == nil {
		receive = func(_ context.Context, body io.Reader) ([]byte, error) { return io.ReadAll(body) }
	}
	body, err := decompressed(answer)
	if err != nil {
		return Response{}, err
	}
	response.Body, err = receive(ctx, sizedBody{io.LimitReader(body, one.maxBytes+1), body.length})
	if err != nil {
		return Response{}, err
	}
	if int64(len(response.Body)) > one.maxBytes {
		return Response{}, &Error{Reason: FailedTooLarge}
	}
	return response, nil
}

// decompressed does what the transport does by itself when nobody chose the encoding.
func decompressed(answer *http.Response) (sizedBody, error) {
	if !strings.EqualFold(answer.Header.Get("Content-Encoding"), "gzip") {
		return sizedBody{answer.Body, answer.ContentLength}, nil
	}
	plain, err := gzip.NewReader(answer.Body)
	return sizedBody{plain, -1}, err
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
