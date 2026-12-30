package core

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	// MediaSessionRecheckInterval is how long Bloom relies on the last answer of a
	// media server about whether its users may still sign in.
	MediaSessionRecheckInterval = 5 * time.Minute
	mediaSessionRetryInterval   = time.Minute
	// mediaSessionClockSkew is how far the clocks of two replicas may differ.
	mediaSessionClockSkew    = time.Minute
	mediaSessionCheckTimeout = 2 * time.Second
)

// ErrMediaSessionEnded reports a session whose media identity may no longer
// sign in as the account.
var ErrMediaSessionEnded = errors.New("the media-server sign-in is no longer valid")

// MediaSession names the media identity that started a session.
type MediaSession struct {
	AccountID     string
	MediaServerID string
	MediaUserID   string
	// AuthenticatedAt is when the media server accepted the password.
	AuthenticatedAt time.Time
	// Epoch is the link's sign-in epoch from when the session began.
	Epoch int64
}

// MediaSessionLinks reports whether the link behind a session still allows it.
type MediaSessionLinks interface {
	MediaSessionLinked(ctx context.Context, session MediaSession) (bool, error)
}

// MediaUserStatusReader is an optional adapter capability. It returns every
// user of a server with whether the server has disabled it. A user that is
// absent from the answer no longer exists.
type MediaUserStatusReader interface {
	MediaUserStatuses(ctx context.Context) (map[string]bool, error)
}

// MediaUserStatusAnswer is one server's complete answer about its users.
type MediaUserStatusAnswer struct {
	MediaServerID string
	// Epoch is the server's sign-in epoch from before it was asked.
	Epoch    int64
	AskedAt  time.Time
	Disabled map[string]bool
}

// MediaServerStatusReader reads user states of one registered server.
type MediaServerStatusReader interface {
	MediaUserStatuses(ctx context.Context, mediaServerID string) (map[string]bool, error)
}

type mediaServerStatuses struct {
	disabled map[string]bool
	// asked is when the request for disabled began, and attempted is when the
	// last request began, whether or not it was answered.
	asked, attempted, next time.Time
	// attemptedFor is the newest sign-in that an extra request was made for.
	attemptedFor time.Time
	checking     bool
}

// MediaSessionGuard decides whether sessions that began with a media-server
// sign-in may continue. The link is read for every request. The media server is
// asked at most once in each interval for each server, by one request at a
// time, and a server that does not answer never ends a session.
type MediaSessionGuard struct {
	links   MediaSessionLinks
	servers MediaServerStatusReader
	clock   Clock

	mu       sync.Mutex
	statuses map[string]*mediaServerStatuses
}

// NewMediaSessionGuard validates dependencies.
func NewMediaSessionGuard(links MediaSessionLinks, servers MediaServerStatusReader, clock Clock) (*MediaSessionGuard, error) {
	if links == nil || servers == nil || clock == nil {
		return nil, fmt.Errorf("media session guard: %w", ErrInvalidArgument)
	}
	return &MediaSessionGuard{
		links: links, servers: servers, clock: clock, statuses: make(map[string]*mediaServerStatuses),
	}, nil
}

// Check returns ErrMediaSessionEnded when the session must end.
func (g *MediaSessionGuard) Check(ctx context.Context, session MediaSession) error {
	linked, err := g.links.MediaSessionLinked(ctx, session)
	if err != nil {
		return fmt.Errorf("check media session link: %w", err)
	}
	if !linked {
		return ErrMediaSessionEnded
	}
	if g.beginCheck(session) {
		g.refresh(ctx, session.MediaServerID)
	}
	if g.refused(session) {
		return ErrMediaSessionEnded
	}
	return nil
}

// Confirm records that the media server has just accepted the user, so that a
// remembered refusal does not end the new session.
func (g *MediaSessionGuard) Confirm(mediaServerID, mediaUserID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if state := g.statuses[mediaServerID]; state != nil && state.disabled != nil {
		state.disabled[mediaUserID] = false
	}
}

func (g *MediaSessionGuard) beginCheck(session MediaSession) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	state := g.statuses[session.MediaServerID]
	if state == nil {
		// Only servers with a stored link reach this point, so the map is bounded.
		state = &mediaServerStatuses{}
		g.statuses[session.MediaServerID] = state
	}
	now := g.clock.Now()
	due := !now.Before(state.next)
	if !due && state.refuses(session) && !state.answersFor(session) {
		// Another replica may have signed in someone whom this answer predates.
		// Each sign-in causes one extra request, then the retry interval applies.
		due = session.AuthenticatedAt.After(state.attemptedFor) ||
			!now.Before(state.attempted.Add(mediaSessionRetryInterval))
	}
	if state.checking || !due {
		return false
	}
	if session.AuthenticatedAt.After(state.attemptedFor) {
		state.attemptedFor = session.AuthenticatedAt
	}
	state.checking, state.attempted = true, now
	return true
}

func (g *MediaSessionGuard) refresh(ctx context.Context, serverID string) {
	// The answer serves every session, so a client that leaves must not cancel it.
	callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mediaSessionCheckTimeout)
	defer cancel()
	disabled, err := g.servers.MediaUserStatuses(callCtx, serverID)
	g.mu.Lock()
	defer g.mu.Unlock()
	state := g.statuses[serverID]
	state.checking = false
	if err != nil || len(disabled) == 0 {
		// Keep the last answer. A server always has at least one user, so an empty
		// list is not an answer either.
		state.next = g.clock.Now().Add(mediaSessionRetryInterval)
		return
	}
	state.disabled, state.asked = disabled, state.attempted
	state.next = g.clock.Now().Add(MediaSessionRecheckInterval)
}

func (g *MediaSessionGuard) refused(session MediaSession) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	state := g.statuses[session.MediaServerID]
	return state != nil && state.refuses(session) && state.answersFor(session)
}

func (s *mediaServerStatuses) refuses(session MediaSession) bool {
	if s.disabled == nil {
		return false
	}
	disabled, known := s.disabled[session.MediaUserID]
	return disabled || !known
}

// answersFor reports whether the answer is certainly newer than the sign-in. An
// older one says nothing about a user who was created or enabled since.
func (s *mediaServerStatuses) answersFor(session MediaSession) bool {
	return !s.asked.Before(session.AuthenticatedAt.Add(mediaSessionClockSkew))
}
