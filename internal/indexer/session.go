package indexer

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/secrets"
)

// sessionPurpose keeps a sealed session apart from every other secret of the site.
const sessionPurpose = "indexer-site-session"

// sessionKeeper is a client whose site knows the account by something that the site itself can
// change with each answer, such as a cookie.
type sessionKeeper interface {
	KeepsSession() bool
	// Session is nil while it is only what the operator entered.
	Session() (text []byte, changed bool, err error)
	UseSession(text []byte) error
	// BeginAgain goes back to what the operator entered, at most once. It returns false when
	// there is nothing to go back to.
	BeginAgain() bool
	// StayInSession is for a try: a refusal does not end the session.
	StayInSession()
}

// beginner is a client that can go back to what the operator entered, for its next call.
type beginner interface {
	beginAgain(ctx context.Context) (bool, error)
}

// beginAgain does that for any client. The session of a stored site goes away with it.
func beginAgain(ctx context.Context, client SiteClient) (bool, error) {
	if stored, ok := client.(beginner); ok {
		return stored.beginAgain(ctx)
	}
	keeper, ok := keeperOf(client)
	return ok && keeper.BeginAgain(), nil
}

// beginAgain has to be in the turn of the site, as every change of its session.
func (c *sessionClient) beginAgain(ctx context.Context) (bool, error) {
	stored, err := c.service.openSession(ctx, c.site)
	if err != nil {
		return false, err
	}
	if err = c.keeper.UseSession(stored.text); err != nil || !c.keeper.BeginAgain() {
		return false, err
	}
	return true, c.service.Store.DeleteIndexerSession(ctx, c.site.ID, c.site.Connection)
}

func keeperOf(client SiteClient) (sessionKeeper, bool) {
	keeper, ok := client.(sessionKeeper)
	return keeper, ok && keeper.KeepsSession()
}

// sessionClient makes each call of a stored site with the session that is stored at that
// moment, and stores what the site has changed. Each call is in the turn of the site, so no
// other process changes the session meanwhile.
type sessionClient struct {
	SiteClient

	keeper  sessionKeeper
	service *Service
	site    core.IndexerSite
	// began is the start of the session that the last call had.
	began time.Time
	// isTry says that a refusal can be the fault of a new definition, so it ends no session.
	isTry bool
}

// withSession is for a stored site only: the check of new settings keeps its session until
// they are stored.
func (s *Service) withSession(client SiteClient, site core.IndexerSite) SiteClient {
	keeper, ok := keeperOf(client)
	if !ok {
		return client
	}
	return &sessionClient{SiteClient: client, keeper: keeper, service: s, site: site}
}

// withSessionOfTry goes on with the session of the site, and never ends it.
func (s *Service) withSessionOfTry(client SiteClient, site core.IndexerSite) SiteClient {
	keeper, ok := keeperOf(client)
	if !ok {
		return client
	}
	keeper.StayInSession()
	return &sessionClient{SiteClient: client, keeper: keeper, service: s, site: site, isTry: true}
}

func (c *sessionClient) Capabilities(ctx context.Context) (offered core.IndexerCapabilities, err error) {
	err = c.inSession(ctx, func() error {
		offered, err = c.SiteClient.Capabilities(ctx)
		return err
	})
	return offered, err
}

func (c *sessionClient) Search(ctx context.Context, query core.IndexerQuery) (results core.IndexerResults, err error) {
	err = c.inSession(ctx, func() error {
		results, err = c.SiteClient.Search(ctx, query)
		return err
	})
	return results, err
}

func (c *sessionClient) Fetch(ctx context.Context, link core.SecretText) (file core.IndexerFile, err error) {
	err = c.inSession(ctx, func() error {
		file, err = c.SiteClient.Fetch(ctx, link)
		return err
	})
	return file, err
}

// LooksAtLogin and LookAtLogin make it a loginLooker when its client is one.
func (c *sessionClient) LooksAtLogin() bool {
	_, ok := lookerOf(c.SiteClient)
	return ok
}

// LookAtLogin is for a client that looks at the login.
func (c *sessionClient) LookAtLogin(ctx context.Context) (begun bool, err error) {
	looker, ok := lookerOf(c.SiteClient)
	if !ok {
		return false, nil
	}
	err = c.inSession(ctx, func() error {
		begun, err = looker.LookAtLogin(ctx)
		return err
	})
	return begun, err
}

// CallsFor is the one of its client, or one.
func (c *sessionClient) CallsFor(kind core.IndexerUseKind) int { return callsFor(c.SiteClient, kind) }

func callsFor(client SiteClient, kind core.IndexerUseKind) int {
	if steps, ok := client.(interface {
		CallsFor(kind core.IndexerUseKind) int
	}); ok {
		return steps.CallsFor(kind)
	}
	return 1
}

