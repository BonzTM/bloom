package outbound

import (
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	magnetScheme = "magnet"
	// A longer address is not a link, and the search for a secret reads it again
	// for each level of encoding.
	maxAddressBytes = 8 << 10
)

// normalize returns address with one spelling of its host, so that hosts can be
// compared. A host with other letters than ASCII needs its xn-- form.
func normalize(address *url.URL) (*url.URL, *Error) {
	host := strings.ToLower(strings.TrimSuffix(address.Hostname(), "."))
	isHTTP := address.Scheme == "http" || address.Scheme == "https"
	if !isHTTP || host == "" || strings.ContainsFunc(host, func(r rune) bool { return r >= utf8.RuneSelf }) {
		return nil, &Error{Reason: RefusedAddress}
	}
	if literal, err := netip.ParseAddr(host); err == nil {
		host = literal.Unmap().String()
	}
	result := *address
	result.User = nil
	port := address.Port()
	if port == defaultPort(address.Scheme) {
		port = ""
	}
	result.Host = strings.TrimSuffix(net.JoinHostPort(host, port), ":")
	return &result, nil
}

func defaultPort(scheme string) string {
	if scheme == "https" {
		return "443"
	}
	return "80"
}

// endpoint is the host and port that the transport passes to the dialer.
func endpoint(address *url.URL) string {
	port := address.Port()
	if port == "" {
		port = defaultPort(address.Scheme)
	}
	return net.JoinHostPort(address.Hostname(), port)
}

func sameOrigin(a, b *url.URL) bool { return a.Scheme == b.Scheme && a.Host == b.Host }

// target decides about one call, link, or redirect, before any connection.
// The dialer then decides about the addresses behind the name.
func (c *Client) target(base *url.URL, raw string, afterHTTPS bool) (*url.URL, *Error) {
	reference, err := url.Parse(raw)
	if err != nil || len(raw) > maxAddressBytes {
		return nil, &Error{Reason: RefusedAddress}
	}
	address, refused := normalize(base.ResolveReference(reference))
	if refused != nil {
		return nil, refused
	}
	if sameOrigin(address, c.origin) {
		if afterHTTPS && address.Scheme == "http" {
			return nil, &Error{Reason: RefusedDowngrade}
		}
		return address, nil
	}
	return c.otherTarget(address, afterHTTPS)
}

func (c *Client) otherTarget(address *url.URL, afterHTTPS bool) (*url.URL, *Error) {
	host := address.Hostname()
	if c.holdsSecret(address.Host) || c.holdsSecret(address.Port()) { // An error can name both.
		return nil, &Error{Reason: RefusedSecret}
	}
	if afterHTTPS && address.Scheme == "http" {
		return nil, &Error{Reason: RefusedDowngrade, Host: host}
	}
	if host == c.origin.Hostname() && address.Scheme == "https" && c.origin.Scheme == "http" {
		return nil, &Error{Reason: RefusedUseHTTPS, Host: address.Host}
	}
	if host == c.origin.Hostname() {
		return nil, &Error{Reason: RefusedPort, Host: address.Host}
	}
	if refused := refusedLiteral(host); refused != nil {
		return nil, refused
	}
	if !slices.Contains(c.hosts, host) {
		return nil, &Error{Reason: RefusedHost, Host: host}
	}
	// The rest of the query stays as it is, because it can be signed.
	address.RawQuery = strings.Join(slices.DeleteFunc(strings.Split(address.RawQuery, "&"), c.secretInParameter), "&")
	if c.secretInAddress(address) {
		return nil, &Error{Reason: RefusedSecret, Host: host}
	}
	return address, nil
}

// refusedLiteral spares the operator a question about an address that no
// permission opens.
func refusedLiteral(host string) *Error {
	if literal, err := netip.ParseAddr(host); err == nil {
		return refusedOther(host, literal)
	}
	return nil
}

func refusedOther(host string, address netip.Addr) *Error {
	switch reachOf(address) {
	case reachPublic:
		return nil
	case reachPrivate:
		return &Error{Reason: RefusedPrivate, Host: host}
	default:
		return &Error{Reason: RefusedForbidden, Host: host}
	}
}
