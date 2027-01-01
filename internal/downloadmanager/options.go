package downloadmanager

import (
	"context"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
)

// resolveOptions turns the stored choices of a profile into the identifiers
// that the manager takes. The settings page stores the names it shows, and an
// API client can store identifiers.
func resolveOptions(
	ctx context.Context, adapter core.DownloadManagerAdapter, options core.DownloadOptions,
) (core.DownloadOptions, error) {
	info, err := adapter.Probe(ctx)
	if err != nil {
		return core.DownloadOptions{}, fmt.Errorf("read download manager options: %w", err)
	}
	options.QualityProfile, err = optionID(info.Options.QualityProfiles, options.QualityProfile, "quality_profile")
	if err != nil {
		return core.DownloadOptions{}, err
	}
	tags := make([]string, 0, len(options.Tags))
	for _, tag := range options.Tags {
		id, tagErr := optionID(info.Options.Tags, tag, "tag")
		if tagErr != nil {
			return core.DownloadOptions{}, tagErr
		}
		tags = append(tags, id)
	}
	options.Tags = tags
	return options, nil
}

// optionID looks for the name first, because a name can look like an
// identifier. The manager itself judges an identifier that it did not list.
func optionID(choices []core.DownloadManagerOption, stored, operation string) (string, error) {
	for _, choice := range choices {
		if choice.Name == stored {
			return choice.ID, nil
		}
	}
	if _, err := core.ParseDownloadOptionID(stored); err != nil {
		return "", &core.DownloadManagerError{Kind: core.DownloadManagerNotFound, Operation: operation, Err: err}
	}
	return stored, nil
}
