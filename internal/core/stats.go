package core

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// MinStatsDays is the smallest accepted statistics window.
	MinStatsDays = 1
	// MaxStatsDays bounds every statistics query to one year.
	MaxStatsDays = 365
	// MaxStatsZoneBytes bounds untrusted IANA time-zone names.
	MaxStatsZoneBytes = 64
	// MaxStatsMediaUserIDBytes bounds media-server user identifiers from URL paths.
	MaxStatsMediaUserIDBytes = 256
	// MaxStatsLibraryIDBytes matches the persisted media-server library identifier bound.
	MaxStatsLibraryIDBytes = MaxLibraryIDBytes
	// MaxStatsUsers bounds the ranked people report.
	MaxStatsUsers = 500
	// MaxStatsBucketRows bounds zone-dependent in-memory aggregation input.
	MaxStatsBucketRows = 100_000
)

// ErrStatsRowLimit means a zone-dependent report exceeded its safe row bound.
var ErrStatsRowLimit = errors.New("statistics row limit exceeded")

// StatsReport identifies one bounded dashboard projection.
type StatsReport string

const (
	// StatsReportOverview selects dashboard totals, rankings, and breakdowns.
	StatsReportOverview StatsReport = "overview"
	// StatsReportDaily selects local-calendar daily buckets.
	StatsReportDaily StatsReport = "daily"
	// StatsReportPatterns selects local weekday and hour buckets.
	StatsReportPatterns StatsReport = "patterns"
	// StatsReportConcurrency selects the peak of simultaneous streams per bucket.
	StatsReportConcurrency StatsReport = "concurrency"
	// StatsReportTitles selects one ranked title kind.
	StatsReportTitles StatsReport = "titles"
	// StatsReportUsers selects ranked media-server users.
	StatsReportUsers StatsReport = "users"
	// StatsReportLibraries selects ranked media-server libraries.
	StatsReportLibraries StatsReport = "libraries"
	// StatsReportUser selects one media-server user's drill-down.
	StatsReportUser StatsReport = "user"
)

// StatsTitleKind selects Bloom's stable title grouping rule.
type StatsTitleKind string

// StatsTitleOrder selects the primary title ranking metric.
type StatsTitleOrder string

const (
	// StatsTitleMovie groups movies by media-server item ID.
	StatsTitleMovie StatsTitleKind = "movie"
	// StatsTitleSeries groups episodes by series name.
	StatsTitleSeries StatsTitleKind = "series"
	// StatsTitleMusic groups audio tracks by media-server item ID.
	StatsTitleMusic StatsTitleKind = "music"
	// StatsTitleOther groups remaining watches by item type.
	StatsTitleOther StatsTitleKind = "other"
	// StatsTitleOrderPlays ranks titles by total watch rows.
	StatsTitleOrderPlays StatsTitleOrder = "plays"
	// StatsTitleOrderUniqueUsers ranks titles by distinct media users.
	StatsTitleOrderUniqueUsers StatsTitleOrder = "unique_users"
)

// Valid reports whether kind is a supported title grouping.
func (k StatsTitleKind) Valid() bool {
	return k == StatsTitleMovie || k == StatsTitleSeries || k == StatsTitleMusic || k == StatsTitleOther
}

// Valid reports whether order is a supported title ranking.
func (o StatsTitleOrder) Valid() bool {
	return o == StatsTitleOrderPlays || o == StatsTitleOrderUniqueUsers
}

// StatsWindow is a bounded half-open interval [Start, End) and bucket zone.
type StatsWindow struct {
	Days          int
	Start         time.Time
	End           time.Time
	MediaServerID string
	Zone          string
	Location      *time.Location
	Kind          StatsWindowKind
}

// NewStatsWindow validates a rolling whole-day window ending at now.
func NewStatsWindow(days int, mediaServerID, zone string, now time.Time) (StatsWindow, error) {
	if days < MinStatsDays || days > MaxStatsDays || now.IsZero() {
		return StatsWindow{}, fmt.Errorf("statistics window: %w", ErrInvalidArgument)
	}
	if mediaServerID != "" && !ValidID(mediaServerID) {
		return StatsWindow{}, fmt.Errorf("statistics media server: %w", ErrInvalidArgument)
	}
	if zone == "" || zone == "Local" || len(zone) > MaxStatsZoneBytes {
		return StatsWindow{}, fmt.Errorf("statistics time zone: %w", ErrInvalidArgument)
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return StatsWindow{}, fmt.Errorf("statistics time zone: %w", ErrInvalidArgument)
	}
	end := NormalizeTime(now)
	return StatsWindow{
		Days: days, Start: end.Add(-time.Duration(days) * 24 * time.Hour), End: end,
		MediaServerID: mediaServerID, Zone: zone, Location: location,
	}, nil
}

// StatsQuery selects one report and optional title or user drill-down.
type StatsQuery struct {
	Window       StatsWindow
	Report       StatsReport
	TitleKind    StatsTitleKind
	TitleOrder   StatsTitleOrder
	MediaUserID  string
	UserServerID string
	LibraryID    string
}

