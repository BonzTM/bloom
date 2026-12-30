package http

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

func TestStatsWindowParameters(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		query string
		kind  core.StatsWindowKind
		days  int
		field string
	}{
		{query: "", days: 30},
		{query: "days=7", days: 7},
		{query: "range=all", kind: core.StatsWindowAllTime, days: core.MaxStatsRangeDays},
		{query: "from=2026-09-01&to=2026-09-10&tz=Asia/Kolkata", kind: core.StatsWindowRange, days: 10},
		{query: "from=2026-09-01", field: "from"},
		{query: "from=2026-09-10&to=2026-09-01", field: "from"},
		{query: "from=yesterday&to=2026-09-01", field: "from"},
		{query: "range=forever", field: "range"},
		{query: "range=all&days=7", field: "range"},
		{query: "from=2026-09-01&to=2026-09-10&days=7", field: "range"},
		{query: "range=all&tz=Mars/Olympus", field: "tz"},
	}
	for _, test := range tests {
		t.Run(test.query, func(t *testing.T) {
			t.Parallel()
			values, err := url.ParseQuery(test.query)
			if err != nil {
				t.Fatal(err)
			}
			window, fields := statsWindow(values, "", now, nil)
			if test.field != "" {
				if !hasActivityField(fields, test.field) {
					t.Fatalf("fields = %+v, want %q", fields, test.field)
				}
				return
			}
			if len(fields) != 0 || window.Kind != test.kind || window.Days != test.days {
				t.Fatalf("window = %+v, fields %+v", window, fields)
			}
		})
	}
}

func TestStatsConcurrencyReportsUnmeasuredPlays(t *testing.T) {
	h := newAuthHarness(t, nil)
	h.stats.result = core.StatsResult{
		Concurrency: []core.StatsConcurrencyBucket{{Date: "2026-09-23", Peak: 3}}, UnmeasuredPlays: 12,
	}
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	recorder := h.request(t, http.MethodGet, "/api/v1/stats/concurrency", "", cookie)
	var response statsConcurrencyResponse
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &response) != nil {
		t.Fatalf("concurrency = %d: %s", recorder.Code, recorder.Body.String())
	}
	if len(response.Items) != 1 || response.Items[0].Peak != 3 || response.UnmeasuredPlays != 12 {
		t.Fatalf("response = %+v", response)
	}
}
