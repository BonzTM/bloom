package downloadmanager

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

type optionsAdapter struct {
	serviceAdapter
	added    []core.DownloadOptions
	probeErr error
}

func (a *optionsAdapter) Probe(context.Context) (core.DownloadManagerInfo, error) {
	return core.DownloadManagerInfo{Options: core.DownloadManagerOptions{
		QualityProfiles: []core.DownloadManagerOption{{ID: "1", Name: "Any"}, {ID: "6", Name: "HD - 720p/1080p"}, {ID: "9", Name: "4"}, {ID: "12", Name: "6"}},
		RootFolders:     []core.DownloadManagerOption{{ID: "/tv", Name: "/tv"}},
		Tags:            []core.DownloadManagerOption{{ID: "2", Name: "bloom"}, {ID: "3", Name: "kids"}},
	}}, a.probeErr
}

func (a *optionsAdapter) Add(_ context.Context, _ core.DownloadTitle, options core.DownloadOptions) (string, error) {
	a.added = append(a.added, options)
	return "77", nil
}

func addWithOptions(t *testing.T, adapter *optionsAdapter, options core.DownloadOptions) error {
	t.Helper()
	service := &Service{
		reader: &serviceStore{record: core.DownloadManagerRecord{
			DownloadManager: core.DownloadManager{ID: "manager", Kind: core.DownloadManagerKindSonarr},
		}},
		cache: map[string]core.DownloadManagerAdapter{"manager": adapter},
	}
	_, err := service.Add(t.Context(), "manager", core.DownloadTitle{Kind: core.MediaKindSeries}, options)
	return err
}

// The settings page stores the names that it shows, and a manager takes IDs.
func TestAddSendsIDsForStoredOptions(t *testing.T) {
	for name, test := range map[string]struct {
		quality string
		tags    []string
		want    string
		wantTag []string
	}{
		"names":                        {quality: "HD - 720p/1080p", tags: []string{"kids", "bloom"}, want: "6", wantTag: []string{"3", "2"}},
		"IDs":                          {quality: "1", tags: []string{"3"}, want: "1", wantTag: []string{"3"}},
		"a name that looks like an ID": {quality: "4", want: "9"},
	} {
		t.Run(name, func(t *testing.T) {
			adapter := &optionsAdapter{}
			err := addWithOptions(t, adapter, core.DownloadOptions{QualityProfile: test.quality, RootFolder: "/tv", Tags: test.tags})
			if err != nil || len(adapter.added) != 1 {
				t.Fatalf("Add = %v; calls %d", err, len(adapter.added))
			}
			got := adapter.added[0]
			if got.QualityProfile != test.want || got.RootFolder != "/tv" || !slices.Equal(got.Tags, test.wantTag) {
				t.Fatalf("options = %+v, want quality %s tags %v", got, test.want, test.wantTag)
			}
		})
	}
}

// A wrong quality or tag is worse than a failed request, so Bloom never guesses.
func TestAddRefusesOptionItCannotIdentify(t *testing.T) {
	for name, test := range map[string]struct {
		options core.DownloadOptions
		want    core.DownloadManagerErrorKind
	}{
		"quality profile is gone":            {core.DownloadOptions{QualityProfile: "Gone", RootFolder: "/tv"}, core.DownloadManagerNotFound},
		"number is neither an ID nor a name": {core.DownloadOptions{QualityProfile: "42", RootFolder: "/tv"}, core.DownloadManagerNotFound},
		"tag is gone":                        {core.DownloadOptions{QualityProfile: "Any", RootFolder: "/tv", Tags: []string{"gone"}}, core.DownloadManagerNotFound},
		"ID of one and name of another":      {core.DownloadOptions{QualityProfile: "6", RootFolder: "/tv"}, core.DownloadManagerMalformed},
	} {
		t.Run(name, func(t *testing.T) {
			adapter := &optionsAdapter{}
			err := addWithOptions(t, adapter, test.options)
			managerErr, ok := errors.AsType[*core.DownloadManagerError](err)
			if !ok || managerErr.Kind != test.want || managerErr.Retryable || len(adapter.added) != 0 {
				t.Fatalf("Add = %v; calls %d", err, len(adapter.added))
			}
		})
	}
}

func TestAddReportsFailedOptionLookup(t *testing.T) {
	down := &core.DownloadManagerError{Kind: core.DownloadManagerUnavailable, Retryable: true}
	adapter := &optionsAdapter{probeErr: down}
	err := addWithOptions(t, adapter, core.DownloadOptions{QualityProfile: "Any", RootFolder: "/tv"})
	if !errors.Is(err, down) || len(adapter.added) != 0 {
		t.Fatalf("Add = %v; calls %d", err, len(adapter.added))
	}
}
