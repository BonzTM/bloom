package db

import (
	"context"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
)

// RecordSkippedLook stores a look that could not read the job. between runs between its two
// statements, where another process can store a look.
func RecordSkippedLook(ctx context.Context, store DownloadStore, clientID string, mark core.DownloadMark, look core.DownloadLook, between func()) error {
	inner, ok := store.(*downloads)
	if !ok {
		return fmt.Errorf("%T is no store of this package", store)
	}
	return inner.recordSkipped(ctx, clientID, mark, look, between)
}
