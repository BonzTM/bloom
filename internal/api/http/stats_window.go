package http

import (
	"errors"
	"net/url"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
)

// statsWindow reads the one window a request asks for: rolling days, a range of
// local calendar days, or all time.
func statsWindow(
	values url.Values, serverID string, now time.Time, fields []httputil.FieldError,
) (core.StatsWindow, []httputil.FieldError) {
	zone, fields := statsZone(values["tz"], fields)
	days, fields := statsDays(values["days"], fields)
	from, to := values["from"], values["to"]
	allTime, fields := statsAllTime(values["range"], fields)
	ranged := len(from) > 0 || len(to) > 0
	if countTrue(len(values["days"]) > 0, ranged, allTime) > 1 {
		fields = append(fields, httputil.FieldError{
			Field: "range", Code: "invalid", Message: "use only one of days, from with to, or range",
		})
	}
	if ranged && (len(from) != 1 || len(to) != 1) {
		fields = append(fields, httputil.FieldError{
			Field: "from", Code: "invalid", Message: "must be sent once together with to",
		})
	}
	if len(fields) > 0 {
		return core.StatsWindow{}, fields
	}
	return buildStatsWindow(days, firstValue(from), firstValue(to), allTime, serverID, zone, now)
}

func buildStatsWindow(
	days int, from, to string, allTime bool, serverID, zone string, now time.Time,
) (core.StatsWindow, []httputil.FieldError) {
	window, err := core.NewStatsWindow(days, serverID, zone, now)
	if err != nil {
		return window, []httputil.FieldError{{
			Field: "tz", Code: "invalid", Message: "must be one IANA time-zone name of at most 64 bytes",
		}}
	}
	switch {
	case allTime:
		window, err = core.NewStatsAllTimeWindow(serverID, zone, now)
	case from != "" || to != "":
		window, err = core.NewStatsRangeWindow(from, to, serverID, zone, now)
	}
	if errors.Is(err, core.ErrInvalidArgument) {
		return window, []httputil.FieldError{{
			Field: "from", Code: "invalid",
			Message: "from and to must be calendar dates in order, at most thirty years apart and not in the future",
		}}
	}
	return window, nil
}

func statsAllTime(values []string, fields []httputil.FieldError) (bool, []httputil.FieldError) {
	if len(values) == 0 {
		return false, fields
	}
	if len(values) != 1 || values[0] != "all" {
		return false, append(fields, httputil.FieldError{Field: "range", Code: "invalid", Message: "must be all"})
	}
	return true, fields
}

func countTrue(values ...bool) int {
	count := 0
	for _, value := range values {
		if value {
			count++
		}
	}
	return count
}
