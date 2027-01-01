package core

import (
	"context"
	"errors"
	"time"
)

const (
	// MaxCalendarTitles is how many titles the calendar reads each day (spec 0006).
	MaxCalendarTitles = 1000
	// MaxCalendarDays bounds the range of one read. It fits two months on one page.
	MaxCalendarDays = 62
	// MaxCalendarEntries bounds the dates of one read.
	MaxCalendarEntries = 5000
	// MaxCalendarTitleDates bounds what is kept of one title.
	MaxCalendarTitleDates = 500
)

// ErrCalendarLeaseLost reports that another process reads the calendar now.
var ErrCalendarLeaseLost = errors.New("calendar lease lost")

// CalendarReleaseEpisode is the date of one episode. The dates of a movie have
// the type of the release.
const CalendarReleaseEpisode MetadataReleaseType = "episode"

// CalendarDay is one day without a time, such as "2027-03-01". It is the same day
// in every time zone, so it never becomes a time.Time on its way to a client.
type CalendarDay string

// NewCalendarDay returns the day of a date that the metadata provider gave in UTC.
func NewCalendarDay(date time.Time) CalendarDay {
	return CalendarDay(date.UTC().Format(time.DateOnly))
}

// CalendarRange is the days from From through To.
type CalendarRange struct{ From, To CalendarDay }

// NewCalendarRange validates the days, their order, and the length.
func NewCalendarRange(from, to string) (CalendarRange, error) {
	first, firstErr := time.Parse(time.DateOnly, from)
	last, lastErr := time.Parse(time.DateOnly, to)
	if firstErr != nil || lastErr != nil || last.Before(first) || !last.Before(first.AddDate(0, 0, MaxCalendarDays)) {
		return CalendarRange{}, ErrInvalidArgument
	}
	return CalendarRange{From: CalendarDay(from), To: CalendarDay(to)}, nil
}

// MetadataDate is one release of a title. Season 0 has the specials. The name and
// the numbers are only for an episode.
type MetadataDate struct {
	Day         CalendarDay
	Type        MetadataReleaseType
	Season      int
	Episode     int
	EpisodeName string
}

// MetadataDates is a title with its release dates. Ended says that a series has
// no more episodes to come.
type MetadataDates struct {
	MetadataTitle
	Ended bool
	Dates []MetadataDate
}

// NewMovieDates gives each release of a movie its day.
func NewMovieDates(title MetadataTitle, releases []MetadataReleaseDate) MetadataDates {
	dates := make([]MetadataDate, 0, len(releases))
	for _, release := range releases {
		dates = append(dates, MetadataDate{Day: NewCalendarDay(release.Date), Type: release.Type})
	}
	return MetadataDates{MetadataTitle: title, Dates: dates}
}

// MetadataSeriesDates is a series with its seasons and the dates of its episodes.
type MetadataSeriesDates struct {
	MetadataDates
	Seasons []MetadataSeason
}

// MetadataDatesProvider retrieves the release dates of one title. It makes at most
// four calls a second.
type MetadataDatesProvider interface {
	MovieDates(ctx context.Context, providerID string) (MetadataDates, error)
	SeriesDates(ctx context.Context, providerID string) (MetadataSeriesDates, error)
	// Probe tells a provider that is away from a title that it cannot answer.
	Probe(ctx context.Context) error
}

// CalendarTitleState is when Bloom last tried to read a title.
type CalendarTitleState struct {
	Key         MetadataTitleKey
	Ended       bool
	AttemptedAt time.Time
}

// CalendarFailure is why no dates could be read at all.
type CalendarFailure string

const (
	// CalendarNotConfigured means that there is no usable credential.
	CalendarNotConfigured CalendarFailure = "not_configured"
	// CalendarUnauthorized means that the provider refuses the credential.
	CalendarUnauthorized CalendarFailure = "unauthorized"
	// CalendarUnavailable means that the provider does not answer.
	CalendarUnavailable CalendarFailure = "unavailable"
)

// CalendarReaderState is how the last pass over the titles ended.
type CalendarReaderState struct {
	// LeftOut counts the titles after MaxCalendarTitles.
	LeftOut int
	Failure CalendarFailure
	// RetryAt is set after a failure of the provider.
	RetryAt *time.Time
}

// CalendarLease is the right of one process to read.
type CalendarLease struct {
	Token     string
	ExpiresAt time.Time
}

// CalendarQueue tells what to read. The library asks for an ended series again
// only when its last try was before endedBefore.
type CalendarQueue interface {
	WantedCalendarTitles(ctx context.Context, endedBefore time.Time, limit int) (titles []MetadataTitleKey, total int, err error)
	CalendarTitleStates(ctx context.Context) ([]CalendarTitleState, error)
	CalendarReaderState(ctx context.Context) (CalendarReaderState, error)
}

// CalendarLeaser lets one process read at a time.
type CalendarLeaser interface {
	// ClaimCalendar reports whether the caller has the lease now.
	ClaimCalendar(ctx context.Context, lease CalendarLease, now time.Time) (bool, error)
	ReleaseCalendar(ctx context.Context, token string, state CalendarReaderState) error
}

// CalendarWriter stores what was read. Each call renews the lease in the same
// transaction, and returns ErrCalendarLeaseLost without a change when it is gone.
type CalendarWriter interface {
	SaveCalendarTitle(ctx context.Context, lease CalendarLease, title MetadataDates, at time.Time) error
	// FailCalendarTitles keeps the dates from the last good read.
	FailCalendarTitles(ctx context.Context, lease CalendarLease, titles []MetadataTitleKey, at time.Time) error
	DropCalendarTitles(ctx context.Context, lease CalendarLease, titles []MetadataTitleKey) error
}

// CalendarViewer is who looks. AllRequests is for a person who approves requests.
type CalendarViewer struct {
	AccountID   string
	AllRequests bool
}

// CalendarEntry is one release that the viewer may see.
type CalendarEntry struct {
	MetadataDate

	Title MetadataTitle
	// ReadAt is when the metadata provider gave the date.
	ReadAt time.Time
}

// CalendarSummary describes the whole calendar, and not only what one viewer sees.
type CalendarSummary struct {
	// ReadAt is the age of the oldest dates that are read every day, or nil.
	ReadAt  *time.Time
	Failure CalendarFailure
	LeftOut int
	Skipped int
}

// CalendarPage is a range of days as one viewer sees it. Truncated says that there
// are more than MaxCalendarEntries dates.
type CalendarPage struct {
	CalendarSummary

	Entries   []CalendarEntry
	Truncated bool
}

// CalendarReader reads the stored dates. The store decides who sees which title,
// by the requests, the followed titles, and the library of that moment.
type CalendarReader interface {
	CalendarEntries(ctx context.Context, viewer CalendarViewer, days CalendarRange, limit int) ([]CalendarEntry, error)
	CalendarSummary(ctx context.Context) (CalendarSummary, error)
}
