package definition

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// A date filter returns the date in this form, in UTC.
const dateForm = time.RFC3339

var (
	monthNames   = []string{"january", "february", "march", "april", "may", "june", "july", "august", "september", "october", "november", "december"}
	weekdayNames = []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}
)

// ParseDate reads the final value of a date field: a date of a filter, the word "now",
// which many files use when a page has no date, or one of the forms of fuzzytime.
func ParseDate(text string, now time.Time) (time.Time, bool) {
	if date, err := time.Parse(dateForm, text); err == nil {
		return date.UTC(), true
	}
	return fuzzyTime(text, now)
}

// fuzzyTime is the filter fuzzytime: words, usual forms, and whatever timeago reads.
func fuzzyTime(text string, now time.Time) (time.Time, bool) {
	if date, ok := parseFuzzy(text, now); ok {
		return date, true
	}
	return parseAgo(text, now)
}

// dateOr keeps the value when it is not a date, or is one already.
func dateOr(value string) func(time.Time, bool) (string, error) {
	return func(date time.Time, ok bool) (string, error) {
		if !ok {
			return value, nil
		}
		return date.Format(dateForm), nil
	}
}

// units has the seconds or months of each unit of time, in English. The files change
// other languages to English first.
var units = []struct {
	names           []string
	seconds, months int
}{
	{[]string{"s", "sec", "secs", "second", "seconds"}, 1, 0},
	{[]string{"m", "min", "mins", "minute", "minutes"}, 60, 0},
	{[]string{"h", "hr", "hrs", "hour", "hours"}, 3600, 0},
	{[]string{"d", "day", "days"}, 86400, 0},
	{[]string{"w", "wk", "wks", "week", "weeks"}, 7 * 86400, 0},
	{[]string{"mo", "mon", "mos", "month", "months"}, 30 * 86400, 1},
	{[]string{"y", "yr", "yrs", "year", "years"}, 365 * 86400, 12},
}

var (
	amountAndUnit = regexp.MustCompile(`^(?:(\d{1,9}(?:\.\d{1,3})?)\s*|an?\s+)(\p{L}+)`)
	// wordsBetween are words without a number, in any language, and signs.
	wordsBetween = regexp.MustCompile(`^(?:\p{L}+|[^\p{L}\p{N}]+)`)
)

// parseAgo reads "2 hours and 1 day ago", "9hr,12m,39s", or "now". It ignores words
// without a number, which a file can leave in the language of the site. A number with an
// unknown unit is not a date: half of a text would give a wrong one.
func parseAgo(text string, now time.Time) (time.Time, bool) {
	rest := strings.ToLower(strings.TrimSpace(text))
	if rest == "now" || rest == "just now" {
		return now.UTC(), true
	}
	date, found := now.UTC(), false
	for rest != "" {
		parts := amountAndUnit.FindStringSubmatch(rest)
		if parts == nil {
			between := wordsBetween.FindString(rest)
			if between == "" || strings.HasSuffix(between, "-") {
				return time.Time{}, false
			}
			rest = rest[len(between):]
			continue
		}
		amount, err := strconv.ParseFloat(parts[1], 64)
		if err != nil {
			amount = 1 // "a" or "an"
		}
		if date, found = subtract(date, amount, parts[2]); !found {
			return time.Time{}, false
		}
		rest = rest[len(parts[0]):]
	}
	return date, found
}

// subtract goes back by months of the calendar for a whole number of them. A second
// ending is fine: a file that changes "Minute" in "Minuten" leaves "minutees".
func subtract(date time.Time, amount float64, name string) (time.Time, bool) {
	for _, unit := range units {
		if !slices.Contains(unit.names, name) && !slices.Contains(unit.names, strings.TrimSuffix(name, "es")) {
			continue
		}
		seconds := amount * float64(unit.seconds)
		if seconds > 200*365*86400 {
			return time.Time{}, false
		}
		if unit.months == 0 || amount != float64(int(amount)) {
			return date.Add(-time.Duration(seconds * float64(time.Second))), true
		}
		first := date.AddDate(0, -int(amount)*unit.months, 1-date.Day())
		last := first.AddDate(0, 1, -1).Day()
		return first.AddDate(0, 0, min(date.Day(), last)-1), true
	}
	return time.Time{}, false
}

