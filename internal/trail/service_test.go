package trail_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/trail"
)

const (
	viewerID  = "11111111-1111-4111-8111-111111111111"
	requestID = "22222222-2222-4222-8222-222222222222"
)

var (
	start   = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	film    = core.TrailTitle{Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: "603"}
	manager = &core.Connection{Kind: core.ConnectionDownloadManager, ID: viewerID, Name: "Films"}
)

type fakeRecord struct {
	steps []core.TrailStep
	err   error
}

func (f fakeRecord) RecordedSteps(context.Context, []string) (map[string][]core.TrailStep, error) {
	return map[string][]core.TrailStep{requestID: f.steps}, f.err
}

type fakeSource struct {
	items []core.TrailItem
	err   error
}

func (f fakeSource) TrailItems(_ context.Context, _ core.TrailViewer, _ core.TrailTitle, limit int) ([]core.TrailItem, error) {
	return f.items[:min(limit, len(f.items))], f.err
}

func at(hour int) *time.Time {
	moment := start.Add(time.Duration(hour) * time.Hour)
	return &moment
}

func step(name core.TrailStepName, moment *time.Time) core.TrailStep {
	return core.TrailStep{Name: name, At: moment}
}

func service(t *testing.T, record fakeRecord, sources ...core.TrailSource) *trail.Service {
	t.Helper()
	result, err := trail.NewService(record)
	if err != nil {
		t.Fatal(err)
	}
	result.Join(sources)
	return result
}

func describe(steps []core.TrailStep) string {
	lines := make([]string, 0, len(steps))
	for _, step := range steps {
		moment := "not recorded"
		if step.At != nil {
			moment = fmt.Sprintf("%dh", int(step.At.Sub(start).Hours()))
		}
		line := string(step.Name) + " " + moment
		if step.Failure != "" {
			line += " " + string(step.Failure)
		}
		if step.Connection != nil {
			line += " at " + step.Connection.Name
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, ", ")
}

// Spec 0006, OP-1: each step has its time, and a step of an older request without
// one is there and has none.
func TestReadJoinsRecordedAndKnownSteps(t *testing.T) {
	t.Parallel()
	failed := core.TrailStep{Name: core.StepSendFailed, At: at(2), Failure: core.TrailUnreachable, Connection: manager}
	for name, test := range map[string]struct {
		recorded, known []core.TrailStep
		want            string
	}{
		"all recorded": {
			recorded: []core.TrailStep{step(core.StepApproved, at(0)), step(core.StepRequested, at(0)), failed},
			known:    []core.TrailStep{step(core.StepRequested, at(0)), step(core.StepApproved, at(0)), step(core.StepSendFailed, at(2))},
			want:     "requested 0h, approved 0h, send_failed 2h unreachable at Films",
		},
		"nothing recorded": {
			known: []core.TrailStep{step(core.StepRequested, at(0)), step(core.StepApproved, at(1)), step(core.StepSent, nil), step(core.StepAvailable, at(9))},
			want:  "requested 0h, approved 1h, sent not recorded, available 9h",
		},
		"two steps without a time": {
			known: []core.TrailStep{step(core.StepRequested, at(0)), step(core.StepApproved, nil), step(core.StepSent, nil), step(core.StepClosed, at(9))},
			want:  "requested 0h, approved not recorded, sent not recorded, closed 9h",
		},
		"an earlier attempt is not the one without a time": {
			recorded: []core.TrailStep{step(core.StepSent, at(2)), {Name: core.StepFailed, At: at(3), Failure: core.TrailNotFound}},
			known:    []core.TrailStep{step(core.StepRequested, at(0)), step(core.StepApproved, at(4)), step(core.StepSent, nil), step(core.StepAvailable, at(9))},
			want:     "requested 0h, sent 2h, failed 3h not_found, approved 4h, sent not recorded, available 9h",
		},
		"the recorded time replaces not recorded": {
			recorded: []core.TrailStep{step(core.StepSent, at(5))},
			known:    []core.TrailStep{step(core.StepRequested, at(0)), step(core.StepApproved, at(4)), step(core.StepSent, nil), step(core.StepAvailable, at(9))},
			want:     "requested 0h, approved 4h, sent 5h, available 9h",
		},
		"closed before it was sent": {
			recorded: []core.TrailStep{step(core.StepRequested, at(0)), step(core.StepApproved, at(1)), step(core.StepClosed, at(2))},
			known:    []core.TrailStep{step(core.StepRequested, at(0)), step(core.StepDeclined, at(2))},
			want:     "requested 0h, approved 1h, closed 2h",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			source := fakeSource{items: []core.TrailItem{{RequestID: requestID, Steps: test.known}}}
			got, err := service(t, fakeRecord{steps: test.recorded}, source).Read(
				t.Context(), core.TrailViewer{AccountID: viewerID, Approver: true}, film)
			if err != nil {
				t.Fatal(err)
			}
			if steps := describe(got.Items[0].Steps); steps != test.want {
				t.Errorf("steps = %s\nwant    %s", steps, test.want)
			}
		})
	}
}

