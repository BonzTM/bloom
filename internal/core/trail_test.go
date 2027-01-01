package core_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// Spec 0006, OP-1: an older request shows the times that it has, and nothing invented.
func TestKnownStepsComeFromTheRequest(t *testing.T) {
	t.Parallel()
	hour := func(n int) *time.Time { return new(time.Date(2027, 1, 1, n, 0, 0, 0, time.UTC)) }
	for name, test := range map[string]struct {
		request core.MediaRequest
		want    string
	}{
		"pending":      {core.MediaRequest{Status: core.RequestPending}, "requested 1"},
		"approved":     {core.MediaRequest{Status: core.RequestApproved, DecidedAt: hour(2)}, "requested 1, approved 2"},
		"processing":   {core.MediaRequest{Status: core.RequestProcessing, DecidedAt: hour(2), DownloadManagerItemID: "9"}, "requested 1, approved 2, sent 5"},
		"available":    {core.MediaRequest{Status: core.RequestAvailable, DecidedAt: hour(2), DownloadManagerItemID: "9"}, "requested 1, approved 2, sent ?, available 5"},
		"not sent":     {core.MediaRequest{Status: core.RequestFailed, DecidedAt: hour(2)}, "requested 1, approved 2, send_failed 5"},
		"failed later": {core.MediaRequest{Status: core.RequestFailed, DecidedAt: hour(2), DownloadManagerItemID: "9"}, "requested 1, approved 2, sent ?, failed 5"},
		"cancelled":    {core.MediaRequest{Status: core.RequestCancelled, CancelledAt: hour(3)}, "requested 1, cancelled 3"},
		"declined":     {core.MediaRequest{Status: core.RequestDeclined, DecidedAt: hour(3)}, "requested 1, declined 3"},
		"closed":       {core.MediaRequest{Status: core.RequestDeclined, DecidedAt: hour(3), DownloadManagerItemID: "9"}, "requested 1, approved ?, sent ?, closed 3"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test.request.CreatedAt, test.request.UpdatedAt = *hour(1), *hour(5)
			steps := core.KnownRequestSteps(test.request)
			lines := make([]string, 0, len(steps))
			for _, step := range steps {
				moment := "?"
				if step.At != nil {
					moment = strconv.Itoa(step.At.Hour())
				}
				lines = append(lines, string(step.Name)+" "+moment)
			}
			if got := strings.Join(lines, ", "); got != test.want {
				t.Errorf("steps = %s, want %s", got, test.want)
			}
		})
	}
}
