package indexer

import (
	"net/url"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	// keyPlace stands for the key of the site. No link of a site can have it, because an
	// address has no control characters.
	keyPlace = "\x00"
	// minKeyInside is how long a key must be to be looked for inside other text. A shorter
	// one is there by chance, and counts only as a whole value.
	minKeyInside = 8
)

// keptLink is what a reference keeps of a link, so that it follows a change of the key. The
// old key is not kept, and the new one goes only where the old one was, at the same origin.
type keptLink struct {
	Link string `json:"link"`
	// Connection is nil when the link has no credential any more. Otherwise it has one in a
	// form that Bloom cannot replace, such as encoded twice. Then it works only until
	// somebody changes the key.
	Connection *int64 `json:"connection,omitempty"`
}

// keepLink takes the key out of a link. holds finds every credential of the site, in each
// form. Another host never gets the key, so there its parameter goes away.
func keepLink(link string, site core.IndexerSite, key core.SecretText, holds func(string) bool) keptLink {
	kept := keptLink{Link: link}
	if !outbound.IsMagnet(link) {
		kept.Link = withoutKey(link, key.Reveal(), sameOriginAs(link, site.Address))
	}
	if holds(strings.ReplaceAll(kept.Link, keyPlace, "")) {
		kept.Connection = &site.Connection
	}
	return kept
}

func sameOriginAs(link, address string) bool {
	target, err := url.Parse(link)
	if err != nil {
		return false
	}
	of, err := outbound.Origin(target.Scheme + "://" + target.Host)
	own, ownErr := outbound.Origin(address)
	return err == nil && ownErr == nil && of == own
}

// withKey gives the link with the key that the site has now.
func (k keptLink) withKey(key core.SecretText) core.SecretText {
	return core.NewSecretText(strings.ReplaceAll(k.Link, keyPlace, encoded(key.Reveal())))
}

// encoded is right in a path and in a query.
func encoded(key string) string { return strings.ReplaceAll(url.QueryEscape(key), "+", "%20") }

// withoutKey works on the text, because a site can sign the rest of an address.
func withoutKey(text, key string, keepPlace bool) string {
	if key == "" {
		return text
	}
	path, query, hasQuery := strings.Cut(text, "?")
	segments := strings.Split(path, "/")
	for index, segment := range segments {
		segments[index], _ = replaceKey(segment, key)
	}
	path = strings.Join(segments, "/")
	if !keepPlace { // An address of another host with the key in its path is refused later.
		path, _, _ = strings.Cut(text, "?")
	}
	if !hasQuery {
		return path
	}
	parameters := strings.Split(query, "&")
	left := parameters[:0]
	for _, parameter := range parameters {
		name, value, hasValue := strings.Cut(parameter, "=")
		if !hasValue {
			name, value = "", parameter
		}
		replaced, found := replaceKey(value, key)
		switch {
		case !found:
			left = append(left, parameter)
		case keepPlace && hasValue:
			left = append(left, name+"="+replaced)
		case keepPlace:
			left = append(left, replaced)
		}
	}
	if len(left) == 0 {
		return path
	}
	return path + "?" + strings.Join(left, "&")
}

func replaceKey(text, key string) (string, bool) {
	if plain, err := url.QueryUnescape(text); err == nil && plain == key {
		return keyPlace, true
	}
	if plain, err := url.PathUnescape(text); err == nil && plain == key {
		return keyPlace, true
	}
	if len(key) < minKeyInside {
		return text, false
	}
	replaced := strings.NewReplacer(key, keyPlace, encoded(key), keyPlace, url.QueryEscape(key), keyPlace).Replace(text)
	return replaced, replaced != text
}
