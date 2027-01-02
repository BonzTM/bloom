package helper

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/outbound"
)

// This file has everything that a helper gets. It writes each request into its log, so no
// credential may ever be in one.

// pageTime is how long the helper may try, in milliseconds. It cannot be stopped from here, so
// it is over before Bloom promises that nothing runs any more after a switch of the module.
const pageTime = 25_000

// Check is a bot check that stands before a site.
type Check struct {
	// Home is the address of the site that the operator entered. It has no credential.
	Home string
	// Page is the address that met the check, when Bloom itself has built it. It is empty for a
	// link that came from the site, because that can have a key that nobody knows as one.
	Page string
	// HoldsSecret finds a credential of the site in an address.
	HoldsSecret func(address string) bool
}

// address is the page when it is safe, and else the address of the site.
func (c Check) address() (string, error) {
	home, err := outbound.Origin(c.Home)
	if err != nil || c.HoldsSecret == nil || c.HoldsSecret(c.Home) {
		return "", &core.IndexerHelperError{Reason: core.HelperFailed}
	}
	if page, pageErr := outbound.Origin(withoutQuery(c.Page)); pageErr == nil && page == home && !c.HoldsSecret(c.Page) {
		return c.Page, nil
	}
	return c.Home, nil
}

// withoutQuery is for outbound.Origin, which takes the address of a service and no page.
func withoutQuery(address string) string {
	if end := strings.IndexAny(address, "?#"); end >= 0 {
		return address[:end]
	}
	return address
}

// question is the whole body of the call.
func (c Check) question() ([]byte, error) {
	address, err := c.address()
	if err != nil {
		return nil, err
	}
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false)
	err = encoder.Encode(struct {
		Command     string `json:"cmd"`
		Address     string `json:"url"`
		Time        int    `json:"maxTimeout"`
		OnlyCookies bool   `json:"returnOnlyCookies"`
	}{"request.get", address, pageTime, true})
	return bytes.TrimSpace(body.Bytes()), err
}
