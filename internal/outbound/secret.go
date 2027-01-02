package outbound

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// How a credential of the origin is found in the address of another host:
//
//   - One of minAnywhere characters or more is found anywhere after the scheme.
//   - A shorter one is found only as a whole value, path segment, or port, because
//     its characters are in ordinary links too: "id" is in "?id=795".
//
// The user and password of an address are always dropped, so they need no search.
// The limit of this rule: a short credential inside a longer value, in the name of
// a parameter, or in a host name is not found. Real keys of sites are longer.
const (
	minAnywhere      = 8
	maxEncodedLevels = 8
)

var (
	percentEncoded = regexp.MustCompile(`%[0-9a-fA-F]{2}`)
	anySlash       = regexp.MustCompile(`(?i)/|%(?:25)*2f`)
)

// secretPattern matches a credential in which each byte is plain or
// percent-encoded, any number of times. It reads the text that byByte returns. A
// short credential must be the whole text. When it has a separator in it, the
// address is cut inside it, so it must stand between two separators instead.
func secretPattern(secret string) *regexp.Regexp {
	before, after := "", ""
	if utf8.RuneCountInString(secret) < minAnywhere {
		before, after = `\A`, `\z`
		if strings.ContainsAny(secret, "/?#&=") {
			before, after = `(?:\A|[/?#&=]|%(?:25)*2f)`, `(?:\z|[/?#&]|%(?:25)*2f)`
		}
	}
	var pattern strings.Builder
	pattern.WriteString("(?i)" + before)
	for _, character := range byByte(secret) {
		if character == ' ' || character == '+' { // A query can have either for the other.
			pattern.WriteString("(?:[ +]|%(?:25)*(?:20|2b))")
			continue
		}
		fmt.Fprintf(&pattern, "(?:%s|%%(?:25)*%02x)", regexp.QuoteMeta(string(character)), character)
	}
	pattern.WriteString(after)
	return regexp.MustCompile(pattern.String())
}

// addSecret looks for the value of a cookie from now on.
func (c *Client) addSecret(value string) {
	for _, secret := range CookieSecrets(value) {
		pattern := secretPattern(secret.Reveal())
		c.secretsMu.Lock()
		if !slices.ContainsFunc(c.secrets, func(known *regexp.Regexp) bool { return known.String() == pattern.String() }) {
			c.secrets = append(c.secrets, pattern)
		}
		c.secretsMu.Unlock()
	}
}

// byByte makes one character of each byte, so that a letter of several bytes is
// found when only some of them are encoded.
func byByte(text string) string {
	characters := make([]rune, 0, len(text))
	for _, value := range []byte(text) {
		characters = append(characters, rune(value))
	}
	return string(characters)
}

// secretInParameter looks at one name=value of a query. Without "=", it is a value.
func (c *Client) secretInParameter(parameter string) bool {
	name, value, found := strings.Cut(parameter, "=")
	if !found {
		value = name
	}
	return c.holdsSecret(parameter) || c.holdsSecret(value)
}

// secretInAddress looks at the path segments, and at all that follows the scheme.
func (c *Client) secretInAddress(address *url.URL) bool {
	path := address.EscapedPath()
	segments := append(strings.Split(path, "/"), anySlash.Split(path, -1)...)
	_, rest, _ := strings.Cut(address.String(), "://")
	return slices.ContainsFunc(segments, c.holdsSecret) || c.holdsSecret(rest)
}

// HoldsSecret finds a credential of the origin in a text that the site sent, before
// it goes to a page. The rules for short credentials are those for addresses.
func (c *Client) HoldsSecret(text string) bool { return c.holdsSecret(text) }

// holdsSecret finds a credential of the origin in text. It looks before the first
// and after each level of decoding, because "%" before a credential such as "abc"
// turns its first characters into another one. Text with more levels than anybody
// needs counts as a credential.
func (c *Client) holdsSecret(text string) bool {
	c.secretsMu.RLock()
	defer c.secretsMu.RUnlock()
	for range maxEncodedLevels {
		bytes := byByte(text)
		if slices.ContainsFunc(c.secrets, func(secret *regexp.Regexp) bool { return secret.MatchString(bytes) }) {
			return true
		}
		if !percentEncoded.MatchString(text) {
			return false
		}
		text = percentEncoded.ReplaceAllStringFunc(text, decodeOne)
	}
	return true
}

func decodeOne(encoded string) string {
	decoded, err := url.PathUnescape(encoded)
	if err != nil {
		return encoded // The expression matches valid encodings only.
	}
	return decoded
}
