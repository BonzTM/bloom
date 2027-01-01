package db_test

import (
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

const (
	problemMovieID  = 8_800_001
	problemSeriesID = 8_800_002
)

type problemFixture struct {
	store    core.ProblemReportStore
	accounts core.AccountStore
	pool     *sql.DB
	now      time.Time
}

func runProblemReportEngineTests(t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore) {
	t.Helper()
	store, err := db.NewProblemReportStore(pool, driver)
	if err != nil {
		t.Fatalf("NewProblemReportStore: %v", err)
	}
	f := problemFixture{store: store, accounts: accounts, pool: pool, now: core.NormalizeTime(time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC))}
	seedProblemLibrary(t, pool, driver, f.now)
	t.Run("AC-6 a report names what the library has", f.testSubjects)
	t.Run("AC-6 the same problem is open only once", f.testOpenOnce)
	t.Run("AC-6 something else can be reported twice", f.testOtherProblems)
	t.Run("AC-6 a full report says so, and stays open for handlers", f.testFullReport)
	t.Run("a stored text is checked", f.testText)
	t.Run("AC-6 reports and comments are limited for each account", f.testLimits)
	t.Run("AC-7 a list for one person has only their reports", f.testList)
	t.Run("AC-6 a new report is one message for each channel, and a resolution one for each contact", func(t *testing.T) { f.testMessages(t, driver) })
	t.Run("a comment and a resolution at the same time both succeed", func(t *testing.T) { f.testCommentWhileResolving(t, driver) })
	t.Run("a deleted account takes its reports along, and leaves its comments", f.testDeletedAccount)
}

func seedProblemLibrary(t *testing.T, pool *sql.DB, driver config.Driver, now time.Time) {
	t.Helper()
	server := createPlaybackTestServer(t, pool, driver, "Problem reports")
	store, err := db.NewLibraryCatalogStore(pool, driver)
	if err != nil {
		t.Fatalf("NewLibraryCatalogStore: %v", err)
	}
	movie := catalogSuiteItem(server.ID, "problem-movie", "Heat", now)
	movie.ItemType, movie.TMDBID = "Movie", problemMovieID
	series := catalogSuiteItem(server.ID, "problem-series", "Dark", now)
	series.ItemType, series.TMDBID = "Series", problemSeriesID
	episode := catalogSuiteItem(server.ID, "problem-episode", "Secrets", now)
	episode.ItemType, episode.SeriesID, episode.SeasonNumber, episode.IndexNumber = "Episode", series.ItemID, new(int32(1)), new(int32(3))
	sync := claimCatalogSync(t, store, server.ID, now)
	sync, err = store.CommitLibrarySyncPage(t.Context(), sync, []core.LibraryItem{movie, series, episode}, "", now)
	if err != nil {
		t.Fatalf("CommitLibrarySyncPage: %v", err)
	}
	if _, err = store.FinishLibrarySync(t.Context(), sync, now); err != nil {
		t.Fatalf("FinishLibrarySync: %v", err)
	}
}

func (f problemFixture) account(t *testing.T, name string) string {
	t.Helper()
	return requestTestAccount(t, f.accounts, f.now, "problem-"+name).ID
}

func (f problemFixture) create(t *testing.T, reporterID string, subject core.ProblemSubject, kind core.ProblemKind, at time.Time) (core.ProblemReport, error) {
	t.Helper()
	return f.store.CreateProblemReport(t.Context(), core.ProblemReport{
		ID: mustID(t), ReporterID: reporterID, Subject: subject, Problem: kind, Text: "No sound", CreatedAt: at, UpdatedAt: at,
	})
}

func movieSubject() core.ProblemSubject {
	return core.ProblemSubject{Kind: core.MediaKindMovie, ProviderID: strconv.Itoa(problemMovieID)}
}

func seriesSubject(season, episode *int) core.ProblemSubject {
	return core.ProblemSubject{Kind: core.MediaKindSeries, ProviderID: strconv.Itoa(problemSeriesID), Season: season, Episode: episode}
}