var (
	zoneAtEnd = regexp.MustCompile(`\s([+-]\d{2}:?\d{2})$`)
	dayAtTime = regexp.MustCompile(`^([a-z]*)[\s,.]*(?:at\b)?\s*(?:(\d{1,2}:\d{2}(?::\d{2})?)\s*([ap]m)?)?$`)
	unixTime  = regexp.MustCompile(`^\d{9,10}$`)

	// fuzzyDates are the dates that fuzzytime knows, each also with one of fuzzyTimes.
	fuzzyDates = []string{"yyyy-M-d", "yyyy/M/d", "M/d/yyyy", "M-d-yyyy", "MMM d yyyy", "MMM d, yyyy", "d MMM yyyy", "MM-dd", "M/d", "MMM d", "d MMM"}
	fuzzyTimes = []string{"", " HH:mm", " HH:mm:ss", "THH:mm:ss", " hh:mm tt", " hh:mm:ss tt"}
)

// parseFuzzy reads "Today at 10:20", "Yesterday", "Friday 05:11", "12:25am", the
// seconds since 1970, and a few usual forms, with the month before the day.
func parseFuzzy(text string, now time.Time) (time.Time, bool) {
	text = strings.Join(strings.Fields(text), " ")
	if unixTime.MatchString(text) {
		seconds, err := strconv.ParseInt(text, 10, 64)
		return time.Unix(seconds, 0).UTC(), err == nil
	}
	zone := "" // of the forms below
	if found := zoneAtEnd.FindString(text); found != "" {
		offset, _, ok := readZone(strings.TrimSpace(found))
		if !ok {
			return time.Time{}, false
		}
		text, zone = strings.TrimSuffix(text, found), found
		now = now.In(offset)
	} else {
		now = now.UTC()
	}
	if parts := dayAtTime.FindStringSubmatch(strings.ToLower(text)); parts != nil && text != "" {
		if day, ok := namedDay(parts[1], now); ok {
			date, ok := atTime(day, parts[1], parts[2], parts[3], now)
			if parts[1] == "tomorrow" {
				return date, ok
			}
			past, near := notAhead(date, now, zone != "")
			if !near { // a time alone that was yesterday
				past = date.AddDate(0, 0, -1)
			}
			return past, ok
		}
	}
	for _, date := range fuzzyDates {
		for _, clock := range fuzzyTimes {
			form := date + clock
			if zone != "" {
				form += " zzz"
			}
			if result, ok := parseForm(text+zone, form, now); ok {
				return result, true
			}
		}
	}
	return time.Time{}, false
}

// namedDay returns the day, or today for a time alone. A weekday is the last one.
func namedDay(name string, now time.Time) (time.Time, bool) {
	switch name {
	case "", "now", "today":
		return now, true
	case "yesterday":
		return now.AddDate(0, 0, -1), true
	case "tomorrow":
		return now.AddDate(0, 0, 1), true
	}
	index, length := readName(name, weekdayNames)
	if length != len(name) {
		return time.Time{}, false
	}
	return now.AddDate(0, 0, -(int(now.Weekday())-index+7)%7), true
}

func atTime(day time.Time, name, clock, half string, now time.Time) (time.Time, bool) {
	isWeekday := name != "" && name != "today" && name != "yesterday" && name != "tomorrow"
	switch {
	case name == "now":
		return now.UTC(), clock == ""
	case clock == "" && isWeekday:
		clock = "00:00"
	case clock == "":
		return day.UTC(), true // "Yesterday" is 24 hours ago.
	}
	form := "H:mm"
	if strings.Count(clock, ":") == 2 {
		form = "H:mm:ss"
	}
	if half != "" {
		form, clock = strings.Replace(form, "H", "h", 1)+" tt", clock+" "+half
	}
	_, offset := day.Zone()
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.FixedZone("", offset))
	result, ok := parseParts(clock, form)
	if !ok {
		return time.Time{}, false
	}
	date := day.Add(time.Duration(result.hour*3600+result.minute*60+result.second) * time.Second)
	if isWeekday && date.After(now) {
		date = date.AddDate(0, 0, -7)
	}
	return date.UTC(), true
}

