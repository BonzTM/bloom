package downloadmanager

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// silentAdapter takes the call and never answers.
type silentAdapter struct{ serviceAdapter }

func (*silentAdapter) MovieRatings(ctx context.Context, _ string) (core.TitleRatings, bool, error) {
	<-ctx.Done()
	return core.TitleRatings{}, false, &core.DownloadManagerError{Kind: core.DownloadManagerUnavailable, Err: ctx.Err()}
}

// Spec 0002, AC-3: the page of a title has other sources for its scores.
func TestOwnedTitleRatingsGivesUpOnAManagerThatHangs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service := ratingsService(t, core.DownloadManagerKindRadarr, &silentAdapter{})
		asked := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if _, err := service.OwnedTitleRatings(ctx, ratedMovie); err == nil {
			t.Error("a manager without an answer gave scores")
		}
		if took := time.Since(asked); took > 2*time.Second || ctx.Err() != nil {
			t.Errorf("gave up after %s, want %s and time for the next source", took, 2*time.Second)
		}
	})
}
