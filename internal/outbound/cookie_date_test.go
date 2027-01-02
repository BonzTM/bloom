package outbound

import (
	"testing"
	"time"
)

// RFC 6265, section 5.1.1: the parts of a date in any order, with any signs between them. The
// ones without a result are no date for a browser either.
func TestDateOfACookie(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"Sun, 06 Nov 1994 08:49:37 GMT": "1994-11-06T08:49:37Z", "Sunday, 06-Nov-94 08:49:37 GMT": "1994-11-06T08:49:37Z", "Sun Nov  6 08:49:37 1994": "1994-11-06T08:49:37Z",
		"Thu, 1 Jan 1970 00:00:00 GMT": "1970-01-01T00:00:00Z", "Thu, 01-Jan-70 00:00:00 GMT": "1970-01-01T00:00:00Z", "Thu, 01-Jan-1970 00:00:01 GMT": "1970-01-01T00:00:01Z",
		"01 Jan 69 00:00:00": "2069-01-01T00:00:00Z", "1 January 2027 7:5:3": "2027-01-01T07:05:03Z", "2027 12:30:00 feb 3": "2027-02-03T12:30:00Z",
		"Mon, 29 Feb 2028 00:00:00 UTC": "2028-02-29T00:00:00Z", "Sat, 02 Jan 2027 12:00:30 +0200": "2027-01-02T12:00:30Z", "3rd Mar 2027 01:02:03.456": "2027-03-03T01:02:03Z",
		"": "", "soon": "", "0": "", "Thu, 01 Jan 1970": "", "01 Jan 00:00:00": "", "1970 00:00:00 Jan": "", "01 Foo 1970 00:00:00": "", "31 Feb 2027 00:00:00": "", "29 Feb 2027 00:00:00": "",
		"32 Jan 2027 00:00:00": "", "00 Jan 2027 00:00:00": "", "01 Jan 2027 24:00:00": "", "01 Jan 2027 00:60:00": "", "01 Jan 2027 00:00:60": "", "01 Jan 1600 00:00:00": "",
		"01 Jan 20277 00:00:00": "", "1 Jan 2027 000:00:00": "",
	} {
		got := ""
		if date, ok := cookieDate(text); ok {
			got = date.Format(time.RFC3339)
		}
		if got != want {
			t.Errorf("%q is %q, want %q", text, got, want)
		}
	}
}
