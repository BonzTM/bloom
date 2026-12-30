package core

import (
	"context"
	"fmt"
	"log/slog"
)

// MediaUserStatusRecorder stores what a media server said about its users. An
// answer that was asked for before Bloom last changed a user there is discarded.
type MediaUserStatusRecorder interface {
	MediaSignInEpoch(ctx context.Context, mediaServerID string) (int64, error)
	RecordMediaUserStatuses(ctx context.Context, answer MediaUserStatusAnswer) error
}

// MediaStatusKeeper reads user states from a media server and records them, so
// that rules about accounts can rely on them when nobody asks the server.
type MediaStatusKeeper struct {
	servers MediaServerStatusReader
	records MediaUserStatusRecorder
	clock   Clock
	logger  *slog.Logger
}

var _ MediaServerStatusReader = (*MediaStatusKeeper)(nil)

// NewMediaStatusKeeper validates dependencies.
func NewMediaStatusKeeper(
	servers MediaServerStatusReader, records MediaUserStatusRecorder, clock Clock, logger *slog.Logger,
) (*MediaStatusKeeper, error) {
	if servers == nil || records == nil || clock == nil || logger == nil {
		return nil, fmt.Errorf("media status keeper: %w", ErrInvalidArgument)
	}
	return &MediaStatusKeeper{servers: servers, records: records, clock: clock, logger: logger}, nil
}

// MediaUserStatuses returns the server's answer. The answer stands when it could
// not be recorded: the next one is recorded instead.
func (k *MediaStatusKeeper) MediaUserStatuses(ctx context.Context, mediaServerID string) (map[string]bool, error) {
	epoch, err := k.records.MediaSignInEpoch(ctx, mediaServerID)
	if err != nil {
		return nil, fmt.Errorf("read sign-in epoch: %w", err)
	}
	asked := k.clock.Now()
	disabled, err := k.servers.MediaUserStatuses(ctx, mediaServerID)
	if err != nil {
		return nil, err
	}
	// A server always has at least one user, so an empty list is no answer.
	if len(disabled) == 0 {
		return disabled, nil
	}
	err = k.records.RecordMediaUserStatuses(ctx, MediaUserStatusAnswer{
		MediaServerID: mediaServerID, Epoch: epoch, AskedAt: asked, Disabled: disabled,
	})
	if err != nil {
		k.logger.WarnContext(ctx, "record media user states failed", "media_server_id", mediaServerID, "error", err)
	}
	return disabled, nil
}