// Spec 0006, OP-2: names are for approvers.
func TestReadHidesNamesFromMembers(t *testing.T) {
	t.Parallel()
	record := fakeRecord{steps: []core.TrailStep{{Name: core.StepSendFailed, At: at(2), Failure: core.TrailRefused, Connection: manager}}}
	for approver, want := range map[bool]string{
		true: "ada: send_failed 2h refused at Films", false: ": send_failed 2h refused",
	} {
		source := fakeSource{items: []core.TrailItem{{RequestID: requestID, Requester: "ada"}}}
		got, err := service(t, record, source).Read(t.Context(), core.TrailViewer{AccountID: viewerID, Approver: approver}, film)
		if err != nil {
			t.Fatal(err)
		}
		if item := got.Items[0].Requester + ": " + describe(got.Items[0].Steps); item != want {
			t.Errorf("approver %t sees %q, want %q", approver, item, want)
		}
	}
}

func TestReadBoundsItems(t *testing.T) {
	t.Parallel()
	for count, truncated := range map[int]bool{trail.MaxItems: false, trail.MaxItems + 1: true} {
		got, err := service(t, fakeRecord{}, fakeSource{items: make([]core.TrailItem, count)}).Read(
			t.Context(), core.TrailViewer{AccountID: viewerID}, film)
		if err != nil || len(got.Items) != trail.MaxItems || got.Truncated != truncated {
			t.Errorf("%d items: got %d, truncated %t, %v", count, len(got.Items), got.Truncated, err)
		}
	}
}

func TestReadRefuses(t *testing.T) {
	t.Parallel()
	broken := errors.New("database is away")
	one := fakeSource{items: []core.TrailItem{{RequestID: requestID}}}
	viewer := core.TrailViewer{AccountID: viewerID}
	for name, test := range map[string]struct {
		record fakeRecord
		source fakeSource
		viewer core.TrailViewer
		title  core.TrailTitle
		want   error
	}{
		"no item":            {viewer: viewer, title: film, want: core.ErrNotFound},
		"an unknown kind":    {source: one, viewer: viewer, title: core.TrailTitle{Kind: "book", Provider: film.Provider, ProviderID: "603"}, want: core.ErrNotFound},
		"a wrong identifier": {source: one, viewer: viewer, title: core.TrailTitle{Kind: film.Kind, Provider: film.Provider, ProviderID: "0x"}, want: core.ErrNotFound},
		"a broken source":    {source: fakeSource{err: broken}, viewer: viewer, title: film, want: broken},
		"a broken record":    {record: fakeRecord{err: broken}, source: one, viewer: viewer, title: film, want: broken},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := service(t, test.record, test.source).Read(t.Context(), test.viewer, test.title); !errors.Is(err, test.want) {
				t.Errorf("error = %v, want %v", err, test.want)
			}
		})
	}
}
