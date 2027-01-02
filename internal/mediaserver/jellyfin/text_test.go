package jellyfin

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	jellyfinapi "github.com/BonzTM/bloom/internal/mediaserver/jellyfin/api"
)

const (
	goodPlayer = `{"Id":"s-good","UserId":"11111111-1111-4111-8111-111111111111","UserName":"alice","DeviceId":"good","DeviceName":"TV","Client":"App","LastActivityDate":"2026-09-23T12:00:00Z","NowPlayingItem":{"Id":"22222222-2222-4222-8222-222222222222","Name":"Pilot","Type":"Episode"},"PlayState":{}}`
	goodItem   = `{"Id":"22222222-2222-4222-8222-222222222222","Type":"Movie","Name":"Good"}`
	goodUser   = `{"Id":"44444444-4444-4444-8444-444444444444","Name":"good","Policy":{"IsAdministrator":false}}`
	goodID     = "22222222-2222-4222-8222-222222222222"
	otherID    = "33333333-3333-4333-8333-333333333333"
)

func answering(t *testing.T, body string) *Client {
	t.Helper()
	return newTransportClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(http.StatusOK, body), nil
	}))
}

var longText = strings.Repeat("x", 1<<20)

func TestBadTextOfASessionKeepsItsPlay(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		`T\u0000V`: "TV", "T\xffV": "T\uFFFDV", `\nT\t\u0085V\u0096`: "T V", longText: longText[:500],
		`\"` + strings.Repeat(",", maxResponseValues+1): `"` + strings.Repeat(",", 499),
		strings.Repeat("語", 200):                        strings.Repeat("語", 166), `\u0000`: "", `\u0096\t`: "",
		strings.Repeat(" ", 500) + "Late": "Late",
		"📺 👨‍👩‍👧":                         "📺 👨‍👩‍👧", "תחנת\u200f": "תחנת\u200f", "e\u0301": "e\u0301", ` Anna's \"TV\" `: ` Anna's "TV" `,
	} {
		for _, field := range []string{`"DeviceName":"TV"`, `"Client":"App"`, `"UserName":"alice"`, `"Type":"Episode"`, `"Name":"Pilot"`} {
			name := field[strings.LastIndex(field[:strings.LastIndex(field, `":"`)], `"`):strings.LastIndex(field, `":"`)]
			bad := strings.Replace(goodPlayer, field, field[:strings.LastIndex(field, `":"`)]+`":"`+text+`"`, 1)
			listing, err := answering(t, "["+bad+","+strings.Replace(goodPlayer, `"good"`, `"other"`, 1)+"]").ListSessions(t.Context())
			if err != nil || !listing.Complete() || len(listing.Present()) != 2 {
				t.Errorf("%s %.20q: %d sessions, %v", name, text, len(listing.Present()), err)
				continue
			}
			s := listing.Present()[0]
			want := want
			if name == `"Name` && want == "" {
				want = "Episode" // The type stands for a title without anything readable.
			}
			if s.ItemName == "" || !slices.Contains([]string{s.DeviceName, s.Client, s.Username, s.ItemType, s.SeriesName, s.ItemName}, want) {
				t.Errorf("%s %.20q: session = %.300v, want %.20q", name, text, s, want)
			}
		}
	}
}

func TestPlayWithoutReadableTitleAndType(t *testing.T) {
	t.Parallel()
	record := strings.NewReplacer(`"Pilot"`, `"\u0096"`, `"Type":"Episode"`, `"Type":"\u0000"`).Replace(goodPlayer)
	listing, err := answering(t, "["+record+"]").ListSessions(t.Context())
	if err != nil || len(listing.Present()) != 1 || listing.Present()[0].ItemName != "Unknown title" {
		t.Errorf("sessions = %+v, %v, want the play with a neutral title", listing.Present(), err)
	}
	listing, err = answering(t, "["+strings.Replace(goodPlayer, `"Pilot"`, `""`, 1)+"]").ListSessions(t.Context())
	if err != nil || len(listing.Present()) != 0 || listing.Complete() {
		t.Errorf("sessions = %+v, %v, want a missing title skipped as before", listing.Present(), err)
	}
}

