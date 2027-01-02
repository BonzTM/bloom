package indexer

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/newznab"
)

const (
	// checkLimit bounds a check with its two or three calls and the pauses between them.
	checkLimit = 30 * time.Second
	// maxCategories bounds what Bloom keeps of the list of a site.
	maxCategories = 100
	// signInCheckLimit is for a check that can have to sign in first.
	signInCheckLimit = 2 * time.Minute
)

// CheckLimit is how long a check takes at most.
func CheckLimit() time.Duration { return signInCheckLimit + passTime }

// SiteClient calls one site.
type SiteClient interface {
	core.Indexer
	// HoldsSecret reports whether a text has the key of the site in it.
	HoldsSecret(text string) bool
}

// NewSiteClient returns the client for a site. admit is asked before each redirect.
func NewSiteClient(site core.IndexerSite, key core.SecretText, admit func(context.Context) error) (SiteClient, error) {
	return newznab.New(newznab.Config{
		Protocol: site.Protocol, Address: site.Address, APIKey: key, Hosts: site.Hosts, Admit: admit,
	})
}

// client refuses a site whose readable settings repeat the key. They are in the
// database as they are, and on the page.
func (s *Service) client(site core.IndexerSite, entered credentials, admit func(context.Context) error) (SiteClient, error) {
	texts := map[string][]string{"name": {site.Name}, "address": {site.Address}, "allowed_hosts": site.Hosts}
	var client SiteClient
	var err error
	if site.Definition == nil {
		client, err = s.NewSite(site, entered.key, admit)
	} else {
		values := entered.revealed()
		for name, code := range entered.once {
			values[name] = code.Reveal()
		}
		for name, value := range site.Definition.Settings {
			values[name], texts["settings."+name] = value, []string{value}
		}
		client, err = s.NewDefinitionSite(site, entered.content, values, admit, s.passesFor(site))
	}
	if err != nil {
		return nil, err
	}
	for field, readable := range texts {
		if slices.ContainsFunc(readable, client.HoldsSecret) {
			return nil, &core.IndexerSiteFieldError{Field: field, Code: "repeats_key"}
		}
	}
	return client, nil
}

// admit asks the gate for a redirect, which is a new call (ADR 0013). It is for a site that
// is not stored yet.
func (s *Service) admit(ctx context.Context) error {
	return s.Gate.Do(ctx, func(context.Context) error { return nil })
}

// admitTo also asks whether a stored site is still on, and still has this connection.
func (s *Service) admitTo(site core.IndexerSite) func(context.Context) error {
	return func(ctx context.Context) error {
		return s.Gate.Do(ctx, func(ctx context.Context) error {
			return s.stillCurrent(ctx, site, s.now().Add(2*maxWait)) // The call is under way, so no wait holds it.
		})
	}
}

// check proves that the site works with its key. Most sites tell what they offer
// without one, so only the search shows a wrong key, and the protocol.
func (s *Service) check(ctx context.Context, protocol core.IndexerProtocol, client SiteClient, take turn, signIn func(context.Context) error) (core.IndexerCapabilities, error) {
	limit := checkLimit
	if signIn != nil {
		limit = signInCheckLimit
	}
	if _, _, uses := passesOf(client); uses {
		limit += passTime
	}
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	offered, results, err := s.ask(limited, client, take, signIn)
	switch {
	case ctx.Err() != nil:
		return core.IndexerCapabilities{}, context.Cause(ctx)
	case errors.Is(err, core.ErrIndexerBusy) || errors.Is(err, core.ErrIndexerSignedInAgain) || errors.Is(err, core.ErrIndexerPassing):
		return core.IndexerCapabilities{}, err
	case limited.Err() != nil:
		return core.IndexerCapabilities{}, &core.IndexerError{Operation: "check", Kind: core.IndexerTimeout, Err: context.DeadlineExceeded}
	case err != nil:
		return core.IndexerCapabilities{}, err
	}
	return offered, rightProtocol(results, protocol)
}

