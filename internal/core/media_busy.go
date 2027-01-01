package core

import (
	"context"
	"errors"
	"time"
)

const (
	// MediaCallLimit bounds one call to a media server, and one lookup of its key.
	MediaCallLimit = 5 * time.Second
	// BackgroundSlotWait bounds how long background work waits for a free place.
	BackgroundSlotWait = 10 * time.Second
	// MaxBackgroundMediaCall is the longest time that one call of background work
	// takes: the lookup of the key, the wait for a place, and the call. A lease must
	// cover it.
	MaxBackgroundMediaCall = 2*MediaCallLimit + BackgroundSlotWait

	// mediaBusyPause is how long background work waits before it asks again.
	mediaBusyPause = 5 * time.Second
	// maxMediaBusyAttempts bounds the calls. Each one waits for a place itself, so
	// the work gives up after about three minutes.
	maxMediaBusyAttempts = 12
)

// MediaServerBusy reports that Bloom was at its own limit of calls to a media
// server. It says nothing about the server.
func MediaServerBusy(err error) bool {
	mediaErr, ok := errors.AsType[*MediaServerError](err)
	return ok && mediaErr.Kind == MediaServerSaturated
}

// notAskedError marks a failure without a change to its text.
type notAskedError struct{ error }

func (e notAskedError) Unwrap() error { return e.error }

// NotAsked marks a failure from before a media server was asked: Bloom had no place
// for the call, was stopped while it waited, or could not read its own settings.
func NotAsked(err error) error {
	if err == nil {
		return nil
	}
	return notAskedError{err}
}

// WasNotAsked reports such a failure. It is no attempt at the media server.
func WasNotAsked(err error) bool {
	_, marked := errors.AsType[notAskedError](err)
	return marked || MediaServerBusy(err)
}

// MediaBusyRetry repeats a call of background work while Bloom is at its limit.
type MediaBusyRetry struct {
	// Wait pauses until the time passed or ctx ends.
	Wait func(ctx context.Context, pause time.Duration) error
	// Renew keeps the work owned before the next call.
	Renew func(ctx context.Context) error
}

// Do returns the first answer that is not "busy", or the last one.
func (r MediaBusyRetry) Do(ctx context.Context, call func(context.Context) error) error {
	for attempt := 1; ; attempt++ {
		err := call(ctx)
		if !MediaServerBusy(err) || attempt == maxMediaBusyAttempts {
			return err
		}
		if waitErr := r.Wait(ctx, mediaBusyPause); waitErr != nil {
			return errors.Join(err, waitErr)
		}
		if renewErr := r.Renew(ctx); renewErr != nil {
			return renewErr
		}
	}
}
