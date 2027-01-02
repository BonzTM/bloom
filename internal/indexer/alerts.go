package indexer

import (
	"context"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	noAnswerAfter  = 30 * time.Minute
	siteFailsAfter = 24 * time.Hour
	alertPageSize  = 100
)

var _ core.AlertSource = (*Service)(nil)

// AlertKinds implements core.AlertSource.
func (*Service) AlertKinds() []core.AlertKind {
	return []core.AlertKind{core.AlertNoIndexerAnswers, core.AlertIndexerFails}
}

// AlertCauses reports each site that is on, and whether any of them works. Without such a
// site there is nothing to report, so an alert ends without a message.
func (s *Service) AlertCauses(ctx context.Context) ([]core.AlertCause, error) {
	sites, err := s.sitesInUse(ctx)
	if err != nil || len(sites) == 0 {
		return nil, err
	}
	all := core.AlertCause{
		Kind: core.AlertNoIndexerAnswers, Name: "All indexers", After: noAnswerAfter, Presence: core.AlertPresent,
	}
	causes := make([]core.AlertCause, 0, len(sites)+1)
	for _, site := range sites {
		cause := s.siteCause(site)
		if cause.Presence != core.AlertPresent {
			all.Presence = core.AlertAbsent
		}
		all.Held = all.Held || cause.Held
		if cause.Since.After(all.Since) {
			all.Since = cause.Since // The others failed before, so no site answered from here on.
		}
		causes = append(causes, cause)
	}
	if all.Presence == core.AlertPresent {
		for index := range causes {
			causes[index].Held = true // The wider cause hides each of them.
		}
	}
	return append(causes, all), nil
}

// siteCause holds back a site that failed only once and could be called again: the next
// call can work. Its time counts all the same.
func (s *Service) siteCause(site core.IndexerSite) core.AlertCause {
	cause := core.AlertCause{
		Kind: core.AlertIndexerFails, Subject: site.ID, Name: site.Name, After: siteFailsAfter, Presence: core.AlertAbsent,
	}
	if failure := site.Failure; failure != nil {
		cause.Presence, cause.Reason, cause.Since = core.AlertPresent, failure.Reason, failure.Since
		cause.Held = failure.Count < 2 && !s.now().Before(failure.WaitUntil) ||
			failure.Reason == string(core.IndexerHelperAway) // The alert for the helper tells it for all of its sites.
	}
	return cause
}

func (s *Service) sitesInUse(ctx context.Context) ([]core.IndexerSite, error) {
	var used []core.IndexerSite
	for after := ""; ; {
		page, err := s.List(ctx, after, alertPageSize)
		if err != nil {
			return nil, err
		}
		for _, site := range page {
			if !site.Off && (site.Definition == nil || !site.Definition.NeedsNewer) {
				used = append(used, site)
			}
		}
		if len(page) < alertPageSize {
			return used, nil
		}
		after = core.MediaServerNameKey(page[len(page)-1].Name)
	}
}
