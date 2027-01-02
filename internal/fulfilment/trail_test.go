package fulfilment

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// Spec 0006, OP-1: the step that failed names the connection that failed, and no other.
func TestFailureNamesItsConnection(t *testing.T) {
	manager := func(kind core.DownloadManagerErrorKind, cause error) error {
		return fmt.Errorf("add title: %w", &core.DownloadManagerError{Kind: kind, Err: cause})
	}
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
			check: true, err: &core.ConnectionError{Connection: testHome, Err: &core.MediaServerError{Kind: core.MediaServerUnauthorized}},
			failure: core.TrailUnauthorized, connection: &testHome,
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

var testHome = core.Connection{Kind: core.ConnectionMediaServer, ID: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", Name: "Home"}

func describeSeen(steps []core.TrailStep) []string {
	lines := make([]string, 0, len(steps))
	for _, step := range steps {
		line := string(step.Name)
		if step.Failure != "" {
			line += " " + string(step.Failure)
		}
		if step.Connection != nil {
			line += " at " + step.Connection.Name
		}
		lines = append(lines, line)
	}
	return lines
}

// Spec 0006, OP-1: a title that waits says what it waits for.
func TestCheckRecordsWhatATitleWaitsFor(t *testing.T) {
	away := &core.DownloadManagerError{Kind: core.DownloadManagerUnavailable, Retryable: true}
	deleted := &core.DownloadManagerError{Kind: core.DownloadManagerNotFound}
	empty := core.DownloadQueue{Complete: true}
	for name, test := range map[string]struct {
		queue                        core.DownloadQueue
		queueErr, filesErr, checkErr error
		files                        bool
		loads                        string // "yes", or "broken" without an answer.
		want                         []string
	}{
		"no download":                       {queue: empty, want: []string{"no_download at Films"}},
		"Bloom loads it itself":             {queue: empty, loads: "yes"},
		"own downloads cannot be read":      {queue: empty, loads: "broken"},
		"imported, not in the library":      {queue: empty, files: true},
		"queue changed while Bloom read it": {},
		"manager away":                      {queueErr: away, want: []string{"check_failed unreachable at Films"}},
		"manager goes away after its queue": {queue: empty, filesErr: away, want: []string{"check_failed unreachable at Films"}},
		"title deleted at the manager":      {queue: empty, filesErr: deleted, want: []string{"check_failed not_found at Films"}},
		"media server away": {
			checkErr: &core.ConnectionError{Connection: testHome, Err: &core.MediaServerError{Kind: core.MediaServerUnavailable, Retryable: true}},
			want:     []string{"check_failed unreachable at Home"},
		},
		"database of Bloom away": {checkErr: errors.New("database is locked")},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newManagerFixture(t)
			fixture.requests = processingRequests(1)
			fixture.queue, fixture.queueErr, fixture.filesErr = test.queue, test.queueErr, test.filesErr
			fixture.files, fixture.progressErr = map[string]bool{"82": test.files}, test.checkErr
			fixture.loads = test.loads
			_, err := fixture.manager(t).pollAvailability(t.Context())
			if asked := fixture.askedOwn; asked != nil && (asked.ProviderID != fixture.requests[0].ProviderID || asked.Kind != fixture.requests[0].Kind || asked.Provider != core.MetadataProviderTMDB) {
				t.Errorf("asked about %+v", asked)
			}
			if failed := errors.Join(test.queueErr, test.filesErr, test.checkErr) != nil; (err != nil) != failed {
				t.Errorf("error = %v", err)
			}
			if got := describeSeen(fixture.seen[fixture.requests[0].ID]); !slices.Equal(got, test.want) {
				t.Errorf("recorded %q, want %q", got, test.want)
			}
			if fixture.requests[0].Status != core.RequestProcessing {
				t.Errorf("the request is %s", fixture.requests[0].Status)
			}
		})
	}
}

// A season has no download at first. Then some of its episodes arrive, and the rest waits
// for its broadcast. From then on "no download" is not true any more.
func TestNoDownloadEndsWhenEpisodesArrive(t *testing.T) {
	fixture := newManagerFixture(t)
	fixture.requests = processingRequests(1)
	id, empty := fixture.requests[0].ID, core.DownloadQueue{Complete: true}
	loading := core.DownloadQueue{Complete: true, Items: map[string]struct{}{"82": {}}}
	manager := fixture.manager(t)
	for step, pass := range []struct {
		queue       core.DownloadQueue
		files       bool
		seen, asked int
		then        time.Duration
	}{
		{queue: empty, seen: 1, asked: 1, then: time.Minute},
		{queue: empty, seen: 1, asked: 1, then: fileQuestionEvery}, // Nothing new is known, so the time stays.
		{queue: empty, seen: 2, asked: 2, then: time.Minute},
		{queue: loading, seen: 2, asked: 2, then: time.Minute},
		{queue: empty, files: true, seen: 2, asked: 3, then: fileQuestionEvery},
		{queue: empty, files: true, seen: 2, asked: 4},
	} {
		fixture.queue, fixture.files = pass.queue, map[string]bool{"82": pass.files}
		if _, err := manager.pollAvailability(t.Context()); err != nil {
			t.Fatal(err)
		}
		if len(fixture.seen[id]) != pass.seen || len(fixture.asked) != pass.asked {
			t.Errorf("pass %d: seen %d times and asked %d times, want %d and %d", step+1, len(fixture.seen[id]), len(fixture.asked), pass.seen, pass.asked)
		}
		fixture.clock.Advance(pass.then)
	}
}

// After a restart, 25 titles without a download are new to Bloom. It reads the queue once
// in each pass, and asks about a few of them at a time until each had its turn. An hour
// later it begins again with the oldest answer.
func TestRestartAsksAboutAFewTitlesAtATime(t *testing.T) {
	fixture := newManagerFixture(t)
	for number := range 25 {
		request := processingRequests(1)[0]
		request.ID = fmt.Sprintf("00000000-0000-4000-8000-%012d", number)
		request.ProviderID, request.DownloadManagerItemID = strconv.Itoa(1000+number), strconv.Itoa(100+number)
		fixture.requests = append(fixture.requests, request)
	}
	fixture.queue = core.DownloadQueue{Complete: true}
	manager := fixture.managerWithBatchSize(t, 50)
	for pass, want := range []struct {
		asked, titles int
		then          time.Duration
	}{
		{asked: 10, titles: 10, then: time.Minute},
		{asked: 20, titles: 20, then: time.Minute},
		{asked: 25, titles: 25, then: time.Minute},
		{asked: 25, titles: 25, then: fileQuestionEvery},
		{asked: 35, titles: 25, then: time.Minute},
		{asked: 45, titles: 25, then: time.Minute},
		{asked: 50, titles: 25},
	} {
		if _, err := manager.pollAvailability(t.Context()); err != nil {
			t.Fatal(err)
		}
		if fixture.queueReads != pass+1 || len(fixture.asked) != want.asked || len(fixture.seen) != want.titles {
			t.Errorf("after pass %d: %d reads, %d questions, %d titles with a step, want %+v", pass+1, fixture.queueReads, len(fixture.asked), len(fixture.seen), want)
		}
		fixture.clock.Advance(want.then)
	}
	// Each title had two turns, in the same order.
	if !slices.Equal(fixture.asked[:25], fixture.asked[25:]) {
		t.Errorf("asked in the order %q", fixture.asked)
	}
}
