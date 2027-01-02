package fulfilment

import (
	"fmt"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

// Spec 0006, OP-1: the step that failed names the connection that failed, and no other.
func TestFailureNamesItsConnection(t *testing.T) {
	manager := func(kind core.DownloadManagerErrorKind, cause error) error {
		return fmt.Errorf("add title: %w", &core.DownloadManagerError{Kind: kind, Err: cause})
	}
	home := core.Connection{Kind: core.ConnectionMediaServer, ID: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", Name: "Home"}
	for name, test := range map[string]struct {
		err     error
		check   bool
		failure core.TrailFailure
		unnamed bool
		// connection is another one than the manager.
		connection *core.Connection
	}{
		"manager away":              {err: manager(core.DownloadManagerUnavailable, nil), failure: core.TrailUnreachable},
		"manager refuses the title": {err: manager(core.DownloadManagerMalformed, core.ErrDownloadRefused), failure: core.TrailRefused},
		"manager rejects the key":   {err: manager(core.DownloadManagerUnauthorized, nil), failure: core.TrailUnauthorized},
		"manager lost the title":    {check: true, err: core.ErrDownloadItemMissing, failure: core.TrailNotFound},
		"check at a broken manager": {check: true, err: manager(core.DownloadManagerMalformed, nil), failure: core.TrailMalformed},
		"check at a media server": {
			check: true, err: &core.ConnectionError{Connection: home, Err: &core.MediaServerError{Kind: core.MediaServerUnauthorized}},
			failure: core.TrailUnauthorized, connection: &home,
		},
		"manager is no longer stored": {check: true, err: core.ErrNotFound, failure: core.TrailInternal, unnamed: true},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newManagerFixture(t)
			fixture.addErrors = []error{test.err}
			if test.check {
				fixture.requests, fixture.progressErr = processingRequests(1), test.err
			}
			if _, err := fixture.manager(t).runOnce(t.Context()); err == nil {
				t.Fatal("the failure is not reported")
			}
			if len(fixture.events) != 1 || fixture.events[0].Failure != test.failure {
				t.Fatalf("events = %+v, want one with %s", fixture.events, test.failure)
			}
			got, want := fixture.events[0].Connection, core.Connection{
				Kind: core.ConnectionDownloadManager, ID: fixture.requests[0].DownloadManagerID, Name: "Films",
			}
			if test.connection != nil {
				want = *test.connection
			}
			if test.unnamed != (got == nil) || got != nil && *got != want {
				t.Errorf("connection = %+v, want %+v unless unnamed", got, want)
			}
		})
	}
}
