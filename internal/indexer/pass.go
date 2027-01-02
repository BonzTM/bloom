package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/helper"
	"github.com/BonzTM/bloom/internal/outbound"
)

const (
	// parallelPasses is how many pages the helper opens at once for this process. Each one
	// starts a browser.
	parallelPasses = 2
	// passTime is what a check of settings gets more for a site with the helper.
	passTime = 35 * time.Second
)

// BotCheckHelper is the program of the operator. *helper.Service satisfies it.
type BotCheckHelper interface {
	// Pass and Works return core.ErrNotFound while there is none.
	Pass(ctx context.Context, check helper.Check) (outbound.Pass, time.Time, error)
	Works(ctx context.Context) error
}

// put is for a new pass.
func (p *sitePasses) put(ctx context.Context, pass openedPass) error {
	if p.isNew {
		p.unsaved = &pass
		return nil
	}
	return p.save(ctx, pass)
}

// ticketPass is the pass of a new site while a person reads the picture of its login. Nobody has
// stored the site yet, so its next check would begin without one.
type ticketPass struct {
	Pass     outbound.Pass `json:"pass"`
	PassedAt time.Time     `json:"passed_at"`
	EndsAt   time.Time     `json:"ends_at"`
}

// passForTicket returns nil when there is none, when the site is stored, or when it is very long.
func passForTicket(client SiteClient) *ticketPass {
	passes, _, uses := passesOf(client)
	if !uses || passes.unsaved == nil {
		return nil
	}
	made := &ticketPass{Pass: passes.unsaved.Pass, PassedAt: passes.unsaved.passedAt, EndsAt: passes.unsaved.endsAt}
	if text, err := json.Marshal(made); err != nil || len(text) > maxTicketPass {
		return nil
	}
	return made
}

// useTicketPass never takes the place of a newer pass: a sign-in that met the check again is
// repeated with the same ticket.
func useTicketPass(client SiteClient, pass *ticketPass) {
	if passes, _, uses := passesOf(client); uses && pass != nil && passes.isNew && passes.unsaved == nil {
		passes.unsaved = &openedPass{Pass: pass.Pass, passedAt: pass.PassedAt, endsAt: pass.EndsAt}
	}
}

// passWay gets a new pass for the site of a client.
type passWay func(ctx context.Context, client SiteClient) error

// pastBotCheck makes a call, and makes it once more when it met a bot check that the helper
// has passed since.
func (s *Service) pastBotCheck(ctx context.Context, client SiteClient, way passWay, call func(context.Context) error) error {
	err := call(ctx)
	if _, _, uses := passesOf(client); !uses || kindOf(err) != core.IndexerNeedsHelper {
		return err
	}
	if passErr := way(ctx, client); errors.Is(passErr, core.ErrNotFound) {
		return err // There is no helper.
	} else if passErr != nil {
		return passErr
	}
	return stillChecked(call(ctx))
}

func stillChecked(err error) error {
	if kindOf(err) != core.IndexerNeedsHelper {
		return err
	}
	return &core.IndexerError{Operation: "pass the bot check", Kind: core.IndexerCheckStays}
}

// turnPastBotCheck does that for each call of a check that a person waits for.
func (s *Service) turnPastBotCheck(client SiteClient, way passWay, take turn) turn {
	return func(ctx context.Context, call func(context.Context) error) error {
		return s.pastBotCheck(ctx, client, way, func(ctx context.Context) error { return take(ctx, call) })
	}
}

// settleBotCheck is that for a search or a file, whose first call is over.
func (s *Service) settleBotCheck(ctx context.Context, site core.IndexerSite, call doubt) error {
	ctx, cancel := context.WithDeadline(ctx, call.deadline)
	defer cancel()
	first := true
	return s.pastBotCheck(ctx, call.client, s.passOfStored(site, false), func(ctx context.Context) error {
		if first {
			first = false
			return call.err
		}
		err := s.repeat(ctx, site, call)
		if errors.Is(err, core.ErrIndexerBusy) {
			return core.ErrIndexerPassing // The pass took the time, and the next call has it.
		}
		return err
	})
}

// passOfNew is the way of a site that is not stored yet, in the turns of its check.
func (s *Service) passOfNew(take turn) passWay {
	return func(ctx context.Context, client SiteClient) error {
		return take(ctx, func(ctx context.Context) error { return s.makePass(ctx, client) })
	}
}

// passJob is a pass for a stored site that somebody waits for.
type passJob struct {
	site   core.IndexerSite
	passes *sitePasses
	check  helper.Check
	// had is the pass with which the check showed.
	had    time.Time
	person bool
	done   chan error
	left   <-chan struct{}
}

