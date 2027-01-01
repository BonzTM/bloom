package definition

import (
	"testing"
	"time"
)

// SD-3: dates in UTC, from each kind of form. testNow is Friday, 2027-01-01 12:30 UTC.
func TestSD3DateForms(t *testing.T) {
	t.Parallel()
	for _, row := range []struct{ form, value, want string }{
		{"yyyy-MM-dd HH:mm:ss zzz", "2026-10-13 16:28:35 +08:00", "2026-10-13T08:28:35Z"},
		{"yyyy-MM-ddHH:mm:ss zzz", "2026-10-1316:28:35 -07:00", "2026-10-13T23:28:35Z"},
		{"yyyy-MM-ddHH:mm:sszzz", "2026-10-1316:28:35+0100", "2026-10-13T15:28:35Z"},
		{"MM/dd/yyyy HH:mm:ss zzz", "10/13/2026 16:28:35 +00:00", "2026-10-13T16:28:35Z"},
		{"ddd, dd MMM yyyy HH:mm:ss zzz", "Tue, 13 Oct 2026 16:28:35 GMT", "2026-10-13T16:28:35Z"},
		{"dddd, d. MMM, yyyy zzz", "Tuesday, 3. Oct, 2026 -07:00", "2026-10-03T07:00:00Z"},
		{"dd.MM.yyyy HH:mm", "13.10.2026\u00a016:28", "2026-10-13T16:28:00Z"}, // no zone is UTC
		{"d MMMM yyyy HH:mm:ss zzz", "3 September 2026 06:28:35 +03:00", "2026-09-03T03:28:35Z"},
		{"d MMM yy", "3 Sept 26", "2026-09-03T00:00:00Z"},
		{"d MMM yy", "3 may 98", "1998-05-03T00:00:00Z"},
		{"MMM d, yyyy, h tt zzz", "Oct 3, 2026, 12 AM +00:00", "2026-10-03T00:00:00Z"},
		{"MMM d yyyy hh:mm tt", "Oct 3 2026 12:05 pm", "2026-10-03T12:05:00Z"},
		{"MMM d yyyyh:mm tt", "Oct 3 20267:25 PM", "2026-10-03T19:25:00Z"},
		{"yyMMdd HH:mm:ss", "261013 16:28:35", "2026-10-13T16:28:35Z"},
		{"HH:mm:ssdd MMM yyyy", "16:28:3513 Oct 2026", "2026-10-13T16:28:35Z"},
		{"HH:mm·d-MMM-yy zzz", "01:13·24-Oct-26 +02:00", "2026-10-23T23:13:00Z"},
		{"/yyyy/MM/dd zzz", "/2026/10/13 +09:00", "2026-10-12T15:00:00Z"},
		{"dd-MM-yyyy", "29-02-2024", "2024-02-29T00:00:00Z"},
		// Without a year: the last such day. One day ahead can be the zone of the site.
		{"d MMMM HH:mm zzz", "5 December 23:30 +03:00", "2026-12-05T20:30:00Z"},
		{"MM/dd HH:mm", "01/01 12:00", "2027-01-01T12:00:00Z"},
		{"MM.dd", "01.02", "2027-01-01T12:30:00Z"},                             // tomorrow here, and today in the unknown zone of the site
		{"MM/dd HH:mm", "01/01 15:29", "2027-01-01T12:30:00Z"},                 // btetree: a minute old, and the site is 3 hours ahead
		{"d MMMM HH:mm zzz", "2 January 12:30 +03:00", "2026-01-02T09:30:00Z"}, // bluebird: a year old, and not of tomorrow
		{"d MMMM HH:mm zzz", "1 January 15:31 +03:00", "2027-01-01T12:30:00Z"}, // the clock of the site is a minute ahead
		{"MM.dd", "01.03", "2026-01-03T00:00:00Z"},
		{"MM.dd", "02.29", "2024-02-29T00:00:00Z"},
		{"htt MMM. d", "3am Apr. 18", "2026-04-18T03:00:00Z"},
		// Without a day: today, in the zone of the value.
		{"HH:mm zzz", "00:35 +08:00", "2026-12-31T16:35:00Z"},
		{"HH:mm zzz", "00:10 +13:00", "2027-01-01T11:10:00Z"},
		{"HH:mm zzz", "23:35 +13:00", "2027-01-01T10:35:00Z"}, // there it is 01:30 of the next day
	} {
		got, err := testRun().Apply(t.Context(), row.value, filters(t, []string{"dateparse", row.form}))
		if err != nil || got != row.want {
			t.Errorf("%q as %q: %q, %v, want %q", row.value, row.form, got, err, row.want)
		}
	}
}

