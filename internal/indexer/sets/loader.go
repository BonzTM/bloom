// Package sets loads the definitions of sites without an API from their source
// (spec 0007).
package sets

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/outbound"
)

// DefaultAddress is the public source, which Bloom uses unless the operator names
// another one. It redirects to the second host.
const (
	DefaultAddress = "https://github.com/Prowlarr/Indexers/archive/refs/heads/master.zip"
	defaultHost    = "codeload.github.com"
)

const (
	// passInterval is how soon the first set is there after the module goes on, and how
	// soon Bloom notices that a wait is over.
	passInterval = 15 * time.Second
	storeLimit   = 10 * time.Second
	// The three parts of one try. Nothing renews the lease, so it outlives them all.
	downloadLimit = time.Minute
	readLimit     = 30 * time.Second
	saveLimit     = 30 * time.Second
	leaseTime     = 3 * time.Minute
	maxRedirects  = 5
	// lookInterval is the time between two looks for a newer set. lookSpread keeps
	// installations that started together from asking together.
	lookInterval = 24 * time.Hour
	lookSpread   = time.Hour
)

// Dependencies are the boundaries of the loader.
type Dependencies struct {
	Source core.DefinitionSourceStore
	Writer core.DefinitionSetWriter
	Gate   core.ModuleGate
	Clock  core.Clock
	Logger *slog.Logger
	// Resolver and Dialer replace the network in tests.
	Resolver outbound.Resolver
	Dialer   outbound.Dialer
}

// Loader gets the first set, and looks for a newer one once a day. A lease lets one process
// load at a time.
type Loader struct{ deps Dependencies }

// NewLoader validates dependencies and returns a stopped loader.
func NewLoader(deps Dependencies) (*Loader, error) {
	if deps.Source == nil || deps.Writer == nil || deps.Gate == nil || deps.Clock == nil || deps.Logger == nil {
		return nil, errors.New("definition loader: all dependencies are required")
	}
	return &Loader{deps: deps}, nil
}

