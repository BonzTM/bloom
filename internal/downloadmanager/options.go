package downloadmanager

import (
	"context"
	"errors"
	"fmt"

	"github.com/BonzTM/bloom/internal/core"
)

var (
	errUnknownOption   = errors.New("no option has the stored name or identifier")
	errAmbiguousOption = errors.New("the stored value is the name of one option and the identifier of another")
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

// optionID finds the one option that a stored value means, by its name or its
// identifier. A value that fits no option or two options is refused, because a
// guess could send a title with the wrong quality.
func optionID(choices []core.DownloadManagerOption, stored, operation string) (string, error) {
	found := ""
	for _, choice := range choices {
		if choice.Name != stored && choice.ID != stored {
			continue
		}
		if found != "" && found != choice.ID {
			return "", &core.DownloadManagerError{Kind: core.DownloadManagerMalformed, Operation: operation, Err: errAmbiguousOption}
		}
		found = choice.ID
	}
	if found == "" {
		return "", &core.DownloadManagerError{Kind: core.DownloadManagerNotFound, Operation: operation, Err: errUnknownOption}
	}
	return found, nil
}