// RunPasses gets the passes until the module goes off. One goes on when nobody waits for it
// any more, because the next call needs it.
func (s *Service) RunPasses(ctx context.Context) error {
	var running sync.WaitGroup
	defer running.Wait()
	free := make(chan struct{}, parallelPasses)
	for {
		select {
		case <-ctx.Done():
			return nil
		case job := <-s.passes:
			running.Go(func() {
				var err error
				select {
				case free <- struct{}{}:
					err = s.passInTurn(ctx, job)
					<-free
				case <-ctx.Done():
					err = context.Cause(ctx)
				}
				select {
				case job.done <- err:
				case <-job.left: // Whoever waits notes the failure, and else this does.
					_ = s.noteFailure(ctx, job.site, err) //nolint:errcheck // It returns err, and logs the rest.
				}
			})
		}
	}
}

// passOfStored is the way of a stored site. It waits until ctx ends. Then the pass goes on, and
// the error is core.ErrIndexerPassing.
func (s *Service) passOfStored(site core.IndexerSite, person bool) passWay {
	return func(ctx context.Context, client SiteClient) error {
		passes, checked, _ := passesOf(client)
		job := passJob{site: site, passes: passes, check: checkOf(passes.site, checked), had: passes.used, person: person, done: make(chan error), left: ctx.Done()}
		select {
		case s.passes <- job:
		case <-time.After(handoffTime):
			return core.ErrIndexerBusy
		case <-ctx.Done():
			return core.ErrIndexerBusy
		}
		select {
		case err := <-job.done:
			return err
		case <-ctx.Done():
			return core.ErrIndexerPassing
		}
	}
}

func checkOf(site core.IndexerSite, client checkedClient) helper.Check {
	return helper.Check{Home: site.Address, Page: client.CheckedPage(), HoldsSecret: client.HoldsSecretInAddress}
}

// passInTurn is one call to the site, so it has its turn, and the gap begins at its end.
func (s *Service) passInTurn(ctx context.Context, job passJob) error {
	limited, cancel := context.WithTimeout(ctx, 2*callLease) // with the wait for the turn
	defer cancel()
	return s.turnOf(job.site, job.person)(limited, func(ctx context.Context) error {
		if now := job.passes.current(ctx); !now.passedAt.IsZero() && !now.passedAt.Equal(job.had) {
			return nil // Another process has one meanwhile.
		}
		return s.passCheck(ctx, job.passes, job.check)
	})
}

func (s *Service) makePass(ctx context.Context, client SiteClient) error {
	passes, checked, _ := passesOf(client)
	return s.passCheck(ctx, passes, checkOf(passes.site, checked))
}

// passCheck asks the helper.
func (s *Service) passCheck(ctx context.Context, passes *sitePasses, check helper.Check) error {
	began := s.now()
	pass, ends, err := s.Helper.Pass(ctx, check)
	if failed, ok := errors.AsType[*core.IndexerHelperError](err); ok {
		return helperFailure(failed)
	}
	if err != nil {
		return err
	}
	now := s.now()
	s.Logger.LogAttrs(ctx, slog.LevelInfo, "the helper has passed the bot check of an indexer site",
		slog.String("site_id", passes.site.ID), slog.Duration("took", now.Sub(began)))
	return passes.put(ctx, openedPass{Pass: pass, passedAt: now, endsAt: core.NormalizeTime(ends)})
}

func helperFailure(failed *core.IndexerHelperError) error {
	kind := core.IndexerHelperFailed
	switch failed.Reason {
	case core.HelperUnreachable, core.HelperTimeout, core.HelperCertificate, core.HelperForbidden:
		kind = core.IndexerHelperAway
	case core.HelperOther, core.HelperFailed:
	}
	return &core.IndexerError{Operation: "pass the bot check", Kind: kind, Err: failed}
}

// leavesToPerson tells that a check of Bloom itself met a bot check that the helper can pass.
// It starts no browser for a site that nobody uses, and nothing changes. Only a failure of the
// helper itself ends here, when the helper answers again.
func (s *Service) leavesToPerson(ctx context.Context, site core.IndexerSite, client SiteClient, err error) (bool, error) {
	if _, _, uses := passesOf(client); !uses || kindOf(err) != core.IndexerNeedsHelper {
		return false, nil
	}
	worksErr := s.Helper.Works(ctx)
	switch {
	case errors.Is(worksErr, core.ErrNotFound):
		return false, nil
	case worksErr == nil && site.Failure != nil && site.Failure.Reason == string(core.IndexerHelperAway):
		return true, s.noteAnswer(ctx, site, site.Capabilities)
	}
	return true, nil
}
