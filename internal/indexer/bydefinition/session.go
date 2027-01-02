package bydefinition

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/BonzTM/bloom/internal/core"
)

// KeepsSession reports whether the site knows the account by cookies, which it can change
// with each answer.
func (c *Client) KeepsSession() bool { return c.cookies != nil }

// Session returns the cookies in the form for UseSession, and whether the last calls changed
// them. It is nil while they are only what the operator entered.
func (c *Client) Session() (text []byte, changed bool, err error) {
	kept, changed := c.cookies.Kept()
	if !c.hasChangedSession() {
		return nil, changed, nil
	}
	text, err = json.Marshal(kept)
	return text, changed, err
}

// UseSession goes on with the cookies of an earlier call, also of another process. No text begins
// with what the operator entered.
func (c *Client) UseSession(text []byte) error {
	kept := c.pasted
	if len(text) > 0 {
		kept = nil
		if err := json.Unmarshal(text, &kept); err != nil {
			return errors.New("the session is not valid JSON") // Without its text.
		}
	}
	c.guard.ReplaceCookies(kept, false)
	return nil
}

// hasChangedSession reports whether the site has changed what the operator entered.
func (c *Client) hasChangedSession() bool {
	if c.cookies == nil {
		return false
	}
	kept, _ := c.cookies.Kept()
	return !slices.Equal(kept, c.pasted)
}

// BeginAgain goes back to what the operator entered, for the next call. It returns false when
// the site has not changed that, after the first time, and for a password.
func (c *Client) BeginAgain() bool {
	if c.stays || c.site.SignsIn() || c.begunAgain || !c.hasChangedSession() {
		return false
	}
	c.begunAgain = true
	c.guard.ReplaceCookies(c.pasted, true)
	return true
}

// CallsFor is how many calls a search or a file can need, when it is made once more.
func (c *Client) CallsFor(kind core.IndexerUseKind) int {
	download := c.site.Definition.Download
	switch {
	case kind == core.IndexerUseSearch:
		return len(c.site.Definition.Search.Paths)
	case download == nil:
		return 1
	case c.answeredBefore != "" || download.Before == nil:
		return maxFetchCalls - 1
	}
	return maxFetchCalls
}

// StayInSession is for a client that only tries a definition. What the site refuses then can be
// the fault of that definition, so the session of the site stays as it is.
func (c *Client) StayInSession() { c.stays = true }
