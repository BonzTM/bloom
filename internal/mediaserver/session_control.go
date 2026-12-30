package mediaserver

import (
	"context"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
)

// StopSession ends one live playback through its registered adapter.
func (s *Service) StopSession(ctx context.Context, id string, target core.PlaybackSessionTarget) error {
	return s.controlSession(ctx, id, "stop_session",
		func(ctx context.Context, controller core.PlaybackSessionController) error {
			return controller.StopSession(ctx, target)
		})
}

// MessageSession shows text on one live session's device.
func (s *Service) MessageSession(
	ctx context.Context, id string, target core.PlaybackSessionTarget, text string,
) error {
	return s.controlSession(ctx, id, "message_session",
		func(ctx context.Context, controller core.PlaybackSessionController) error {
			return controller.MessageSession(ctx, target, text)
		})
}

func (s *Service) controlSession(
	ctx context.Context, id, operation string,
	send func(context.Context, core.PlaybackSessionController) error,
) error {
	call, err := s.adapter(ctx, id, operation)
	if err != nil {
		return err
	}
	defer call.release()
	controller, ok := call.entry.adapter.(core.PlaybackSessionController)
	if !ok || !call.entry.adapter.Capabilities().ControlSessions {
		return core.ErrPlaybackSessionNotControllable
	}
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	if err := send(callCtx, controller); err != nil {
		return fmt.Errorf("control media server session: %w", err)
	}
	return nil
}
