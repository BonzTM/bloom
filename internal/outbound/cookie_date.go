package outbound

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The parts of a date in a cookie, and the signs between them, as RFC 6265, section 5.1.1,
// has them.
var (
	dateSigns = regexp.MustCompile(`[\x09\x20-\x2f\x3b-\x40\x5b-\x60\x7b-\x7e]+`)
	dateTime  = regexp.MustCompile(`^(\d{1,2}):(\d{1,2}):(\d{1,2})(?:\D|$)`)
	dateDay   = regexp.MustCompile(`^(\d{1,2})(?:\D|$)`)
	dateYear  = regexp.MustCompile(`^(\d{2,4})(?:\D|$)`)
)

const (
	dateMonths = "janfebmaraprmayjunjulaugsepoctnovdec"
	firstYear  = 1601
)

// cookieDate reads the end of a cookie in every form that a browser takes. Sites write it in
// many, and a cookie that a site takes away must not stay because of that. The time is in UTC,
// whatever the text says.
func cookieDate(text string) (time.Time, bool) {
	var clock, day, year []string
	month := 0
	for _, token := range dateSigns.Split(text, -1) {
		// The first token that fits a part is this part. The order of the parts is theirs.
		if clock == nil {
			if clock = dateTime.FindStringSubmatch(token); clock != nil {
				continue
			}
		}
		if day == nil {
			if day = dateDay.FindStringSubmatch(token); day != nil {
				continue
			}
		}
		if month == 0 {
			if month = monthOf(token); month != 0 {
				continue
			}
		}
		if year == nil {
			year = dateYear.FindStringSubmatch(token)
		}
	}
	if clock == nil || day == nil || month == 0 || year == nil {
		return time.Time{}, false
	}
	return dateOf(fullYear(number(year[1])), month, number(day[1]), number(clock[1]), number(clock[2]), number(clock[3]))
}

func monthOf(token string) int {
	if len(token) < 3 {
		return 0
	}
	at := strings.Index(dateMonths, strings.ToLower(token[:3]))
	if at < 0 || at%3 != 0 {
		return 0
	}
	return at/3 + 1
}

// fullYear reads two digits as the years from 1970 to 2069.
func fullYear(year int) int {
	switch {
	case year < 70:
		return year + 2000
	case year < 100:
		return year + 1900
	}
	return year
}

// dateOf refuses what the calendar or the clock does not have.
func dateOf(year, month, day, hour, minute, second int) (time.Time, bool) {
	date := time.Date(year, time.Month(month), day, hour, minute, second, 0, time.UTC)
	exists := date.Year() == year && int(date.Month()) == month && date.Day() == day &&
		date.Hour() == hour && date.Minute() == minute && date.Second() == second
	return date, exists && year >= firstYear
}

// number is for digits that an expression has found.
func number(digits string) int {
	value, err := strconv.Atoi(digits)
	if err != nil {
		return -1 // No date has it.
	}
	return value
}
