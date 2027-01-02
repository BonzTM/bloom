package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/bydefinition"
	"github.com/BonzTM/bloom/internal/outbound"
	"github.com/BonzTM/bloom/internal/secrets"
)

// This file keeps what lets Bloom through the bot check of a site: sealed for the site, its
// definition, and its origin, for all processes.

const passPurpose = "indexer-site-pass" //nolint:gosec // The purpose of a pass, and no pass.

// checkedClient is a client whose site can have a bot check before it.
type checkedClient interface {
	Passes() bydefinition.Passes
	CheckedPage() string
	HoldsSecretInAddress(address string) bool
}

// passesOf returns the pass of a site that uses the helper, and its client.
func passesOf(client SiteClient) (*sitePasses, checkedClient, bool) {
	if stored, ok := client.(*sessionClient); ok {
		client = stored.SiteClient
	}
	checked, ok := client.(checkedClient)
	if !ok {
		return nil, nil, false
	}
	passes, ok := checked.Passes().(*sitePasses)
	return passes, checked, ok && passes != nil
}

// sitePasses gives the client of one site the pass that is stored at the moment of each call.
type sitePasses struct {
	service *Service
	site    core.IndexerSite
	// used is when the pass of the last call was made, or zero for a call without one.
	used time.Time
	// unsaved is the pass of a site that is not stored yet.
	isNew   bool
	unsaved *openedPass
}

type openedPass struct {
	outbound.Pass

	passedAt, endsAt time.Time
}

// passesFor is nil for a site without the helper.
func (s *Service) passesFor(site core.IndexerSite) bydefinition.Passes {
	if site.Definition == nil || !site.Definition.UsesHelper {
		return nil
	}
	return &sitePasses{service: s, site: site}
}

// Open implements bydefinition.Passes. A pass that cannot be read is none: the check then
// shows, and the helper passes it again.
func (p *sitePasses) Open(ctx context.Context) outbound.Pass {
	found := p.current(ctx)
	p.used = found.passedAt
	return found.Pass
}

func (p *sitePasses) current(ctx context.Context) openedPass {
	now := p.service.now()
	if p.isNew {
		if p.unsaved == nil || !now.Before(p.unsaved.endsAt) {
			return openedPass{}
		}
		return *p.unsaved
	}
	stored, err := p.service.Store.IndexerPass(ctx, p.site.ID)
	if errors.Is(err, core.ErrNotFound) || err == nil && !now.Before(stored.EndsAt) {
		return openedPass{}
	}
	opened := openedPass{passedAt: stored.PassedAt, endsAt: stored.EndsAt}
	if err == nil {
		var text []byte
		if text, err = p.service.Cipher.Decrypt(stored.Sealed, passContext(p.site)); err == nil && json.Unmarshal(text, &opened.Pass) != nil {
			err = errors.New("the pass is not valid JSON") // Without its text.
		}
	}
	if err != nil {
		p.warn(ctx, "the pass for a bot check cannot be used", err)
		return openedPass{}
	}
	return opened
}

// Keep implements bydefinition.Passes.
func (p *sitePasses) Keep(ctx context.Context, pass outbound.Pass) {
	if p.isNew {
		if p.unsaved != nil {
			p.unsaved.Pass = pass
		}
		return
	}
	storing, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseLimit)
	defer cancel()
	sealed, err := p.sealed(pass)
	if err == nil {
		err = p.service.Store.ChangeIndexerPass(storing, p.site.ID, p.used, sealed)
	}
	if err != nil {
		p.warn(ctx, "the changed pass for a bot check was not stored", err)
	}
}

// Drop implements bydefinition.Passes.
func (p *sitePasses) Drop(ctx context.Context) {
	if p.used.IsZero() {
		return
	}
	if p.isNew {
		p.unsaved = nil
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseLimit)
	defer cancel()
	if err := p.service.Store.DeleteIndexerPass(ctx, p.site.ID, p.used); err != nil {
		p.warn(ctx, "the pass for a bot check was not deleted", err)
	}
}

// saveUnsaved stores the pass of a site that was new before.
func (p *sitePasses) saveUnsaved(ctx context.Context) error {
	if p.unsaved == nil {
		return nil
	}
	return p.save(ctx, *p.unsaved)
}

func (p *sitePasses) save(ctx context.Context, pass openedPass) error {
	sealed, err := p.sealed(pass.Pass)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseLimit)
	defer cancel()
	return p.service.Store.SaveIndexerPass(ctx, p.site.ID, core.IndexerPass{Sealed: sealed, PassedAt: pass.passedAt, EndsAt: pass.endsAt})
}

func (p *sitePasses) sealed(pass outbound.Pass) ([]byte, error) {
	text, err := json.Marshal(pass)
	if err != nil {
		return nil, err
	}
	defer clear(text)
	return p.service.Cipher.Encrypt(text, passContext(p.site))
}

func (p *sitePasses) warn(ctx context.Context, message string, err error) {
	p.service.Logger.LogAttrs(ctx, slog.LevelWarn, message, slog.String("site_id", p.site.ID), slog.Any("error", err))
}

// passContext binds a pass to the site, its definition, and its origin.
func passContext(site core.IndexerSite) secrets.Context {
	bound := sessionContext(site)
	bound.Purpose = passPurpose
	return bound
}
