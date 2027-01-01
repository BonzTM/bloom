package http

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

type calendarStub struct {
	page   core.CalendarPage
	err    error
	viewer core.CalendarViewer
	days   core.CalendarRange
}

func (s *calendarStub) Page(_ context.Context, viewer core.CalendarViewer, days core.CalendarRange) (core.CalendarPage, error) {
	s.viewer, s.days = viewer, days
	return s.page, s.err
}

func getCalendar(t *testing.T, stub *calendarStub, query string, permissions ...core.Permission) *httptest.ResponseRecorder {
	t.Helper()
	server := &Server{logger: slog.New(slog.DiscardHandler), calendar: stub}
	recorder := httptest.NewRecorder()
	server.handleCalendar(recorder, requestWithAccount(t, http.MethodGet, "/api/v1/calendar?"+query, "", permissions...))
	return recorder
}

func TestCalendarReturnsExactWireShape(t *testing.T) {
	read := time.Date(2027, 2, 28, 23, 30, 0, 0, time.FixedZone("EST", -5*60*60))
	film := core.MetadataTitle{Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: "11", Title: "Film", Year: 2027, PosterPath: "/film.jpg"}
	show := core.MetadataTitle{Kind: core.MediaKindSeries, Provider: core.MetadataProviderTMDB, ProviderID: "12", Title: "Show"}
	stub := &calendarStub{page: core.CalendarPage{
		CalendarSummary: core.CalendarSummary{ReadAt: &read, Failure: core.CalendarUnavailable, LeftOut: 1, Skipped: 2},
		Entries: []core.CalendarEntry{
			{Day: "2027-03-01", Type: core.MetadataReleaseDigital, Title: film, ReadAt: read},
			{Day: "2027-03-02", Type: core.CalendarReleaseEpisode, Episode: 3, EpisodeName: "Reunion", Title: show, ReadAt: read},
		},
	}}
	recorder := getCalendar(t, stub, "from=2027-03-01&to=2027-03-31", core.PermissionRequestsCreate)
	want := `{"items":[{"day":"2027-03-01","release_type":"digital","kind":"movie","provider":"tmdb","provider_id":"11",` +
		`"title":"Film","year":2027,"poster_path":"/film.jpg","episode":null,"read_at":"2027-03-01T04:30:00Z"},` +
		`{"day":"2027-03-02","release_type":"episode","kind":"series","provider":"tmdb","provider_id":"12",` +
		`"title":"Show","year":0,"poster_path":"","episode":{"season_number":0,"episode_number":3,"name":"Reunion"},"read_at":"2027-03-01T04:30:00Z"}],` +
		`"truncated":false,"read_at":"2027-03-01T04:30:00Z","failure":"unavailable","left_out":1,"skipped":2}` + "\n"
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Fatalf("response = %d %s, want %s", recorder.Code, recorder.Body.String(), want)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/CalendarResponse")
	if stub.days.From != "2027-03-01" || stub.days.To != "2027-03-31" {
		t.Errorf("range = %+v", stub.days)
	}
}

func TestEmptyCalendarHasNoAgeAndNoFailure(t *testing.T) {
	recorder := getCalendar(t, &calendarStub{}, "from=2027-03-01&to=2027-03-01", core.PermissionRequestsReadOwn)
	want := `{"items":[],"truncated":false,"read_at":null,"failure":null,"left_out":0,"skipped":0}` + "\n"
	if recorder.Code != http.StatusOK || recorder.Body.String() != want {
		t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/CalendarResponse")
}

// OP-4: only a person who approves requests sees the ones of others.
func TestCalendarNamesItsViewer(t *testing.T) {
	for _, test := range []struct {
		permissions []core.Permission
		all         bool
	}{
		{[]core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsReadOwn}, false},
		{[]core.Permission{core.PermissionRequestsCreate, core.PermissionRequestsApprove}, true},
	} {
		stub := &calendarStub{}
		getCalendar(t, stub, "from=2027-03-01&to=2027-03-01", test.permissions...)
		if want := (core.CalendarViewer{AccountID: testRequestAccountID, AllRequests: test.all}); stub.viewer != want {
			t.Errorf("viewer = %+v, want %+v", stub.viewer, want)
		}
	}
}

func TestCalendarRejectsAWrongRange(t *testing.T) {
	for _, query := range []string{
		"", "from=2027-03-01", "to=2027-03-01", "from=2027-03-02&to=2027-03-01", "from=2027-01-01&to=2027-03-04",
		"from=2027-03-01&from=2027-03-02&to=2027-03-03", "from=today&to=2027-03-01", "from=2027-02-30&to=2027-03-01",
	} {
		stub := &calendarStub{}
		recorder := getCalendar(t, stub, query, core.PermissionRequestsCreate)
		if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), `"field":"from"`) || stub.viewer.AccountID != "" {
			t.Errorf("%q: response = %d %s", query, recorder.Code, recorder.Body.String())
		}
	}
}

func TestCalendarHidesAStoreFailure(t *testing.T) {
	recorder := getCalendar(t, &calendarStub{err: errors.New("database password=secret")}, "from=2027-03-01&to=2027-03-01", core.PermissionRequestsCreate)
	if recorder.Code != http.StatusInternalServerError || strings.Contains(recorder.Body.String(), "secret") {
		t.Fatalf("response = %d %s", recorder.Code, recorder.Body.String())
	}
}