// dateParts is what a text says. A part that it does not have is -1, and hour,
// minute, and second are 0.
type dateParts struct {
	year, month, day     int
	hour, minute, second int
	afternoon            string // am, pm, or empty
	zone                 *time.Location
	hasZone              bool
}

// parseForm reads text in a form of .NET, such as "dd MMM yyyy HH:mm zzz". Without a
// zone the time is in UTC. Without a year it is the last such day, and without a day
// the last such time.
func parseForm(text, form string, now time.Time) (time.Time, bool) {
	parts, ok := parseParts(text, form)
	if !ok {
		return time.Time{}, false
	}
	now = now.In(parts.zone)
	if parts.month < 0 && parts.day < 0 && parts.year < 0 {
		return parts.lastTime(now)
	}
	if parts.month < 0 {
		parts.month = 1
	}
	if parts.day < 0 {
		parts.day = 1
	}
	if parts.year >= 0 {
		return parts.date(parts.year)
	}
	// A 29 February can be 8 years ago.
	for year := now.Year() + 1; year > now.Year()-9; year-- {
		if date, ok := parts.date(year); ok {
			if past, near := notAhead(date, now, parts.hasZone); near {
				return past, true
			}
		}
	}
	return time.Time{}, false
}

// lastTime is for a time without a date: it was today, or yesterday when it is not
// that late yet.
func (p *dateParts) lastTime(now time.Time) (time.Time, bool) {
	date := time.Date(now.Year(), now.Month(), now.Day(), p.hour, p.minute, p.second, 0, p.zone)
	if past, near := notAhead(date, now, p.hasZone); near {
		return past, true
	}
	return date.AddDate(0, 0, -1).UTC(), true
}

const (
	// farthestZone is how far a site can be ahead of UTC, when it does not name its zone.
	farthestZone = 14 * time.Hour
	// clockSkew is for a site that names it, and has a clock that is ahead.
	clockSkew = time.Hour
)

// notAhead decides about a date that the text says only in part, so that it can be in the
// future. Within the limit it is new, and then it is now. Beyond that it is an older one.
func notAhead(date, now time.Time, hasZone bool) (past time.Time, near bool) {
	limit := farthestZone
	if hasZone {
		limit = clockSkew
	}
	if date.After(now.Add(limit)) {
		return time.Time{}, false
	}
	if date.After(now) {
		date = now
	}
	return date.UTC(), true
}

// date refuses a day such as 31 February, which time.Date would move to March.
func (p *dateParts) date(year int) (time.Time, bool) {
	date := time.Date(year, time.Month(p.month), p.day, p.hour, p.minute, p.second, 0, p.zone)
	return date.UTC(), date.Day() == p.day && int(date.Month()) == p.month && year > 0
}

// formToken cuts the next token from a form: one letter repeated, or one character.
func formToken(form string) string {
	first, size := utf8.DecodeRuneInString(form)
	if !unicode.IsLetter(first) {
		return form[:size]
	}
	return form[:len(form)-len(strings.TrimLeft(form, string(first)))]
}

// formTokens are the tokens that parseParts knows. T is the letter of ISO 8601.
var formTokens = []string{
	"yyyy", "yy", "MMMM", "MMM", "MM", "M", "dddd", "ddd", "dd", "d", "HH", "H", "hh", "h", "mm", "m", "ss", "s", "tt", "zzz", "T",
}