// Run looks for work until its context ends.
func (l *Loader) Run(ctx context.Context) error {
	ticker := time.NewTicker(passInterval)
	defer ticker.Stop()
	for {
		if err := l.RunOnce(ctx); err != nil && ctx.Err() == nil {
			l.deps.Logger.WarnContext(ctx, "definitions were not loaded", "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// RunOnce loads a set when one is wanted or the day is over, without a wait, and while no other
// process does it.
func (l *Loader) RunOnce(ctx context.Context) error {
	if state, err := l.state(ctx); err != nil || !isDue(state, l.deps.Clock.Now()) {
		return err
	}
	token, claimed, err := l.claim(ctx)
	if err != nil || !claimed {
		return err
	}
	// Another process can have loaded it, or failed, just before the claim.
	state, err := l.state(ctx)
	if err != nil || !isDue(state, l.deps.Clock.Now()) {
		return errors.Join(err, l.release(ctx, token, state))
	}
	err = l.deps.Gate.Do(ctx, func(ctx context.Context) error { return l.load(ctx, token, state) })
	if err == nil || errors.Is(err, core.ErrDefinitionLeaseLost) {
		return err
	}
	if wasStopped(ctx, err) {
		return l.release(ctx, token, state)
	}
	return errors.Join(err, l.release(ctx, token, l.failed(state, err)))
}

// wasStopped tells an end of the module or of Bloom from a failure of the source. It
// is no failure, so the next start tries at once.
func wasStopped(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, context.Canceled) ||
		errors.Is(err, core.ErrModuleOff) || errors.Is(err, core.ErrModuleCallEnded)
}

// isDue tells that a set is wanted, or that the day is over, and no wait holds it.
func isDue(state core.DefinitionSourceState, now time.Time) bool {
	isOver := func(wait *time.Time) bool { return wait == nil || !wait.After(now) }
	return isOver(state.RetryAt) && (state.Wanted || state.SetAddress != "" && isOver(state.NextLookAt))
}

func (l *Loader) state(ctx context.Context) (core.DefinitionSourceState, error) {
	ctx, cancel := context.WithTimeout(ctx, storeLimit)
	defer cancel()
	return l.deps.Source.DefinitionSource(ctx)
}

func (l *Loader) claim(ctx context.Context) (token string, claimed bool, err error) {
	token, err = core.NewID()
	if err != nil {
		return "", false, fmt.Errorf("create definition lease: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, storeLimit)
	defer cancel()
	now := l.now()
	claimed, err = l.deps.Source.ClaimDefinitionSource(ctx, core.DefinitionLease{Token: token, ExpiresAt: now.Add(leaseTime)}, now)
	return token, claimed, err
}

// release also tries it after a stop. Without it, the lease ends by itself.
func (l *Loader) release(ctx context.Context, token string, state core.DefinitionSourceState) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeLimit)
	defer cancel()
	return l.deps.Source.ReleaseDefinitionSource(ctx, token, state)
}

// load is one call through the gate, with the record of its result.
func (l *Loader) load(ctx context.Context, token string, state core.DefinitionSourceState) error {
	address, archive, err := l.download(ctx, state)
	if err != nil {
		return err
	}
	readCtx, cancel := context.WithTimeout(ctx, readLimit)
	defer cancel()
	found, err := definition.ReadSet(readCtx, archive)
	if err != nil {
		return fmt.Errorf("read the set: %w", err)
	}
	next := l.now().Add(lookInterval + rand.N(lookSpread)) //nolint:gosec // It is no secret.
	if found.SHA256 == state.SkippedSHA256 || found.SHA256 == state.SetSHA256 && address == state.SetAddress {
		return l.keep(ctx, token, next)
	}
	set, err := newSet(l.deps.Logger, address, found, l.now())
	if err != nil {
		return err
	}
	set.NextLookAt = &next
	saveCtx, cancel := context.WithTimeout(ctx, saveLimit)
	defer cancel()
	if err := l.deps.Writer.UseDefinitionSet(saveCtx, token, set); err != nil {
		return errors.Join(errNotStored, err)
	}
	l.deps.Logger.InfoContext(ctx, "definitions loaded", "version", set.Version,
		"definitions", len(set.Definitions), "unreadable", countProblems(set.Definitions))
	return nil
}

// keep ends a look that found nothing new.
func (l *Loader) keep(ctx context.Context, token string, nextLook time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, storeLimit)
	defer cancel()
	return l.deps.Writer.KeepDefinitionSet(ctx, token, nextLook)
}

func (l *Loader) download(ctx context.Context, state core.DefinitionSourceState) (address string, archive []byte, err error) {
	address, hosts := placeOf(state)
	client, err := outbound.New(outbound.Policy{
		Address: address, Hosts: hosts, Redirects: maxRedirects, Timeout: downloadLimit, Admit: l.admit,
		Resolver: l.deps.Resolver, Dialer: l.deps.Dialer,
	})
	if err != nil {
		return "", nil, err
	}
	response, err := client.Get(ctx, outbound.Request{URL: address, MaxBytes: definition.MaxSetBytes})
	if err != nil {
		return "", nil, err
	}
	if response.Status != http.StatusOK {
		return "", nil, &statusError{status: response.Status, wait: outbound.RetryAfter(response.Header, l.now())}
	}
	return address, response.Body, nil
}

// admit asks the gate for a redirect, which is a new call (ADR 0013).
func (l *Loader) admit(ctx context.Context) error {
	return l.deps.Gate.Do(ctx, func(context.Context) error { return nil })
}

// newSet is what Bloom keeps of an archive.
func newSet(logger *slog.Logger, address string, found *definition.Set, now time.Time) (core.DefinitionSet, error) {
	id, err := core.NewID()
	if err != nil {
		return core.DefinitionSet{}, fmt.Errorf("create definition set: %w", err)
	}
	set := core.DefinitionSet{
		ID: id, Address: address, Version: found.Version, SHA256: found.SHA256, License: found.License,
		AddedAt: now, Definitions: make([]core.SiteDefinition, 0, len(found.Files)),
	}
	if !found.Date.IsZero() {
		set.Date = new(core.NormalizeTime(found.Date))
	}
	for _, file := range found.Files {
		stored := core.SiteDefinition{SiteID: file.ID, Name: file.Name, Type: file.Type, Format: file.Format, Content: file.Content}
		if file.Problem != nil {
			stored.Problem = file.Problem.Error()
			definition.LogFault(logger, file.ID, file.Problem)
		}
		set.Definitions = append(set.Definitions, stored)
	}
	return set, nil
}

func countProblems(definitions []core.SiteDefinition) int {
	count := 0
	for _, each := range definitions {
		if each.Problem != "" {
			count++
		}
	}
	return count
}

// failed is the state after one more failure.
func (l *Loader) failed(state core.DefinitionSourceState, err error) core.DefinitionSourceState {
	state.Failures++
	state.Failure = reasonOf(err)
	wait := core.IndexerWait(state.Failures)
	if answered, ok := errors.AsType[*statusError](err); ok {
		wait = cmp.Or(answered.wait, wait)
	}
	state.RetryAt = new(l.now().Add(wait))
	return state
}

func (l *Loader) now() time.Time { return core.NormalizeTime(l.deps.Clock.Now()) }