// A text that somebody starts to use later must be repaired too. Stream details are
// not: bad ones skip the session, as other tests require.
func TestEveryTextOfASessionIsRepaired(t *testing.T) {
	t.Parallel()
	var dto []jellyfinapi.SessionInfoDto
	if err := json.Unmarshal([]byte("["+goodPlayer+"]"), &dto); err != nil {
		t.Fatal(err)
	}
	dto[0].NowPlayingItem.SeriesName = new("")
	for _, owner := range []reflect.Value{reflect.ValueOf(&dto[0]).Elem(), reflect.ValueOf(dto[0].NowPlayingItem).Elem()} {
		for index := range owner.NumField() {
			name, field := owner.Type().Field(index).Name, owner.Field(index)
			if field.Kind() != reflect.Pointer || field.Type().Elem().Kind() != reflect.String ||
				name == "Container" || name == "Id" || name == "DeviceId" {
				continue
			}
			text := reflect.New(field.Type().Elem())
			text.Elem().SetString("a\x00\tb")
			field.Set(text)
		}
	}
	session, err := mapSession(dto[0])
	if err != nil {
		t.Fatal(err)
	}
	for index, value := 0, reflect.ValueOf(session); index < value.NumField(); index++ {
		if field := value.Field(index); field.Kind() == reflect.String && core.DisplayText(field.String()) != field.String() {
			t.Errorf("%s = %q has bad text", value.Type().Field(index).Name, field.String())
		}
	}
}