func (f problemFixture) testSubjects(t *testing.T) {
	reporter := f.account(t, "subjects")
	for name, test := range map[string]struct {
		subject core.ProblemSubject
		title   string
		field   string
	}{
		"movie":                     {movieSubject(), "Heat", ""},
		"series":                    {seriesSubject(nil, nil), "Dark", ""},
		"season":                    {seriesSubject(new(1), nil), "Dark", ""},
		"episode":                   {seriesSubject(new(1), new(3)), "Dark", ""},
		"season that is missing":    {seriesSubject(new(2), nil), "", "season"},
		"episode that is missing":   {seriesSubject(new(1), new(4)), "", "episode"},
		"episode without a season":  {seriesSubject(nil, new(3)), "", "episode"},
		"season of a movie":         {core.ProblemSubject{Kind: core.MediaKindMovie, ProviderID: "8800001", Season: new(1)}, "", "season"},
		"ID with a leading zero":    {core.ProblemSubject{Kind: core.MediaKindMovie, ProviderID: "08800001"}, "", "provider_id"},
		"ID with a sign":            {core.ProblemSubject{Kind: core.MediaKindMovie, ProviderID: "+8800001"}, "", "provider_id"},
		"title outside the library": {core.ProblemSubject{Kind: core.MediaKindMovie, ProviderID: strconv.Itoa(problemSeriesID)}, "", "provider_id"},
	} {
		created, err := f.create(t, reporter, test.subject, core.ProblemAudio, f.now)
		if test.field != "" {
			if invalid, ok := errors.AsType[*core.InvalidArgumentError](err); !ok || invalid.Field != test.field {
				t.Errorf("%s = %v, want a problem with %s", name, err, test.field)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		got, err := f.store.GetProblemReport(t.Context(), created.ID)
		if err != nil || got.Title != test.title || got.Text != "No sound" || got.ReporterID != reporter || got.ResolvedAt != nil ||
			!sameNumber(got.Subject.Season, test.subject.Season) || !sameNumber(got.Subject.Episode, test.subject.Episode) {
			t.Errorf("%s = %+v, %v", name, got, err)
		}
		f.resolve(t, created.ID)
	}
}

func sameNumber(a, b *int) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func (f problemFixture) resolve(t *testing.T, id string) {
	t.Helper()
	if err := f.store.ResolveProblemReport(t.Context(), id, f.now.Add(time.Minute)); err != nil {
		t.Fatalf("ResolveProblemReport: %v", err)
	}
}

func (f problemFixture) testOpenOnce(t *testing.T) {
	first, second := f.account(t, "first"), f.account(t, "second")
	results := make(chan error, 2)
	start := make(chan struct{})
	for _, reporter := range []string{first, second} {
		go func() {
			<-start
			_, err := f.create(t, reporter, movieSubject(), core.ProblemVideo, f.now)
			results <- err
		}()
	}
	close(start)
	a, b := <-results, <-results
	if (a == nil) == (b == nil) || !errors.Is(errors.Join(a, b), core.ErrProblemAlreadyReported) {
		t.Fatalf("two reports at once = %v and %v, want one winner", a, b)
	}
	if _, err := f.create(t, second, movieSubject(), core.ProblemSubtitles, f.now); err != nil {
		t.Fatalf("another problem with the same title: %v", err)
	}
	open, err := f.store.ListProblemReports(t.Context(), core.ProblemReportFilter{PageSize: 10})
	if err != nil || len(open) != 2 {
		t.Fatalf("open reports = %d, %v", len(open), err)
	}
	for _, report := range open {
		f.resolve(t, report.ID)
		f.resolve(t, report.ID)
	}
	again, err := f.create(t, second, movieSubject(), open[0].Problem, f.now)
	if err != nil {
		t.Fatalf("report after the resolution: %v", err)
	}
	if err := f.store.ReopenProblemReport(t.Context(), open[0].ID, f.now); !errors.Is(err, core.ErrProblemAlreadyReported) {
		t.Fatalf("reopen beside an open report = %v", err)
	}
	f.resolve(t, again.ID)
	if err := f.store.ReopenProblemReport(t.Context(), open[0].ID, f.now); err != nil {
		t.Fatalf("ReopenProblemReport: %v", err)
	}
	if got, err := f.store.GetProblemReport(t.Context(), open[0].ID); err != nil || got.ResolvedAt != nil {
		t.Fatalf("reopened = %+v, %v", got, err)
	}
	f.resolve(t, open[0].ID)
	if err := f.store.ResolveProblemReport(t.Context(), mustID(t), f.now); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("resolve an unknown report = %v", err)
	}
}

// testOtherProblems has two different problems that share the kind "other".
func (f problemFixture) testOtherProblems(t *testing.T) {
	first, second := f.account(t, "other-first"), f.account(t, "other-second")
	one, err := f.create(t, first, movieSubject(), core.ProblemOther, f.now)
	if err != nil {
		t.Fatalf("CreateProblemReport: %v", err)
	}
	f.resolve(t, one.ID)
	two, err := f.create(t, second, movieSubject(), core.ProblemOther, f.now)
	if err != nil {
		t.Fatalf("CreateProblemReport: %v", err)
	}
	if err = f.store.ReopenProblemReport(t.Context(), one.ID, f.now); err != nil {
		t.Errorf("reopen beside another problem: %v", err)
	}
	three, err := f.create(t, first, movieSubject(), core.ProblemOther, f.now)
	if err != nil {
		t.Fatalf("report beside two open ones: %v", err)
	}
	for _, id := range []string{one.ID, two.ID, three.ID} {
		f.resolve(t, id)
	}
}

func (f problemFixture) testFullReport(t *testing.T) {
	report, err := f.create(t, f.account(t, "full"), movieSubject(), core.ProblemVideo, f.now)
	if err != nil {
		t.Fatalf("CreateProblemReport: %v", err)
	}
	at := f.now
	comment := func(author, text string, handler bool) error {
		at = at.Add(time.Second)
		return f.store.AddProblemComment(t.Context(), report.ID, core.ProblemComment{
			ID: mustID(t), AuthorID: author, Text: text, CreatedAt: at, FromHandler: handler,
		})
	}
	for _, name := range []string{"full-one", "full-two"} {
		author := f.account(t, name)
		for range core.MaxProblemReportComments / 2 {
			if err = comment(author, "Still", false); err != nil {
				t.Fatalf("comment within the limit: %v", err)
			}
		}
	}
	if err = comment(report.ReporterID, "Hello?", false); !errors.Is(err, core.ErrProblemReportFull) {
		t.Errorf("comment of the reporter on a full report = %v", err)
	}
	if err = comment(f.account(t, "full-handler"), "Fixed", true); err != nil {
		t.Fatalf("comment of a handler on a full report: %v", err)
	}
	got, err := f.store.GetProblemReport(t.Context(), report.ID)
	if err != nil || len(got.Comments) != core.MaxProblemReportComments || got.CommentCount != core.MaxProblemReportComments+1 {
		t.Fatalf("full report = %d of %d comments, %v", len(got.Comments), got.CommentCount, err)
	}
	if last := got.Comments[len(got.Comments)-1]; last.Text != "Fixed" {
		t.Errorf("last comment = %q, want the newest", last.Text)
	}
	f.resolve(t, report.ID)
}

func (f problemFixture) testText(t *testing.T) {
	reporter := f.account(t, "text")
	report := core.ProblemReport{
		ID: mustID(t), ReporterID: reporter, Subject: movieSubject(), Problem: core.ProblemVideo, Text: " \x00", CreatedAt: f.now,
	}
	if _, err := f.store.CreateProblemReport(t.Context(), report); !isInvalidField(err, "text") {
		t.Errorf("report with a control character = %v", err)
	}
	report.Text = " Green picture\r\n"
	created, err := f.store.CreateProblemReport(t.Context(), report)
	if err != nil || created.Text != "Green picture" {
		t.Fatalf("report with spaces = %q, %v", created.Text, err)
	}
	comment := core.ProblemComment{ID: mustID(t), AuthorID: reporter, Text: " ", CreatedAt: f.now}
	if err = f.store.AddProblemComment(t.Context(), created.ID, comment); !isInvalidField(err, "text") {
		t.Errorf("empty comment = %v", err)
	}
	f.resolve(t, created.ID)
}

func isInvalidField(err error, field string) bool {
	invalid, ok := errors.AsType[*core.InvalidArgumentError](err)
	return ok && invalid.Field == field
}

func (f problemFixture) testLimits(t *testing.T) {
	busy, calm := f.account(t, "busy"), f.account(t, "calm")
	var last core.ProblemReport
	for range core.MaxProblemReportsPerDay {
		var err error
		if last, err = f.create(t, busy, movieSubject(), core.ProblemOther, f.now); err != nil {
			t.Fatalf("report within the limit: %v", err)
		}
		f.resolve(t, last.ID)
	}
	if _, err := f.create(t, busy, movieSubject(), core.ProblemOther, f.now); !errors.Is(err, core.ErrProblemReportLimit) {
		t.Fatalf("report beyond the limit = %v", err)
	}
	if other, err := f.create(t, calm, movieSubject(), core.ProblemOther, f.now); err != nil {
		t.Fatalf("another account: %v", err)
	} else {
		f.resolve(t, other.ID)
	}
	if later, err := f.create(t, busy, movieSubject(), core.ProblemOther, f.now.Add(25*time.Hour)); err != nil {
		t.Fatalf("a day later: %v", err)
	} else {
		f.resolve(t, later.ID)
	}
	comment := func(author string) error {
		return f.store.AddProblemComment(t.Context(), last.ID, core.ProblemComment{ID: mustID(t), AuthorID: author, Text: "Still", CreatedAt: f.now})
	}
	for range core.MaxProblemCommentsPerDay {
		if err := comment(busy); err != nil {
			t.Fatalf("comment within the limit: %v", err)
		}
	}
	if err := comment(busy); !errors.Is(err, core.ErrProblemReportLimit) {
		t.Fatalf("comment beyond the limit = %v", err)
	}
	if err := comment(calm); err != nil {
		t.Fatalf("comment of another account: %v", err)
	}
	got, err := f.store.GetProblemReport(t.Context(), last.ID)
	if err != nil || len(got.Comments) != core.MaxProblemCommentsPerDay+1 {
		t.Fatalf("comments = %d, %v", len(got.Comments), err)
	}
}

func (f problemFixture) testList(t *testing.T) {
	mia, leo := f.account(t, "list-mia"), f.account(t, "list-leo")
	at := f.now.Add(48 * time.Hour)
	mine := make([]string, 0, 3)
	for index, kind := range []core.ProblemKind{core.ProblemVideo, core.ProblemAudio, core.ProblemOther} {
		report, err := f.create(t, mia, movieSubject(), kind, at.Add(time.Duration(index)*time.Second))
		if err != nil {
			t.Fatalf("CreateProblemReport: %v", err)
		}
		mine = append(mine, report.ID)
	}
	other, err := f.create(t, leo, seriesSubject(nil, nil), core.ProblemVideo, at)
	if err != nil {
		t.Fatalf("CreateProblemReport: %v", err)
	}
	f.resolve(t, mine[0])
	for name, test := range map[string]struct {
		filter core.ProblemReportFilter
		want   []string
	}{
		"own open":  {core.ProblemReportFilter{ReporterID: mia}, []string{mine[2], mine[1]}},
		"own all":   {core.ProblemReportFilter{ReporterID: mia, IncludeResolved: true}, []string{mine[2], mine[1], mine[0]}},
		"next page": {core.ProblemReportFilter{ReporterID: mia, After: &core.ProblemReportCursor{CreatedAt: at.Add(2 * time.Second), ID: mine[2]}}, []string{mine[1]}},
		"everyone":  {core.ProblemReportFilter{}, []string{mine[2], mine[1], other.ID}},
	} {
		test.filter.PageSize = 10
		reports, err := f.store.ListProblemReports(t.Context(), test.filter)
		if err != nil || len(reports) != len(test.want) {
			t.Errorf("%s = %d reports, %v; want %d", name, len(reports), err, len(test.want))
			continue
		}
		for index, report := range reports {
			if report.ID != test.want[index] {
				t.Errorf("%s: report %d is wrong", name, index)
			}
		}
	}
	for _, id := range []string{mine[1], mine[2], other.ID} {
		f.resolve(t, id)
	}
}

func (f problemFixture) testDeletedAccount(t *testing.T) {
	gone, stays := f.account(t, "gone"), f.account(t, "stays")
	own, err := f.create(t, gone, movieSubject(), core.ProblemVideo, f.now)
	if err != nil {
		t.Fatalf("CreateProblemReport: %v", err)
	}
	other, err := f.create(t, stays, movieSubject(), core.ProblemAudio, f.now)
	if err != nil {
		t.Fatalf("CreateProblemReport: %v", err)
	}
	if err = f.store.AddProblemComment(t.Context(), other.ID, core.ProblemComment{ID: mustID(t), AuthorID: gone, Text: "Same here", CreatedAt: f.now}); err != nil {
		t.Fatalf("AddProblemComment: %v", err)
	}
	execTestSQL(t, f.pool, "DELETE FROM accounts WHERE id = $1", gone)
	if _, err = f.store.GetProblemReport(t.Context(), own.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("report of a deleted account = %v", err)
	}
	got, err := f.store.GetProblemReport(t.Context(), other.ID)
	if err != nil || len(got.Comments) != 1 || got.Comments[0].AuthorUsername != "" || got.Comments[0].Text != "Same here" {
		t.Fatalf("comment of a deleted account = %+v, %v", got.Comments, err)
	}
	f.resolve(t, other.ID)
}

// drainProblemMessages claims, and so leases, every due report message.
func drainProblemMessages(t *testing.T, store core.NotificationDeliveryStore, at time.Time) []core.NotificationDelivery {
	t.Helper()
	var result []core.NotificationDelivery
	for range 200 {
		delivery, err := store.ClaimNotificationDelivery(t.Context(), core.NotificationLease{Token: mustID(t), ExpiresAt: at.Add(time.Minute)}, at)
		if errors.Is(err, core.ErrNotFound) {
			return result
		}
		if err != nil {
			t.Fatalf("ClaimNotificationDelivery: %v", err)
		}
		// Messages of earlier tests can be due too.
		if delivery.EventType.ProblemReport() {
			result = append(result, delivery)
		}
	}
	t.Fatal("claims exceeded their bound")
	return nil
}

func (f problemFixture) testMessages(t *testing.T, driver config.Driver) {
	t.Helper()
	reader, writer, _, deliveries, recent, maintenance, err := db.NewNotificationStores(f.pool, driver)
	if err != nil {
		t.Fatalf("NewNotificationStores: %v", err)
	}
	contacts, err := db.NewAccountContactStore(f.pool, driver)
	if err != nil {
		t.Fatalf("NewAccountContactStore: %v", err)
	}
	people := map[string]string{}
	// "mentioned" turned the email off and keeps the address for requests.
	for name, choice := range map[string]core.ProblemContacts{
		"reached": {Email: true}, "chatty": {Email: true, Mention: true}, "mentioned": {Mention: true},
	} {
		people[name] = f.account(t, name)
		if err = contacts.ConfirmEmail(t.Context(), people[name], enterEmail(t, contacts, people[name], contactEmail, f.now), f.now); err != nil {
			t.Fatalf("ConfirmEmail: %v", err)
		}
		if err = errors.Join(contacts.SetDiscordID(t.Context(), people[name], contactDiscordID, f.now),
			contacts.SetProblemContacts(t.Context(), people[name], choice, f.now)); err != nil {
			t.Fatalf("set the contact: %v", err)
		}
	}
	people["silent"] = f.account(t, "silent")
	wants, chat, quiet := f.reportChannel(t, "Problem mail"), f.reportChannel(t, "Problem chat"), f.reportChannel(t, "Quiet")
	chat.Kind, quiet.ProblemReports = core.NotificationKindDiscord, false
	wants.Kind, wants.Target = core.NotificationKindEmail, "mail.example.com"
	wants.Settings = suiteEmailSettings()
	quiet.Kind = core.NotificationKindDiscord
	for _, channel := range []core.NotificationRecord{wants, chat, quiet} {
		if err = writer.CreateNotificationChannel(t.Context(), channel); err != nil {
			t.Fatalf("CreateNotificationChannel: %v", err)
		}
	}
	stored, err := reader.GetNotificationChannel(t.Context(), wants.ID)
	if err != nil || !stored.ProblemReports {
		t.Fatalf("channel = %+v, %v", stored, err)
	}
	reports := make([]core.ProblemReport, 0, len(people))
	kinds := map[string]core.ProblemKind{"reached": core.ProblemVideo, "silent": core.ProblemAudio, "chatty": core.ProblemSubtitles, "mentioned": core.ProblemOther}
	for name, reporter := range people {
		report, createErr := f.create(t, reporter, movieSubject(), kinds[name], f.now)
		if createErr != nil {
			t.Fatalf("CreateProblemReport: %v", createErr)
		}
		reports = append(reports, report)
	}
	sent := drainProblemMessages(t, deliveries, f.now)
	if len(sent) != 8 {
		t.Fatalf("messages for four reports and two channels = %d", len(sent))
	}
	for _, delivery := range sent {
		if delivery.ChannelID == quiet.ID || delivery.Personal || delivery.Payload.Title != "Heat" ||
			delivery.EventType != core.NotificationEventProblemReported || delivery.Payload.RequesterUsername != "" {
			t.Fatalf("message = %+v", delivery)
		}
		if err = deliveries.CompleteNotificationDelivery(t.Context(), delivery.ID, delivery.LeaseToken, f.now); err != nil {
			t.Fatalf("CompleteNotificationDelivery: %v", err)
		}
	}
	for _, report := range reports {
		f.resolve(t, report.ID)
		f.resolve(t, report.ID)
	}
	later := f.now.Add(2 * time.Minute)
	sent = drainProblemMessages(t, deliveries, later)
	got := make([]string, 0, len(sent))
	for _, delivery := range sent {
		if !delivery.Personal || delivery.EventType != core.NotificationEventProblemResolved {
			t.Errorf("message about the end = %+v", delivery)
		}
		got = append(got, delivery.ChannelID+delivery.RecipientID)
	}
	want := []string{
		wants.ID + people["reached"], wants.ID + people["chatty"], chat.ID + people["chatty"], chat.ID + people["mentioned"],
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("messages after two resolutions = %d, want one for each contact that a person allows", len(got))
	}
	for _, delivery := range sent {
		if err = deliveries.RescheduleNotificationDelivery(t.Context(), delivery.ID, delivery.LeaseToken, "delivery rejected", later, later, true); err != nil {
			t.Fatalf("RescheduleNotificationDelivery: %v", err)
		}
	}
	page, err := recent.ListNotificationDeliveries(t.Context(), chat.ID, nil, 3)
	if err != nil || len(page) != 3 || page[0].Status != core.NotificationFailed || page[1].Status != core.NotificationFailed ||
		page[2].Status != core.NotificationSent {
		t.Fatalf("delivery log = %+v, %v", page, err)
	}
	if count, pruneErr := maintenance.PruneNotificationDeliveries(t.Context(), later.Add(time.Hour), 100); pruneErr != nil || count < 12 {
		t.Fatalf("pruned = %d, %v; want at least 12", count, pruneErr)
	}
	for _, channel := range []core.NotificationRecord{chat, quiet} {
		if err = writer.DeleteNotificationChannel(t.Context(), channel.ID, later); err != nil {
			t.Fatalf("DeleteNotificationChannel: %v", err)
		}
	}
	audience, err := db.NewNotificationAudienceReader(f.pool, driver)
	if err != nil {
		t.Fatalf("NewNotificationAudienceReader: %v", err)
	}
	if email, emailErr := audience.PersonalNotificationEmail(t.Context(), people["mentioned"], core.RequestEventAvailable); emailErr != nil || email != contactEmail {
		t.Fatalf("address for requests without emails about reports = %q, %v", email, emailErr)
	}
	f.testReopenedReport(t, driver, deliveries, people["reached"])
	f.testLeasedMessageKeepsChannel(t, writer, deliveries, maintenance, people["silent"])
	f.testDisabledChannel(t, writer, recent, wants, people["reached"])
}

func (f problemFixture) reportChannel(t *testing.T, name string) core.NotificationRecord {
	t.Helper()
	record := notificationRecord(t, name, true, core.RequestEventFailed, f.now)
	record.ProblemReports = true
	return record
}

func (f problemFixture) testDisabledChannel(
	t *testing.T, writer core.NotificationChannelWriter, recent core.NotificationDeliveryReader, channel core.NotificationRecord, reporter string,
) {
	t.Helper()
	before, err := recent.NotificationOutboxDepth(t.Context())
	if err != nil {
		t.Fatalf("NotificationOutboxDepth: %v", err)
	}
	report, err := f.create(t, reporter, movieSubject(), core.ProblemVideo, f.now)
	if err != nil {
		t.Fatalf("CreateProblemReport: %v", err)
	}
	if depth, depthErr := recent.NotificationOutboxDepth(t.Context()); depthErr != nil || depth != before+1 {
		t.Fatalf("waiting messages = %d, %v; want %d", depth, depthErr, before+1)
	}
	channel.Enabled = false
	if err = writer.UpdateNotificationChannel(t.Context(), channel); err != nil {
		t.Fatalf("UpdateNotificationChannel: %v", err)
	}
	page, err := recent.ListNotificationDeliveries(t.Context(), channel.ID, nil, 50)
	if err != nil {
		t.Fatalf("ListNotificationDeliveries: %v", err)
	}
	stopped := slices.DeleteFunc(page, func(delivery core.NotificationDelivery) bool {
		return delivery.Payload.ReportID != report.ID
	})
	if len(stopped) != 1 || stopped[0].Status != core.NotificationFailed || stopped[0].LastError != "channel disabled" {
		t.Fatalf("log of the disabled channel = %+v", stopped)
	}
	f.resolve(t, report.ID)
	if err = writer.DeleteNotificationChannel(t.Context(), channel.ID, f.now); err != nil {
		t.Fatalf("DeleteNotificationChannel: %v", err)
	}
}

// testReopenedReport opens the report again while a worker holds the message about
// its end. The worker reads the reporter after it leased the message.
func (f problemFixture) testReopenedReport(
	t *testing.T, driver config.Driver, deliveries core.NotificationDeliveryStore, reporter string,
) {
	t.Helper()
	audience, err := db.NewNotificationAudienceReader(f.pool, driver)
	if err != nil {
		t.Fatalf("NewNotificationAudienceReader: %v", err)
	}
	report, err := f.create(t, reporter, movieSubject(), core.ProblemSubtitles, f.now)
	if err != nil {
		t.Fatalf("CreateProblemReport: %v", err)
	}
	// true says that the worker may send the message now.
	assertResolved := func(step string, messages []core.NotificationDelivery, want ...bool) {
		t.Helper()
		now, readErr := audience.ProblemReporter(t.Context(), report.ID)
		if readErr != nil || now.Email != contactEmail || now.DiscordID != "" {
			t.Fatalf("%s: reporter = %+v, %v", step, now, readErr)
		}
		got := make([]bool, 0, len(messages))
		for _, message := range messages {
			got = append(got, now.ResolvedBy(message.Payload.OccurredAt))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: messages that may go out = %v, want %v", step, got, want)
		}
	}
	claim := func(at time.Time) []core.NotificationDelivery {
		return slices.DeleteFunc(drainProblemMessages(t, deliveries, at), func(delivery core.NotificationDelivery) bool {
			return delivery.EventType != core.NotificationEventProblemResolved
		})
	}
	f.resolve(t, report.ID)
	first := claim(f.now.Add(2 * time.Minute))
	assertResolved("after the resolution", first, true)
	if err = f.store.ReopenProblemReport(t.Context(), report.ID, f.now.Add(3*time.Minute)); err != nil {
		t.Fatalf("ReopenProblemReport: %v", err)
	}
	assertResolved("after the report is open again", first, false)
	if err = f.store.ResolveProblemReport(t.Context(), report.ID, f.now.Add(150*time.Second)); err != nil {
		t.Fatalf("ResolveProblemReport: %v", err)
	}
	both := slices.Concat(first, claim(f.now.Add(150*time.Second)))
	assertResolved("after the second resolution", both, false, true)
}

func (f problemFixture) testLeasedMessageKeepsChannel(
	t *testing.T, writer core.NotificationChannelWriter, deliveries core.NotificationDeliveryStore,
	maintenance core.NotificationMaintenanceStore, reporter string,
) {
	t.Helper()
	channel := notificationRecord(t, "Leaving", true, core.RequestEventFailed, f.now)
	channel.ProblemReports = true
	if err := writer.CreateNotificationChannel(t.Context(), channel); err != nil {
		t.Fatalf("CreateNotificationChannel: %v", err)
	}
	at := f.now.Add(10 * time.Minute)
	report, err := f.create(t, reporter, movieSubject(), core.ProblemSubtitles, at)
	if err != nil {
		t.Fatalf("CreateProblemReport: %v", err)
	}
	var leased core.NotificationDelivery
	for _, delivery := range drainProblemMessages(t, deliveries, at) {
		if delivery.ChannelID == channel.ID {
			leased = delivery
		}
	}
	if err = writer.DeleteNotificationChannel(t.Context(), channel.ID, at); err != nil {
		t.Fatalf("DeleteNotificationChannel: %v", err)
	}
	reap := func() {
		if _, reapErr := maintenance.DeleteTombstonedNotificationChannels(t.Context(), at, 100); reapErr != nil {
			t.Fatalf("DeleteTombstonedNotificationChannels: %v", reapErr)
		}
	}
	reap()
	if err = deliveries.CompleteNotificationDelivery(t.Context(), leased.ID, leased.LeaseToken, at); err != nil {
		t.Fatalf("complete a message of a deleted channel: %v", err)
	}
	reap()
	assertRowCount(t, f.pool, "SELECT COUNT(*) FROM notification_channels WHERE id=$1", channel.ID, 0)
	f.resolve(t, report.ID)
}

// testCommentWhileResolving starts both for the same report many times. The comment
// locks the account of the reporter, and the message about the end refers to it.
func (f problemFixture) testCommentWhileResolving(t *testing.T, driver config.Driver) {
	t.Helper()
	const rounds = 40
	_, writer, _, deliveries, _, _, err := db.NewNotificationStores(f.pool, driver)
	if err != nil {
		t.Fatalf("NewNotificationStores: %v", err)
	}
	contacts, err := db.NewAccountContactStore(f.pool, driver)
	if err != nil {
		t.Fatalf("NewAccountContactStore: %v", err)
	}
	reporter := f.account(t, "together")
	if err = contacts.ConfirmEmail(t.Context(), reporter, enterEmail(t, contacts, reporter, contactEmail, f.now), f.now); err != nil {
		t.Fatalf("ConfirmEmail: %v", err)
	}
	mail := f.reportChannel(t, "Together")
	mail.Kind, mail.Target, mail.Settings = core.NotificationKindEmail, "mail.example.com", suiteEmailSettings()
	if err = writer.CreateNotificationChannel(t.Context(), mail); err != nil {
		t.Fatalf("CreateNotificationChannel: %v", err)
	}
	report, err := f.create(t, reporter, movieSubject(), core.ProblemVideo, f.now)
	if err != nil {
		t.Fatalf("CreateProblemReport: %v", err)
	}
	failed := 0
	for round := range rounds {
		at := f.now.Add(time.Duration(round+1) * time.Minute)
		start, results := make(chan struct{}), make(chan error, 2)
		for _, work := range []func() error{
			func() error {
				return f.store.AddProblemComment(t.Context(), report.ID, core.ProblemComment{ID: mustID(t), AuthorID: reporter, Text: "Still", CreatedAt: at})
			},
			func() error { return f.store.ResolveProblemReport(t.Context(), report.ID, at) },
		} {
			go func() { <-start; results <- work() }()
		}
		close(start)
		if err = errors.Join(<-results, <-results); err != nil {
			failed++
		}
		if err = f.store.ReopenProblemReport(t.Context(), report.ID, at); err != nil {
			t.Fatalf("ReopenProblemReport: %v", err)
		}
	}
	got, err := f.store.GetProblemReport(t.Context(), report.ID)
	if err != nil || failed != 0 || got.CommentCount != rounds {
		t.Errorf("failed rounds = %d of %d, comments = %d, %v", failed, rounds, got.CommentCount, err)
	}
	drainProblemMessages(t, deliveries, f.now)
	f.resolve(t, report.ID)
	if err = writer.DeleteNotificationChannel(t.Context(), mail.ID, f.now); err != nil {
		t.Fatalf("DeleteNotificationChannel: %v", err)
	}
}

func suiteEmailSettings() core.NotificationSettings {
	return core.NotificationSettings{
		SMTPPort: 587, TLSMode: core.NotificationTLSStartTLS, AuthMode: core.NotificationAuthPlain,
		Username: "bloom", FromAddress: "bloom@example.com", Recipients: []string{"team@example.com"},
	}
}
