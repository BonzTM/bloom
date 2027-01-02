package indexer

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	// signInLimit bounds a sign-in: three calls of 20 seconds at most, and the gaps of a slow
	// site between them. signInLease is longer, so the site stays claimed meanwhile.
	signInLimit = 80 * time.Second
	signInLease = 90 * time.Second
	// maxUnsureSignIns is how often in a day a login goes out without a success, and maxSignIns
	// how often at all. Many sites lock an account after a few wrong ones.
	maxUnsureSignIns = 3
	maxSignIns       = 10
	// maxSessionAge ends a session that Bloom made with a password.
	maxSessionAge = 30 * 24 * time.Hour
)

// signer is a client whose site takes a name and a password.
type signer interface {
	SignsIn() bool
	// SameLogin tells that these values have the same name and password for this site.
	SameLogin(values map[string]string) bool
	// SignIn sends them once. sent is false when the site never got them.
	SignIn(ctx context.Context) (sent bool, err error)
	Offers() core.IndexerCapabilities
}

func signerOf(client SiteClient) (signer, bool) {
	if stored, ok := client.(*sessionClient); ok {
		client = stored.SiteClient
	}
	signs, ok := client.(signer)
	return signs, ok && signs.SignsIn()
}

// signInJob is a sign-in at a stored site that somebody waits for.
type signInJob struct {
	site   core.IndexerSite
	client *sessionClient
	// began is the session that the site did not know.
	began time.Time
	// person says that somebody asked for just this, which is over the waits of the site.
	person bool
	wish   loginWish
	done   chan error
	left   <-chan struct{}
}

// RunSignIns signs in at the sites until the module goes off. A sign-in is never cut off
// because nobody waits for it any more: then nobody would know whether the site had got the
// password.
func (s *Service) RunSignIns(ctx context.Context) error {
	var running sync.WaitGroup
	defer running.Wait()
	for {
		select {
		case <-ctx.Done():
			return nil
		case job := <-s.signIns:
			running.Go(func() {
				err := s.signInInTurn(ctx, job)
				select {
				case job.done <- err:
				case <-job.left: // Whoever waits notes the failure, and else this does.
					_ = s.noteFailure(ctx, job.site, err) //nolint:errcheck // It returns err, and logs the rest.
				}
			})
		}
	}
}

// signInAgain hands a sign-in to the worker, and waits for it until ctx ends. Then the sign-in
// goes on, and the error is ErrIndexerSignedInAgain.
func (s *Service) signInAgain(ctx context.Context, client *sessionClient, person bool, wish loginWish) error {
	job := signInJob{site: client.site, client: client, began: client.began, person: person, wish: wish, done: make(chan error), left: ctx.Done()}
	select {
	case s.signIns <- job:
	case <-time.After(handoffTime):
		return core.ErrIndexerBusy
	case <-ctx.Done():
		return core.ErrIndexerBusy
	}
	select {
	case err := <-job.done:
		return err
	case <-ctx.Done():
		return core.ErrIndexerSignedInAgain
	}
}

func (s *Service) signInInTurn(ctx context.Context, job signInJob) error {
	limited, cancel := context.WithTimeout(ctx, signInLease+signInLimit) // with the wait for the turn
	defer cancel()
	return s.turnFor(job.site, turnWish{overWaits: job.person, lease: signInLease})(limited, func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, signInLimit)
		defer cancel()
		now, err := s.openSession(ctx, job.site)
		if err != nil {
			return err
		}
		if len(now.text) > 0 && !now.BeganAt.Equal(job.began) && !s.tooOld(job.client, now) {
			return nil // Another process has signed in meanwhile.
		}
		if err = s.maySignIn(ctx, job); err != nil {
			return err
		}
		return s.sendLogin(ctx, job)
	})
}

// tooOld is never true for a site with a picture, because Bloom cannot sign in there by itself.
func (s *Service) tooOld(client SiteClient, session openedSession) bool {
	if _, hasPicture := picturedOf(client); hasPicture {
		return false
	}
	return s.now().Sub(session.BeganAt) >= maxSessionAge
}

// maySignIn holds for all processes and over restarts, because the caller has the turn.
func (s *Service) maySignIn(ctx context.Context, job signInJob) error {
	refused, err := s.Store.IndexerLoginRefused(ctx, job.site.ID, job.site.Connection)
	if err != nil {
		return err
	}
	if refused && !job.wish.confirmed {
		return &core.IndexerError{Operation: "login", Kind: core.IndexerLoginRefused}
	}
	now := s.now()
	unsure, unsureErr := s.Store.IndexerLimitUntil(ctx, job.site.ID, core.IndexerUseUnsure, maxUnsureSignIns, now)
	all, allErr := s.Store.IndexerLimitUntil(ctx, job.site.ID, core.IndexerUseSignIn, maxSignIns, now)
	if err = errors.Join(unsureErr, allErr); err != nil {
		return err
	}
	if until := later(unsure, all); !until.IsZero() {
		return &core.IndexerError{Operation: "login", Kind: core.IndexerLoginPaused, RetryAfter: until.Sub(now)}
	}
	if job.person {
		return nil
	}
	recent, err := s.Store.IndexerUsedSince(ctx, job.site.ID, core.IndexerUseSignIn, now.Add(-quietTime))
	if err == nil && recent {
		err = core.ErrIndexerBusy
	}
	return err
}