// Validate enforces report-specific parameters.
func (q StatsQuery) Validate() error {
	if !q.Window.validSpan() || q.Window.Location == nil ||
		q.Window.Zone == "" || q.Window.Zone == "Local" || len(q.Window.Zone) > MaxStatsZoneBytes ||
		q.Window.Location.String() != q.Window.Zone ||
		(q.Window.MediaServerID != "" && !ValidID(q.Window.MediaServerID)) ||
		(q.LibraryID != "" && (!ValidStatsLibraryID(q.LibraryID) || q.Window.MediaServerID == "")) {
		return ErrInvalidArgument
	}
	switch q.Report {
	case StatsReportOverview, StatsReportDaily, StatsReportPatterns, StatsReportUsers, StatsReportLibraries,
		StatsReportConcurrency:
		return nil
	case StatsReportTitles:
		if !q.TitleKind.Valid() || !q.TitleOrder.Valid() {
			return ErrInvalidArgument
		}
		return nil
	case StatsReportUser:
		if !ValidID(q.UserServerID) || !ValidStatsMediaUserID(q.MediaUserID) {
			return ErrInvalidArgument
		}
		return nil
	default:
		return ErrInvalidArgument
	}
}

// ValidStatsLibraryID reports whether a library filter is safe for both database engines.
func ValidStatsLibraryID(value string) bool { return ValidLibraryID(value) }

// ValidStatsMediaUserID reports whether a media-server user ID is safe for both database engines.
func ValidStatsMediaUserID(value string) bool {
	if value == "" || len(value) > MaxStatsMediaUserIDBytes || !utf8.ValidString(value) {
		return false
	}
	for _, character := range value {
		// C0 and C1 controls and DEL; unicode.IsControl covers all three.
		if unicode.IsControl(character) {
			return false
		}
	}
	return true
}

// StatsTotals contains the dashboard headline counters.
type StatsTotals struct {
	Plays        int64
	WatchSeconds int64
	UniqueUsers  int64
	UniqueTitles int64
}

// StatsTitle is one ranked title grouping.
type StatsTitle struct {
	Kind          StatsTitleKind
	MediaServerID string
	Key           string
	// ItemID is the title's library catalog item, or empty when there is none.
	ItemID        string
	Name          string
	Plays         int64
	WatchSeconds  int64
	UniqueUsers   int64
	LastWatchedAt time.Time
}

// StatsUser is one ranked media-server user.
type StatsUser struct {
	MediaServerID string
	MediaUserID   string
	Username      string
	Plays         int64
	WatchSeconds  int64
	LastWatchedAt time.Time
	// The remaining fields describe the server and the latest visible watch.
	MediaServerName string
	LastClient      string
	LastItemID      string
	LastItemName    string
	LastSeriesName  string
}

// StatsLibrary is one ranked media-server library, including the unknown-library group.
type StatsLibrary struct {
	MediaServerID string
	LibraryID     string
	LibraryName   string
	Plays         int64
	WatchSeconds  int64
	UniqueUsers   int64
	UniqueTitles  int64
	LastWatchedAt time.Time
}

// StatsBreakdown is one client, device, or play-method grouping.
type StatsBreakdown struct {
	Name         string
	Plays        int64
	WatchSeconds int64
}

// StatsDailyBucket is one point of a series over time. Date names the first
// local day of the bucket, whose length is StatsWindow.Bucket.
type StatsDailyBucket struct {
	Date         string
	Plays        int64
	WatchSeconds int64
}

// StatsWeekdayBucket is one local weekday, Sunday zero through Saturday six.
type StatsWeekdayBucket struct {
	Weekday      int
	Plays        int64
	WatchSeconds int64
}

// StatsConcurrencyBucket is the highest number of simultaneous streams in one bucket.
type StatsConcurrencyBucket struct {
	Date string
	Peak int64
}

// StatsHourBucket is one local hour, zero through 23.
type StatsHourBucket struct {
	Hour         int
	Plays        int64
	WatchSeconds int64
}

// StatsBucketRow is bounded SQL input for zone-dependent aggregation: the
// watches that started in one short slot of time.
type StatsBucketRow struct {
	StartedAt    time.Time
	Plays        int64
	WatchSeconds int64
}

// StatsResult contains the typed projection selected by StatsQuery.Report.
type StatsResult struct {
	Window      StatsWindow
	Totals      StatsTotals
	Titles      []StatsTitle
	Users       []StatsUser
	Libraries   []StatsLibrary
	Clients     []StatsBreakdown
	Devices     []StatsBreakdown
	PlayMethods []StatsBreakdown
	Daily       []StatsDailyBucket
	Weekdays    []StatsWeekdayBucket
	Hours       []StatsHourBucket
	Watches     []PlaybackWatch
	// TranscodeReasons counts each watch once for every reason it carries.
	TranscodeReasons []StatsBreakdown
	Concurrency      []StatsConcurrencyBucket
	// UnmeasuredPlays counts watches without playing intervals, which
	// Concurrency cannot see.
	UnmeasuredPlays int64
}

// StatsReader is the consumer-owned read seam for dashboard projections.
type StatsReader interface {
	ReadStats(ctx context.Context, query StatsQuery) (StatsResult, error)
}