// rightProtocol refuses the answer of a site that speaks the other one. Only a search shows
// it, and not every answer does.
func rightProtocol(results core.IndexerResults, protocol core.IndexerProtocol) error {
	if results.Protocol == "" || results.Protocol == protocol {
		return nil
	}
	return &core.IndexerError{Operation: "search", Kind: core.IndexerWrongProtocol}
}

// ask makes the two calls of a check.
func (s *Service) ask(ctx context.Context, client SiteClient, take turn, signIn func(context.Context) error) (core.IndexerCapabilities, core.IndexerResults, error) {
	offered, signedIn, err := s.capabilitiesSignedIn(ctx, client, take, signIn)
	if err != nil {
		return core.IndexerCapabilities{}, core.IndexerResults{}, err
	}
	var results core.IndexerResults
	search := func(ctx context.Context) error {
		var callErr error
		results, callErr = client.Search(ctx, core.IndexerQuery{Mode: anyMode(offered)})
		return callErr
	}
	err = take(ctx, search)
	switch {
	case kindOf(err) == core.IndexerNeedsCookie && !asksToWait(err):
		// The first call was a look already, and another one would not fit into the time.
		err = take(ctx, afterBeginAgain(client, err, search))
	case kindOf(err) == core.IndexerSignedOut && !signedIn && signIn != nil && !asksToWait(err):
		// The session has ended since the first call.
		if err = signIn(ctx); err == nil {
			signedIn, err = true, take(ctx, search)
		}
	}
	if signedIn {
		err = unclearAfterSignIn(err)
	}
	return offered, results, waitInstead(err)
}

// capabilitiesSignedIn signs in when the site does not know the account. That ends with a look
// at the login, so the site is not asked again what it offers. signedIn says whether it did.
func (s *Service) capabilitiesSignedIn(ctx context.Context, client SiteClient, take turn, signIn func(context.Context) error) (offered core.IndexerCapabilities, signedIn bool, err error) {
	offered, err = capabilities(ctx, client, take)
	if err = waitInstead(err); kindOf(err) != core.IndexerSignedOut || signIn == nil {
		return offered, false, err
	}
	signs, ok := signerOf(client)
	if !ok {
		return offered, false, err
	}
	if err = signIn(ctx); err != nil {
		return core.IndexerCapabilities{}, false, err
	}
	return bounded(signs.Offers()), true, nil
}

// capabilities is the first call of a check. A definition without a page for the look makes a
// search for it, which has the same way back as every other one. The look has its own.
func capabilities(ctx context.Context, client SiteClient, take turn) (core.IndexerCapabilities, error) {
	var offered core.IndexerCapabilities
	call := func(ctx context.Context) error {
		var callErr error
		offered, callErr = client.Capabilities(ctx)
		return callErr
	}
	err := take(ctx, call)
	if _, looks := lookerOf(client); !looks && kindOf(err) == core.IndexerNeedsCookie && !asksToWait(err) {
		err = take(ctx, afterBeginAgain(client, err, call))
	}
	if err != nil {
		return core.IndexerCapabilities{}, err
	}
	return bounded(offered), nil
}

func bounded(offered core.IndexerCapabilities) core.IndexerCapabilities {
	slices.Sort(offered.Categories)
	offered.Categories = slices.Compact(offered.Categories)
	offered.Categories = offered.Categories[:min(len(offered.Categories), maxCategories)]
	return offered
}

// anyMode prefers the search for a text, because without one it lists what is new.
func anyMode(offered core.IndexerCapabilities) core.IndexerSearchMode {
	for _, mode := range []core.IndexerSearchMode{core.IndexerSearchText, core.IndexerSearchSeries, core.IndexerSearchMovie} {
		if _, ok := offered.Modes[mode]; ok {
			return mode
		}
	}
	return core.IndexerSearchText
}