// SD-3: what is not a date of this form stays, so that a wrong date never appears and
// the next filter can try.
func TestSD3UnreadableDateStays(t *testing.T) {
	t.Parallel()
	for _, row := range []struct{ form, value string }{
		{"dd-MM-yyyy", "31-02-2026"},
		{"dd-MM-yyyy", "13-13-2026"},
		{"dd-MM-yyyy", "13-10-26"},
		{"dd-MM-yyyy", "13-10-2026 x"},
		{"HH:mm", "24:00"},
		{"HH:mm", "10:60"},
		{"HH:mm:ss", "10:10:61"},
		{"h tt", "13 PM"},
		{"h tt", "0 am"},
		{"h tt", "3 x"},
		{"d MMM yyyy", "3 окт 2026"},
		{"d MMM yyyy", "3 Octo 20"},
		{"yyyy zzz", "2026 +25:00"},
		{"yyyy zzz", "2026 +0"},
		{"yyyy zzz", "2026 +03:7"},
		{"yyyy", ""},
		{"MM/dd", "02/30"},
		{"yyyy-MM-dd", "2026-00-00"}, // what a page shows for a date that it does not have
		{"yyyy-MM-dd", "2026-01-00"},
		{"yyyy", "0000"},
	} {
		if got, err := testRun().Apply(t.Context(), row.value, filters(t, []string{"dateparse", row.form})); err != nil || got != row.value {
			t.Errorf("%q as %q: %q, %v", row.value, row.form, got, err)
		}
	}
	// The second form reads it, and a third leaves the finished date alone.
	got, err := testRun().Apply(t.Context(), "Oct 3, 2026, 4:05 PM", filters(t,
		[]string{"dateparse", "MMM d, yyyy, h tt"}, []string{"timeparse", "MMM d, yyyy, h:mm tt"}, []string{"dateparse", "yyyy-MM-dd"}))
	if err != nil || got != "2026-10-03T16:05:00Z" {
		t.Errorf("two forms: %q, %v", got, err)
	}
	for _, form := range []string{"yyy", "ddddd", "HH:mm K", "fff", "2006-01-02 x"} {
		if _, err := newFilter(valueFilters, "dateparse", []Template{{Source: form}}); err == nil {
			t.Errorf("the form %q is accepted", form)
		}
	}
}

func TestSD3TimeAgo(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]string{
		"now": "2027-01-01T12:30:00Z", "2 hours ago": "2027-01-01T10:30:00Z", "2 hours and 1 day": "2026-12-31T10:30:00Z",
		"9hr,12m,39s": "2027-01-01T03:17:21Z", "4 years ago": "2023-01-01T12:30:00Z", "1 Month ago": "2026-12-01T12:30:00Z",
		"ago 2 hours 57 minutes": "2027-01-01T09:33:00Z", "an hour ago": "2027-01-01T11:30:00Z", "1.5 days": "2026-12-31T00:30:00Z",
		"2w 1d": "2026-12-17T12:30:00Z", "3 mins": "2027-01-01T12:27:00Z", "2days": "2026-12-30T12:30:00Z", "1.5 months": "2026-11-17T12:30:00Z",
		// The files leave words and endings of other languages around an amount.
		"26 minutes назад": "2027-01-01T12:04:00Z", "x ( ago 2 hours  57  minutees)": "2027-01-01T09:33:00Z", "Uploaded: a day ago!": "2026-12-31T12:30:00Z",
		// Unknown and impossible texts stay. A number always needs a known unit.
		"2 dayearss": "2 dayearss", "1 day 5 x": "1 day 5 x", "a couple of days": "a couple of days", "1 day -3": "1 day -3", "-3 days": "-3 days", "5 x 1 day": "5 x 1 day",
		"": "", "ago": "ago", "2 moons ago": "2 moons ago", "2 часа": "2 часа", "2": "2", "hours": "hours", "2 minutesont hours": "2 minutesont hours",
		"900 years": "900 years", "999999999 years": "999999999 years", "9999999999 days": "9999999999 days",
	} {
		if got, err := testRun().Apply(t.Context(), value, filters(t, []string{"timeago"})); err != nil || got != want {
			t.Errorf("%q: %q, %v, want %q", value, got, err, want)
		}
	}
	// A month back from the 31st is the end of a shorter month, and not the month after.
	for months, want := range map[string]string{"1 month": "2026-02-28", "3 months": "2025-12-31", "25 months": "2024-02-29"} {
		if got, ok := parseAgo(months, time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC)); !ok || got.Format(time.DateOnly) != want {
			t.Errorf("%s: %s, %v, want %s", months, got, ok, want)
		}
	}
}