func later(one, other time.Time) time.Time {
	if one.After(other) {
		return one
	}
	return other
}

// sendLogin stores the sending before it, so that one whose process dies counts as unclear.
func (s *Service) sendLogin(ctx context.Context, job signInJob) error {
	if !job.client.isReview {
		if err := s.Store.DeleteIndexerSession(ctx, job.site.ID, job.site.Connection); err != nil {
			return err
		}
	}
	if job.wish.AccountID != "" {
		left, err := s.sendingsLeft(ctx, job.site.ID)
		if err != nil {
			return err
		}
		job.wish.left = left
	}
	ids := map[core.IndexerUseKind]string{}
	for _, kind := range []core.IndexerUseKind{core.IndexerUseUnsure, core.IndexerUseSignIn} {
		id, err := core.NewID()
		if err != nil {
			return err
		}
		if err = s.Store.AddIndexerUse(ctx, core.IndexerUse{ID: id, SiteID: job.site.ID, Kind: kind, At: s.now()}); err != nil {
			return err
		}
		ids[kind] = id
	}
	sent, err := s.signInAs(ctx, job.client, job.wish)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseLimit)
	defer cancel()
	switch {
	case !sent:
		return errors.Join(err, s.Store.RemoveIndexerUse(ctx, ids[core.IndexerUseUnsure]), s.Store.RemoveIndexerUse(ctx, ids[core.IndexerUseSignIn]))
	case kindOf(err) == core.IndexerLoginRefused:
		return errors.Join(err, s.Store.RefuseIndexerLogin(ctx, job.site.ID, job.site.Connection, s.now()))
	case err != nil:
		return err
	}
	return errors.Join(
		s.keepSession(ctx, job.site, job.client.keeper, openedSession{}),
		s.Store.RemoveIndexerUse(ctx, ids[core.IndexerUseUnsure]),
		s.Store.AcceptIndexerLogin(ctx, job.site.ID, job.site.Connection),
	)
}

// settleSignedOut signs in after a call that the site refused, and makes the call once more.
// Without the time for that, the sign-in goes on, and the next call finds its session.
func (s *Service) settleSignedOut(ctx context.Context, site core.IndexerSite, call doubt) error {
	client, ok := call.client.(*sessionClient)
	if !ok {
		return call.err
	}
	signIn := func(ctx context.Context) error { return s.signInAgain(ctx, client, false, loginWish{}) }
	if err := s.pastBotCheck(ctx, client, s.passOfStored(site, false), signIn); err != nil {
		return err
	}
	err := s.repeat(ctx, site, call)
	if errors.Is(err, core.ErrIndexerBusy) {
		return core.ErrIndexerSignedInAgain
	}
	return unclearAfterSignIn(err)
}

// unclearAfterSignIn is for a site that does not know the account right after a good sign-in.
func unclearAfterSignIn(err error) error {
	if err = waitInstead(err); kindOf(err) != core.IndexerSignedOut {
		return err
	}
	return &core.IndexerError{Operation: "login", Kind: core.IndexerLoginUnclear}
}

// refusedBefore tells a person that the site has refused this login, before it goes out again.
func (s *Service) refusedBefore(ctx context.Context, site core.IndexerSite, client SiteClient, confirmed bool) error {
	if _, signs := signerOf(client); !signs || confirmed {
		return nil
	}
	refused, err := s.Store.IndexerLoginRefused(ctx, site.ID, site.Connection)
	if err == nil && refused {
		err = core.ErrIndexerLoginWasRefused
	}
	return err
}

// signInOfCheck returns how a check signs in: for a stored login as every other call, and for
// a new one at once, because only this check knows it.
func (s *Service) signInOfCheck(client SiteClient, take turn, way passWay, wish loginWish) func(context.Context) error {
	if _, ok := signerOf(client); !ok {
		return nil
	}
	if stored, ok := client.(*sessionClient); ok {
		return func(ctx context.Context) error {
			return s.pastBotCheck(ctx, client, way, func(ctx context.Context) error { return s.signInAgain(ctx, stored, true, wish) })
		}
	}
	return func(ctx context.Context) error {
		return take(ctx, func(ctx context.Context) error {
			_, err := s.signInAs(ctx, client, wish)
			return err
		})
	}
}

// signInOfWorker is for a check of Bloom itself.
func (s *Service) signInOfWorker(client SiteClient) func(context.Context) error {
	stored, ok := client.(*sessionClient)
	if _, signs := signerOf(client); !ok || !signs {
		return nil
	}
	return func(ctx context.Context) error { return s.signInAgain(ctx, stored, false, loginWish{}) }
}

// isSessionOver tells that the site has another session by now than the last call had, or none.
// It is for a site with a password only: the cookie of a browser changes with each answer.
func (s *Service) isSessionOver(ctx context.Context, client SiteClient) (over bool, err error) {
	stored, ok := client.(*sessionClient)
	if _, signs := signerOf(client); !ok || !signs {
		return false, nil
	}
	// In a turn, because that look can still be under way.
	err = s.turnOf(stored.site, false)(ctx, func(ctx context.Context) error {
		now, openErr := s.openSession(ctx, stored.site)
		over = openErr == nil && !now.BeganAt.Equal(stored.began)
		return openErr
	})
	return over, err
}
