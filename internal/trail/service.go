// Package trail joins what each module knows about a title with the steps that the
// platform recorded.
package trail

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

// MaxItems bounds the items that each module adds to one trail, and the downloads in it.
const MaxItems = 50

// Trail is what one person sees of a title.
type Trail struct {
	Items []core.TrailItem
	// Truncated reports that there are older items than these.
	Truncated bool
	// Downloads are what Bloom sent for the title itself, newest first.
	Downloads []core.TrailDownload
	// OlderDownloads reports that there are older ones than these.
	OlderDownloads bool
}

// Service reads trails. Each module of Bloom can be a source of items.
type Service struct {
	recorded  core.TrailReader
	sources   []core.TrailSource
	downloads core.TrailDownloads
}

// NewService creates a service without sources.
func NewService(recorded core.TrailReader) (*Service, error) {
	if recorded == nil {
		return nil, errors.New("trail service: a reader of recorded steps is required")
	}
	return &Service{recorded: recorded}, nil
}

// Join sets the modules that have items, and the downloads, which can be nil. Call it before the
// first Read.
func (s *Service) Join(sources []core.TrailSource, downloads core.TrailDownloads) {
	s.sources, s.downloads = sources, downloads
}

// Read returns the trail of a title, newest item first. It returns core.ErrNotFound
// for a title without an item that the viewer may see, whether there are others or not.
func (s *Service) Read(ctx context.Context, viewer core.TrailViewer, title core.TrailTitle) (Trail, error) {
	if !core.ValidID(viewer.AccountID) || !title.Kind.Valid() || title.Provider != core.MetadataProviderTMDB ||
		core.ValidateProviderID(title.ProviderID) != nil {
		return Trail{}, core.ErrNotFound
	}
	var trail Trail
	for _, source := range s.sources {
		items, err := source.TrailItems(ctx, viewer, title, MaxItems+1)
		if err != nil {
			return Trail{}, fmt.Errorf("read trail items: %w", err)
		}
		if len(items) > MaxItems {
			items, trail.Truncated = items[:MaxItems], true
		}
		trail.Items = append(trail.Items, items...)
	}
	if len(trail.Items) == 0 && !viewer.Approver {
		return Trail{}, core.ErrNotFound // Downloads alone tell a member nothing, not even that there are some.
	}
	if err := s.addDownloads(ctx, &trail, viewer, title); err != nil {
		return Trail{}, err
	}
	if len(trail.Items)+len(trail.Downloads) == 0 {
		return Trail{}, core.ErrNotFound
	}
	if err := s.addRecorded(ctx, trail.Items); err != nil {
		return Trail{}, err
	}
	if !viewer.Approver {
		hideNames(trail.Items)
	}
	for index := range trail.Downloads {
		hideDownloadNames(&trail.Downloads[index], viewer)
	}
	return trail, nil
}

// addDownloads leaves out what has nothing of the seasons that a member asked for.
func (s *Service) addDownloads(ctx context.Context, trail *Trail, viewer core.TrailViewer, title core.TrailTitle) error {
	if s.downloads == nil {
		return nil
	}
	var seasons []int // An approver sees them all.
	if !viewer.Approver {
		seasons = seasonsOf(trail.Items)
	}
	var err error
	trail.Downloads, trail.OlderDownloads, err = s.downloads.TitleDownloads(ctx, title, seasons, MaxItems)
	if err != nil {
		return fmt.Errorf("read the downloads of a title: %w", err)
	}
	return nil
}

// seasonsOf is empty when one of the requests is for the whole title.
func seasonsOf(items []core.TrailItem) []int {
	var seasons []int
	for _, item := range items {
		if len(item.Seasons) == 0 {
			return nil
		}
		seasons = append(seasons, item.Seasons...)
	}
	return seasons
}

// hideDownloadNames leaves the steps, their times, and the kinds of failures. The IDs are names
// too: they lead to a download or a client on other pages.
func hideDownloadNames(download *core.TrailDownload, viewer core.TrailViewer) {
	if !viewer.Approver || !viewer.Downloads {
		download.ID, download.Release, download.Folder = "", "", ""
	}
	if viewer.Approver {
		return
	}
	for step := range download.Steps {
		download.Steps[step].Connection = nil
		switch download.Steps[step].Name {
		case core.StepDownloadRemovedWithFiles, core.StepDownloadRemovedToTrash:
			// Only one kind of client can do that.
			download.Steps[step].Name = core.StepDownloadRemoved
		default:
		}
	}
}

func (s *Service) addRecorded(ctx context.Context, items []core.TrailItem) error {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.RequestID)
	}
	recorded, err := s.recorded.RecordedSteps(ctx, ids)
	if err != nil {
		return fmt.Errorf("read recorded steps: %w", err)
	}
	for index := range items {
		items[index].Steps = merge(recorded[items[index].RequestID], items[index].Steps)
	}
	return nil
}

// hideNames leaves the steps, their times, and the kind of a failure. Who may not
// approve requests learns no name of a connection or of another person.
func hideNames(items []core.TrailItem) {
	for index := range items {
		items[index].Requester = ""
		for step := range items[index].Steps {
			items[index].Steps[step].Connection = nil
		}
	}
}

// placed is a step with the moment that puts it in order. A step without a time
// gets the one of the step that came after it.
type placed struct {
	core.TrailStep

	moment time.Time
}

// merge adds the steps that follow from a request itself and were not recorded: the
// request is older than the record, or an older version of Bloom changed it.
func merge(recorded, known []core.TrailStep) []core.TrailStep {
	steps := make([]placed, 0, len(recorded)+len(known))
	for _, step := range recorded {
		steps = append(steps, placed{step, *step.At})
	}
	for index, step := range known {
		// The neighbors with a time enclose a step without one.
		after, before := lastTime(known[:index]), firstTime(known[index:])
		if !isRecorded(recorded, step, after, before) {
			steps = append(steps, placed{step, before})
		}
	}
	slices.SortStableFunc(steps, func(a, b placed) int {
		return cmp.Or(a.moment.Compare(b.moment), cmp.Compare(a.Name.Order(), b.Name.Order()))
	})
	result := make([]core.TrailStep, 0, len(steps))
	for _, step := range steps {
		result = append(result, step.TrailStep)
	}
	return result
}

func isRecorded(recorded []core.TrailStep, step core.TrailStep, after, before time.Time) bool {
	return slices.ContainsFunc(recorded, func(other core.TrailStep) bool {
		// A request does not hold whether it was still pending when it was declined.
		closed := step.Name == core.StepDeclined && other.Name == core.StepClosed
		if other.Name != step.Name && !closed {
			return false
		}
		if step.At != nil {
			return other.At.Equal(*step.At)
		}
		return !other.At.Before(after) && !other.At.After(before)
	})
}

func firstTime(steps []core.TrailStep) time.Time {
	for _, step := range steps {
		if step.At != nil {
			return *step.At
		}
	}
	return time.Time{}
}

func lastTime(steps []core.TrailStep) time.Time {
	for _, step := range slices.Backward(steps) {
		if step.At != nil {
			return *step.At
		}
	}
	return time.Time{}
}
