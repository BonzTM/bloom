package http

import (
	"context"
	"encoding/csv"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const exportPath = "/api/v1/exports/activity"

// pagedActivityReader answers one page per call and can fail on a later one.
type pagedActivityReader struct {
	watches []core.PlaybackWatch
	failAt  int
	queries []core.ActivityQuery
}

func (p *pagedActivityReader) ListActivity(_ context.Context, query core.ActivityQuery) ([]core.PlaybackWatch, error) {
	p.queries = append(p.queries, query)
	if len(p.queries) == p.failAt {
		return nil, errors.New("database unavailable")
	}
	start := (len(p.queries) - 1) * query.Limit
	return p.watches[min(start, len(p.watches)):min(start+query.Limit, len(p.watches))], nil
}

func (p *pagedActivityReader) ListTimelineWatches(context.Context, core.TimelineWatchQuery) ([]core.PlaybackWatch, error) {
	return nil, nil
}

func exportWatches(count int) []core.PlaybackWatch {
	watches := make([]core.PlaybackWatch, count)
	for index := range watches {
		watches[index] = playbackHTTPWatch(time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC), core.WatchPlaying)
	}
	return watches
}

func readExport(t *testing.T, body string) [][]string {
	t.Helper()
	text, found := strings.CutPrefix(body, "\uFEFF")
	if !found {
		t.Fatalf("export does not start with a UTF-8 mark: %.20q", body)
	}
	reader := csv.NewReader(strings.NewReader(text))
	reader.FieldsPerRecord = -1
	rows, err := reader.ReadAll()
	if err != nil {
		t.Fatalf("read CSV: %v", err)
	}
	return rows
}

func TestExportActivityStreamsEveryFilteredPage(t *testing.T) {
	h := newAuthHarness(t, nil)
	reader := &pagedActivityReader{watches: exportWatches(core.MaxActivityExportPageSize + 3)}
	reader.watches[0].ItemName = `=HYPERLINK("http://evil.test","x")`
	h.server.activityReader = reader
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	recorder := h.request(t, http.MethodGet, exportPath+"?client=Web", "", cookie)
	if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "text/csv; charset=utf-8" ||
		recorder.Header().Get("Content-Disposition") != `attachment; filename="bloom-activity-2026-09-22.csv"` {
		t.Fatalf("export = %d %v", recorder.Code, recorder.Header())
	}
	rows := readExport(t, recorder.Body.String())
	if len(rows) != core.MaxActivityExportPageSize+4 || len(rows[1]) != len(activityExportColumns) {
		t.Fatalf("export has %d rows of %d columns", len(rows), len(rows[1]))
	}
	if rows[1][4] != `'=HYPERLINK("http://evil.test","x")` {
		t.Fatalf("title cell = %q", rows[1][4])
	}
	if len(reader.queries) != 2 || reader.queries[1].Client != "Web" || reader.queries[1].Before == nil {
		t.Fatalf("queries = %+v", reader.queries)
	}
	if event := h.audit.last(t); event.Action != "activity.export" || event.Result != telemetry.AuditSuccess {
		t.Fatalf("audit = %+v", event)
	}
}

func TestExportActivityRejectsPagingAndReportsAFailedStart(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.server.activityReader = &pagedActivityReader{failAt: 1}
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	for _, query := range []string{"?limit=10", "?cursor=abc", "?play_method=copy"} {
		if recorder := h.request(t, http.MethodGet, exportPath+query, "", cookie); recorder.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s = %d, want 422", query, recorder.Code)
		}
	}
	recorder := h.request(t, http.MethodGet, exportPath, "", cookie)
	if recorder.Code != http.StatusInternalServerError || recorder.Header().Get("Content-Disposition") != "" {
		t.Fatalf("failed start = %d %v", recorder.Code, recorder.Header())
	}
}

func TestStreamActivityCSVStopsAtTheRowLimitAndFailsMidway(t *testing.T) {
	t.Parallel()
	reader := &pagedActivityReader{watches: exportWatches(5)}
	server := &Server{activityReader: reader}
	query := core.ActivityQuery{Limit: 2}
	var out strings.Builder
	first, err := reader.ListActivity(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	if err = server.streamActivityCSV(t.Context(), &out, query, first, 3); err != nil {
		t.Fatal(err)
	}
	rows := readExport(t, out.String())
	if len(rows) != 5 || !strings.HasPrefix(rows[4][0], "Stopped after 3 rows.") {
		t.Fatalf("limited export = %q", rows)
	}
	// Exactly the limit is complete, not cut short.
	out.Reset()
	reader.queries = nil
	if first, err = reader.ListActivity(t.Context(), query); err != nil {
		t.Fatal(err)
	}
	if err = server.streamActivityCSV(t.Context(), &out, query, first, 5); err != nil || len(readExport(t, out.String())) != 6 {
		t.Fatalf("full export = %d rows, %v", len(readExport(t, out.String())), err)
	}
	reader.queries, reader.failAt = nil, 2
	if first, err = reader.ListActivity(t.Context(), query); err != nil {
		t.Fatal(err)
	}
	if err = server.streamActivityCSV(t.Context(), &out, query, first, 5); err == nil {
		t.Fatal("a failed page did not fail the export")
	}
}

func TestCSVCellNeutralizesFormulas(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]string{
		"Heat":              `"Heat"`,
		`Say "hi", you`:     `"Say ""hi"", you"`,
		"=1+1":              `"'=1+1"`,
		"+1":                `"'+1"`,
		"-1":                `"'-1"`,
		"@SUM(A1)":          `"'@SUM(A1)"`,
		"  =1":              `"'  =1"`,
		"\t=1":              `"' =1"`,
		"x;\t=1":            `"x;' =1"`,
		"x\r\n=1":           `"x  =1"`,
		"x;=cmd|'/c calc'!": `"x;'=cmd|'/c calc'!"`,
		"\uFF1D1":           "\"'\uFF1D1\"",
		"Spider-Man":        `"Spider-Man"`,
		"2026-09-23":        `"2026-09-23"`,
	} {
		if got := csvCell(value); got != want {
			t.Errorf("csvCell(%q) = %s, want %s", value, got, want)
		}
	}
}