func TestSD3FuzzyTime(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]string{
		"Today 10:20": "2027-01-01T10:20:00Z", "Today at 00:48": "2027-01-01T00:48:00Z", "Yesterday": "2026-12-31T12:30:00Z", "Today": "2027-01-01T12:30:00Z", "yesterday +03:00": "2026-12-31T12:30:00Z", "Today 15:29": "2027-01-01T12:30:00Z",
		"Yesterday 6:00 AM": "2026-12-31T06:00:00Z", "Yesterday6:00 PM": "2026-12-31T18:00:00Z", "Today, 06:46:17": "2027-01-01T06:46:17Z", "Tomorrow at 01:00": "2027-01-02T01:00:00Z",
		"12:25am": "2027-01-01T00:25:00Z", "4 years ago": "2023-01-01T12:30:00Z", "just now": "2027-01-01T12:30:00Z", "23:00 +03:00": "2026-12-31T20:00:00Z", "now": "2027-01-01T12:30:00Z",
		// The day is the one of the zone: there, it is already past 20:00 or still the day before.
		"Today 20:30 +08:00": "2027-01-01T12:30:00Z", "Today 00:10 +13:00": "2027-01-01T11:10:00Z", "Yesterday 23:00 -1300": "2026-12-31T12:00:00Z",
		// A weekday is the last one: today is Friday, 12:30.
		"Friday at 05:11": "2027-01-01T05:11:00Z", "Friday at 15:30": "2026-12-25T15:30:00Z", "Sat 10:00": "2026-12-26T10:00:00Z", "Thursday": "2026-12-31T00:00:00Z",
		"1700000000": "2023-11-14T22:13:20Z", "10/03/2026 16:05": "2026-10-03T16:05:00Z", "2026-10-03 16:05:07": "2026-10-03T16:05:07Z", "2026-10-03T16:05:07 +01:00": "2026-10-03T15:05:07Z",
		"Oct 3, 2026 4:05 PM": "2026-10-03T16:05:00Z", "01-31": "2026-01-31T00:00:00Z", "1 Jan": "2027-01-01T00:00:00Z",
		// Unknown texts stay.
		"Someday 10:00": "Someday 10:00", "Today 25:00": "Today 25:00", "Сегодня 10:00": "Сегодня 10:00", "": "", "Today 10:00 +99:00": "Today 10:00 +99:00",
	} {
		if got, err := testRun().Apply(t.Context(), value, filters(t, []string{"fuzzytime"})); err != nil || got != want {
			t.Errorf("%q: %q, %v, want %q", value, got, err, want)
		}
	}
}

func TestSD3FinalDateOfAResult(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]string{
		"2026-10-03T16:05:07Z": "2026-10-03T16:05:07Z", "2026-10-03T16:05:07+02:00": "2026-10-03T14:05:07Z", "now": "2027-01-01T12:30:00Z",
		"Today 10:20": "2027-01-01T10:20:00Z", "2 hours ago": "2027-01-01T10:30:00Z", "no date": "", "": "",
	} {
		got, ok := ParseDate(value, testNow)
		if ok != (want != "") || ok && got.Format(time.RFC3339) != want {
			t.Errorf("%q: %s, %v, want %q", value, got, ok, want)
		}
	}
}

func FuzzDates(f *testing.F) {
	f.Add("Today at 10:20 +03:00", "dd MMM yyyy HH:mm zzz")
	f.Add("2 hours and 1 day ago", "htt MMM. d")
	f.Fuzz(func(t *testing.T, value, form string) {
		for _, date := range []func() (time.Time, bool){
			func() (time.Time, bool) { return ParseDate(value, testNow) },
			func() (time.Time, bool) { return parseForm(value, form, testNow) },
		} {
			if got, ok := date(); ok && (got.Location() != time.UTC || got.Year() < 0 || got.Year() > 10000) {
				t.Fatalf("%q as %q: %s", value, form, got)
			}
		}
	})
}
