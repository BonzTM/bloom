package mediaserver

import (
	"context"
	"fmt"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// signInSlotWait lets a person wait briefly behind catalog and image calls
// instead of being turned away at once.
const signInSlotWait = time.Second

// AuthenticateUser asks one registered server to confirm a user's password.
func (s *Service) AuthenticateUser(ctx context.Context, id, username, password string) (core.MediaUser, error) {
	call, err := s.adapterWithin(ctx, id, "verify_password", signInSlotWait)
	if err != nil {
		return core.MediaUser{}, err
	}
	defer call.release()
	verifier, ok := call.entry.adapter.(core.MediaUserPasswordVerifier)
	if !ok {
		return core.MediaUser{}, fmt.Errorf("media-server sign-in: capability unavailable: %w", core.ErrNotFound)
	}
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	return verifier.VerifyUserPassword(callCtx, username, password)
}

// MediaUserStatuses reads which users of one registered server are disabled.
func (s *Service) MediaUserStatuses(ctx context.Context, id string) (map[string]bool, error) {
	call, err := s.adapter(ctx, id, "user_statuses")
	if err != nil {
		return nil, err
	}
	defer call.release()
	reader, ok := call.entry.adapter.(core.MediaUserStatusReader)
	if !ok {
		return nil, fmt.Errorf("media user statuses: capability unavailable: %w", core.ErrNotFound)
	}
	callCtx, cancel := dependencyContext(ctx)
	defer cancel()
	return reader.MediaUserStatuses(callCtx)
}