// knownForm reports whether each letter of a form has a meaning.
func knownForm(form string) bool {
	for form != "" {
		token := formToken(form)
		first, _ := utf8.DecodeRuneInString(token)
		if unicode.IsLetter(first) && !slices.Contains(formTokens, token) {
			return false
		}
		form = form[len(token):]
	}
	return true
}

func parseParts(text, form string) (dateParts, bool) {
	parts := dateParts{year: -1, month: -1, day: -1, zone: time.UTC}
	text, form = strings.TrimSpace(text), strings.TrimSpace(form)
	for form != "" {
		token := formToken(form)
		form = form[len(token):]
		length, ok := parts.read(token, text)
		if !ok {
			return parts, false
		}
		text = text[length:]
	}
	if parts.afternoon != "" {
		if parts.hour < 1 || parts.hour > 12 {
			return parts, false
		}
		parts.hour %= 12
		if parts.afternoon == "pm" {
			parts.hour += 12
		}
	}
	return parts, text == "" && parts.hour < 24 && parts.minute < 60 && parts.second < 60
}

// read takes one token from the start of text, and returns how long it was.
func (p *dateParts) read(token, text string) (length int, ok bool) {
	switch token {
	case "yyyy":
		p.year, length = readNumber(text, 4)
		return length, length == 4
	case "yy":
		p.year, length = readNumber(text, 2)
		if p.year += 1900; p.year < 1950 {
			p.year += 100
		}
		return length, length == 2
	case "MMMM", "MMM":
		p.month, length = readName(text, monthNames)
		p.month++
		return length, length > 0
	case "dddd", "ddd":
		_, length = readName(text, weekdayNames)
		return length, length > 0
	case "tt":
		if len(text) < 2 {
			return 0, false
		}
		p.afternoon = strings.ToLower(text[:2])
		return 2, p.afternoon == "am" || p.afternoon == "pm"
	case "zzz":
		p.zone, length, ok = readZone(text)
		p.hasZone = true
		return length, ok
	}
	targets := map[byte]*int{'M': &p.month, 'd': &p.day, 'H': &p.hour, 'h': &p.hour, 'm': &p.minute, 's': &p.second}
	if target := targets[token[0]]; target != nil {
		*target, length = readNumber(text, 2)
		return length, length > 0
	}
	if strings.TrimSpace(token) == "" {
		return len(text) - len(strings.TrimLeftFunc(text, unicode.IsSpace)), true
	}
	return len(token), strings.HasPrefix(text, token)
}

// readNumber reads up to this many digits.
func readNumber(text string, most int) (number, length int) {
	for length < len(text) && length < most && text[length] >= '0' && text[length] <= '9' {
		number = number*10 + int(text[length]-'0')
		length++
	}
	return number, length
}

// readName finds a whole English name, or its first three letters.
func readName(text string, names []string) (index, length int) {
	letters := strings.ToLower(text[:len(text)-len(strings.TrimLeftFunc(text, unicode.IsLetter))])
	for index, name := range names {
		if letters == name || letters == name[:3] || letters == name[:min(len(name), 4)] {
			return index, len(letters)
		}
	}
	return 0, 0
}

// readZone reads "+03:00", "+0300", "+03", "Z", "GMT", or "UTC".
func readZone(text string) (zone *time.Location, length int, ok bool) {
	for _, name := range []string{"Z", "GMT", "UTC"} {
		if strings.HasPrefix(text, name) {
			return time.UTC, len(name), true
		}
	}
	if text == "" || text[0] != '+' && text[0] != '-' {
		return nil, 0, false
	}
	hours, digits := readNumber(text[1:], 2)
	length = 1 + digits
	minutes, more := readNumber(strings.TrimPrefix(text[length:], ":"), 2)
	if more == 2 {
		length = len(text) - len(strings.TrimPrefix(text[length:], ":")) + more
	}
	if digits != 2 || more == 1 || hours > 14 || minutes > 59 {
		return nil, 0, false
	}
	offset := hours*3600 + minutes*60
	if text[0] == '-' {
		offset = -offset
	}
	return time.FixedZone("", offset), length, true
}