// A session with an invalid identifier is skipped, and no watch that can be its own ends
// before the resume window is over.
func TestInvalidIdentifierOfASession(t *testing.T) {
	t.Parallel()
	gone := strings.NewReplacer("s-good", "s-gone", `"good"`, `"gone"`, goodID, otherID).Replace(goodPlayer)
	for _, test := range []struct{ old, new string }{
		{`"good"`, `"go\u0000od"`},
		{`"good"`, `"good\t"`},
		{`"good"`, "\"go\xffod\""},
		{`"good"`, `"` + strings.Repeat("x", 1025) + `"`},
		{"s-good", `s\u0000`},
		{"11111111-1111-4111-8111-111111111111", "zz"},
		{goodID, `zz\u0000`},
		{`"Type":"Episode"`, `"Type":"Episode","SeriesId":"zz"`},
	} {
		tracker, err := core.NewPlaybackTracker("server", core.PlaybackTrackerConfig{MissedPolls: 1, ResumeWindow: 5 * time.Minute}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
		pollTracker(t, tracker, "["+goodPlayer+","+gone+"]", now)
		bad := "[" + strings.Replace(goodPlayer, test.old, test.new, 1) + "]"
		ended := make([]string, 0, 3)
		for _, after := range []time.Duration{time.Second, 5 * time.Minute, 5*time.Minute + time.Second} {
			ended = append(ended, strings.Join(pollTracker(t, tracker, bad, now.Add(after)), "+"))
		}
		want := []string{"gone", "", "good"}
		if strings.Contains(test.new, "zz") {
			want = []string{"", "", "gone+good"} // It can be either one.
		}
		if !slices.Equal(ended, want) {
			t.Errorf("%.30q: ended %q, want %q", test.new, ended, want)
		}
	}
}

func pollTracker(t *testing.T, tracker *core.PlaybackTracker, body string, now time.Time) (ended []string) {
	t.Helper()
	listing, err := answering(t, body).ListSessions(t.Context())
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	mutations, err := tracker.ObserveListing(now, core.WatchSourcePoll, listing, core.NewID)
	if err != nil {
		t.Fatalf("ObserveListing: %v", err)
	}
	for _, mutation := range mutations {
		if mutation.CloseReason != "" {
			ended = append(ended, mutation.Watch.DeviceID)
		}
	}
	slices.Sort(ended)
	return ended
}

func TestInvalidIdentifierOfAUser(t *testing.T) {
	t.Parallel()
	const policy = `,"Policy":{"IsAdministrator":false}}`
	for _, record := range []string{
		`{"Id":"` + otherID + `","Name":"go\u0000od"` + policy,
		`{"Id":"` + otherID + `","Name":"go` + "\xff" + `od"` + policy,
		`{"Id":"` + otherID + `","Name":"good\t"` + policy,
		`{"Id":"` + otherID + `","Name":"` + longText + `"` + policy,
		`{"Id":"zz","Name":"good"` + policy,
		`{"Id":"zz","Name":"other"` + policy,
	} {
		client := answering(t, "["+record+","+goodUser+"]")
		users, err := client.ListUsers(t.Context())
		if err != nil || len(users) != 1 {
			t.Errorf("%.90q: ListUsers = %+v, %v, want the good user", record, users, err)
		}
		managed, err := client.ListManagedUsers(t.Context())
		if err != nil || len(managed.Users) != 1 || managed.Skipped != 1 || managed.ProvesNameAbsent("nobody") {
			t.Errorf("%.90q: ListManagedUsers = %+v, %v", record, managed, err)
		}
		if _, found, err := client.FindUserByName(t.Context(), "good"); found || err == nil {
			t.Errorf("%.90q: FindUserByName = %t, %v, want no proof that it is the only one", record, found, err)
		}
		if _, found, err := client.FindUserByName(t.Context(), "nobody"); found || err == nil {
			t.Errorf("%.90q: FindUserByName = %t, %v, want no proof", record, found, err)
		}
	}
}

func TestBadTextAndIdentifiersInTheCatalog(t *testing.T) {
	t.Parallel()
	for record, want := range map[string]string{
		`{"Id":"` + otherID + `","Type":"Mo\u0000vie","Name":"Fi\u0000lm","SeriesName":"S\u0000"}`:                "Film",
		`{"Id":"` + otherID + `","Type":"Movie","Name":"Fi` + "\xff" + `lm"}`:                                     "Fi\uFFFDlm",
		`{"Id":"` + otherID + `","Type":"Movie","Name":"Film","Genres":["Drama","Dra\u0000ma","Drama","\u0000"]}`: "Film",
		`{"Id":"` + otherID + `","Type":"Movie","Name":"Fi\tlm"}`:                                                 "", // As before, so that the operator corrects it.
		`{"Id":"` + otherID + `","Type":"Movie","Name":"` + longText + `"}`:                                       "",
		`{"Id":"` + otherID + `","Type":"Movie","Name":"Film","ParentId":"zz"}`:                                   "",
		`{"Id":"zz\u0000","Type":"Movie","Name":"Film"}`:                                                          "",
	} {
		page, err := answering(t, `{"TotalRecordCount":2,"Items":[`+goodItem+`,`+record+`]}`).CatalogItems(t.Context(), "library", 0, core.CatalogPageSize)
		if err != nil || page.Consumed() != 2 || len(page.Items) == 0 || (len(page.Items) == 2) != (want != "") {
			t.Errorf("%.90q: %d items, rejected %.200v, %v", record, len(page.Items), page.Rejected, err)
			continue
		}
		if want == "" {
			continue
		}
		if item := page.Items[1]; item.Name != want || item.ItemType != "Movie" || len(item.Genres) > 1 || !item.ValidUpstream() {
			t.Errorf("%.90q: item = %+v", record, item)
		}
	}
	many := make([]string, 200_000)
	for index := range many {
		many[index] = strconv.Itoa(index)
	}
	// Comparing all of them takes half a minute, and stopping at the limit no time at all.
	started := time.Now()
	if _, err := mapCatalogItem(jellyfinapi.BaseItemDto{Genres: &many}, "library"); err == nil || time.Since(started) > 10*time.Second {
		t.Errorf("200,000 genres took %s, %v, want a quick refusal", time.Since(started), err)
	}
	wanted := []string{goodID, otherID}
	for record, complete := range map[string]bool{`{"Id":"zz"}`: false, `{"Id":"` + otherID + `","ParentId":"zz"}`: false, `{"Id":"` + otherID + `"}`: true} {
		listing, err := answering(t, `{"Items":[`+goodItem+`,`+record+`]}`).CatalogItemIDs(t.Context(), wanted)
		if err != nil || listing.Complete() != complete || complete && !slices.Equal(listing.Present(), wanted) {
			t.Errorf("%s: CatalogItemIDs = %v, complete %t, %v", record, listing.Present(), listing.Complete(), err)
		}
	}
}

func TestBadTextOfAHistoryRow(t *testing.T) {
	t.Parallel()
	for cells, want := range map[string]string{
		`"user","item","Movie","Fi\u0000lm","DirectPlay","App","T\tV"`:           "T V",
		`"user","item","Movie","Film","DirectPlay","App","` + longText + `"`:     longText[:500],
		"\"user\",\"item\",\"Movie\",\"Film\",\"DirectPlay\",\"App\",\"T\xffV\"": "T\uFFFDV",
		`"us\u0000er","item","Movie","Film","DirectPlay","App","TV"`:             "",
		"\"us\xffer\",\"item\",\"Movie\",\"Film\",\"DirectPlay\",\"App\",\"TV\"": "",
	} {
		page, err := answering(t, `{"colums":["rowid","DateCreated","UserId","ItemId","ItemType","ItemName","PlaybackMethod","ClientName","DeviceName","PlayDuration"],"message":"","results":[[1,"2026-09-20 12:34:56",`+cells+`,1]]}`).PlaybackReporting(t.Context(), 0, core.ImportBatchSize)
		if err != nil || (len(page.Records) == 1) != (want != "") || want != "" && page.Records[0].DeviceName != want {
			t.Errorf("%.60q: %.200v, %v, want the device %.20q", cells, page.Records, err, want)
		}
	}
}

// Jellyfin writes typed JSON. An answer with another type says nothing at all.
func TestAnswerWithAWrongTypeFailsAsAWhole(t *testing.T) {
	t.Parallel()
	replace := func(record, old, new string) string {
		return "[" + record + "," + strings.Replace(record, old, new, 1) + "]"
	}
	sessions := []string{
		replace(goodPlayer, `"good"`, `7`), replace(goodPlayer, "2026-09-23T12:00:00Z", "soon"), `{}`, `["text"]`,
		replace(goodPlayer, `"11111111-1111-4111-8111-111111111111"`, `7`), "[" + strings.Repeat("{},", maxListRecords) + "{}]",
		"[" + strings.Replace(goodPlayer, `"PlayState"`, `"NowPlayingQueue":[`+strings.Repeat("{},", maxResponseValues)+`{}],"PlayState"`, 1) + "]",
	}
	for _, body := range sessions {
		if listing, err := answering(t, body).ListSessions(t.Context()); err == nil {
			t.Errorf("%.80s: ListSessions = %d sessions, want an error", body, len(listing.Present()))
		}
	}
	for _, body := range []string{replace(goodUser, `"good"`, `7`), replace(goodUser, `"44444444-4444-4444-8444-444444444444"`, `null`), replace(goodUser, `false`, `"no"`)} {
		if user, found, err := answering(t, body).FindUserByName(t.Context(), "good"); err == nil {
			t.Errorf("%s: FindUserByName = %+v, %t, want an error", body, user, found)
		}
	}
	for _, items := range []string{`[{"Id":7}]`, `[{"Id":null}]`, `[{"Id":"` + goodID + `","PremiereDate":"soon"}]`, `null`, `{}`} {
		if listing, err := answering(t, `{"Items":`+items+`}`).CatalogItemIDs(t.Context(), []string{goodID}); err == nil {
			t.Errorf("%s: CatalogItemIDs = %v, want an error", items, listing.Present())
		}
	}
}

// The operator sees each fault once an hour, with the reason and without the text.
func TestSkippedRecordsAreLoggedOnce(t *testing.T) {
	t.Parallel()
	var logs strings.Builder
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	skipLog := NewSkipLog(slog.New(slog.NewTextHandler(&logs, nil)))
	poll := func() {
		client := answering(t, "["+strings.Replace(goodPlayer, `"good"`, `"SECRET\u0000"`, 1)+"]")
		client.skipLog, client.now = skipLog, func() time.Time { return now }
		if _, err := client.ListSessions(t.Context()); err != nil {
			t.Fatal(err)
		}
		client = answering(t, `[{"Id":"`+otherID+`","Name":"SECRET\t","Policy":{"IsAdministrator":false}},`+goodUser+`]`)
		client.skipLog, client.now = skipLog, func() time.Time { return now }
		if _, err := client.ListManagedUsers(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		poll()
	}
	if got := strings.Count(logs.String(), "\n"); got != 2 || strings.Contains(logs.String(), "SECRET") ||
		!strings.Contains(logs.String(), "record=session reason=invalid_identity media_user_id=11111111-") ||
		!strings.Contains(logs.String(), "record=user reason=invalid_identity media_user_id="+otherID) {
		t.Errorf("log = %s, want two lines without the text", logs.String())
	}
	now = now.Add(time.Hour)
	if poll(); strings.Count(logs.String(), "\n") != 4 {
		t.Error("the faults are not logged again after an hour")
	}
}