func (c *sessionClient) inSession(ctx context.Context, call func() error) error {
	stored, err := c.service.openSession(ctx, c.site)
	if err != nil {
		return err
	}
	c.began = stored.BeganAt
	if _, signs := signerOf(c); signs && c.service.tooOld(stored) {
		stored.text = nil
	}
	if err = c.keeper.UseSession(stored.text); err != nil {
		return err
	}
	callErr := call() // The site can change the session with a bad answer too.
	if err = c.service.keepSession(ctx, c.site, c.keeper, stored); err != nil {
		c.service.Logger.LogAttrs(ctx, slog.LevelWarn, "the session at an indexer site was not stored", slog.String("site_id", c.site.ID), slog.Any("error", err))
	}
	waits := waitInstead(callErr)
	if kindOf(waits) == kindOf(callErr) || c.isTry {
		return waits
	}
	// Without the session, the next call signs in, also when the site would ask for a wait again.
	return errors.Join(waits, c.service.Store.DeleteIndexerSession(ctx, c.site.ID, c.site.Connection))
}

// openedSession has no text when the site has none.
type openedSession struct {
	core.IndexerSession

	text []byte
}

func (s *Service) openSession(ctx context.Context, site core.IndexerSite) (openedSession, error) {
	session, err := s.Store.IndexerSession(ctx, site.ID, site.Connection)
	if errors.Is(err, core.ErrNotFound) {
		return openedSession{}, nil
	}
	if err != nil {
		return openedSession{}, err
	}
	text, err := s.Cipher.Decrypt(session.Sealed, sessionContext(site))
	if err != nil {
		// What the operator entered is still there, so the site begins with that again.
		s.Logger.LogAttrs(ctx, slog.LevelWarn, "the session at an indexer site cannot be opened", slog.String("site_id", site.ID), slog.Any("error", err))
		return openedSession{}, nil
	}
	return openedSession{session, text}, nil
}

func (s *Service) keepSession(ctx context.Context, site core.IndexerSite, keeper sessionKeeper, before openedSession) error {
	text, changed, err := keeper.Session()
	if err != nil || !changed {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseLimit)
	defer cancel()
	if len(text) == 0 {
		return s.Store.DeleteIndexerSession(ctx, site.ID, site.Connection)
	}
	session, err := s.sealSession(site, text)
	if err != nil {
		return err
	}
	if !before.BeganAt.IsZero() {
		session.BeganAt = before.BeganAt
	}
	err = s.Store.SaveIndexerSession(ctx, site.ID, site.Connection, *session)
	if errors.Is(err, core.ErrIndexerSiteChanged) {
		return nil // Another login has its own session.
	}
	return err
}

func (s *Service) sealSession(site core.IndexerSite, text []byte) (*core.IndexerSession, error) {
	sealed, err := s.Cipher.Encrypt(text, sessionContext(site))
	if err != nil {
		return nil, err
	}
	return &core.IndexerSession{Sealed: sealed, BeganAt: s.now()}, nil
}

// sessionContext binds a session to the site, its definition, and its origin.
func sessionContext(site core.IndexerSite) secrets.Context {
	bound := releaseRefContext(site)
	bound.Purpose = sessionPurpose
	if site.Definition != nil {
		bound.Kind = site.Definition.ID
	}
	return bound
}

// keepsSession reports whether the changed site goes on with the session of today: while the
// login and the origin stay, as when somebody allows a host.
func (s *Service) keepsSession(ctx context.Context, stored core.IndexerSiteRecord, next core.IndexerSite, entered credentials, client SiteClient) (bool, error) {
	if next.Definition == nil || !sameOrigin(stored.Address, next.Address) {
		return false, nil
	}
	have, err := s.storedCredentials(stored)
	if kindOf(err) == core.IndexerMissingCredentials {
		return false, nil
	}
	signs, ok := signerOf(client)
	if err != nil || !ok {
		return err == nil && maps.Equal(have.secrets, entered.secrets), err
	}
	return s.sameLogin(ctx, stored, have, signs)
}

// sameLogin compares what the site gets, because the name of an account is no secret.
func (s *Service) sameLogin(ctx context.Context, stored core.IndexerSiteRecord, have credentials, next signer) (bool, error) {
	before, err := s.client(stored.IndexerSite, have, s.admitTo(stored.IndexerSite))
	if err != nil {
		return false, err
	}
	signs, ok := signerOf(before)
	if !ok {
		return false, nil
	}
	one, oneErr := signs.Login(ctx)
	other, otherErr := next.Login(ctx)
	return one == other, errors.Join(oneErr, otherErr)
}

// entersSecret tells that somebody has filled in a secret field of the site.
func entersSecret(stored core.IndexerSiteRecord, settings Settings) bool {
	return stored.Definition != nil && slices.ContainsFunc(stored.Definition.SecretNames, func(name string) bool {
		value := settings.Values[name]
		return value != nil && *value != ""
	})
}
