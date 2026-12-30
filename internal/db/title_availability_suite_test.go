package db_test

import (
	"database/sql"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

const (
	availabilityServerID = "8a000000-0000-4000-8000-000000000004"
	availabilityOtherID  = "8a000000-0000-4000-8000-000000000005"
)

// availabilityStore is what the request store offers beyond reads and writes.
type availabilityStore interface {
	core.MetadataRequestStateReader
	core.TitleHoldingsReader
	core.RequestCloser
	core.RequesterReader
	core.RequestAllowanceReader
	core.ProfileClaimReader
	core.RequestDispatchWriter
	core.RequestAvailabilityClaimer
}

type availabilityFixture struct {
	reader    core.RequestReader
	writer    core.RequestWriter
	store     availabilityStore
	quota     core.RequestQuotaWriter
	catalog   core.LibraryCatalogStore
	accountID string
	otherID   string
	profileID string
	copyID    string
	now       time.Time
	pool      *sql.DB
	driver    config.Driver
}

// stamp formats a time the way the engine stores it.
func (f availabilityFixture) stamp(at time.Time) any {
	if f.driver == config.DriverSQLite {
		return at.UTC().Format("2006-01-02T15:04:05.000000Z")
	}
	return at
}

func runTitleAvailabilityEngineTests(t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore) {
	t.Helper()
	f := newAvailabilityFixture(t, pool, driver, accounts)
	t.Run("availability follows the catalog", func(t *testing.T) { testAvailabilityFollowsCatalog(t, f) })
	t.Run("title copies carry both addresses", func(t *testing.T) { testTitleCopies(t, pool, driver) })
	t.Run("library copies block needless requests", func(t *testing.T) { testNeededRequests(t, f) })
	t.Run("fulfilled titles bridge to the next walk", func(t *testing.T) { testFulfilledBridge(t, f) })
	t.Run("cancel and delete", func(t *testing.T) { testCancelAndDelete(t, f) })
	t.Run("close beats a dispatch and the availability check", func(t *testing.T) { testCloseStuckRequest(t, f) })
	t.Run("profile claims agree with admission", func(t *testing.T) { testProfileClaims(t, f) })
	t.Run("a filmography is one lookup", func(t *testing.T) { testHoldingsBound(t, f) })
	t.Run("request list filters and order", func(t *testing.T) { testRequestListFilters(t, f) })
	t.Run("remaining quota", func(t *testing.T) { testRequestAllowance(t, f) })
	t.Run("availability reads indexes", func(t *testing.T) { testAvailabilityUsesIndexes(t, pool, driver) })
}

func newAvailabilityFixture(
	t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore,
) availabilityFixture {
	t.Helper()
	now := core.NormalizeTime(time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC))
	_, profiles, err := db.NewRequestProfileStores(pool, driver)
	if err != nil {
		t.Fatalf("NewRequestProfileStores: %v", err)
	}
	reader, writer, _, quota, _, err := db.NewRequestStores(pool, driver)
	if err != nil {
		t.Fatalf("NewRequestStores: %v", err)
	}
	catalog, err := db.NewLibraryCatalogStore(pool, driver)
	if err != nil {
		t.Fatalf("NewLibraryCatalogStore: %v", err)
	}
	store, ok := reader.(availabilityStore)
	if !ok {
		t.Fatal("request store lacks availability or closing")
	}
	f := availabilityFixture{
		reader: reader, writer: writer, store: store, quota: quota, catalog: catalog, now: now,
		pool: pool, driver: driver,
		accountID: requestTestAccount(t, accounts, now, "availability").ID,
		otherID:   requestTestAccount(t, accounts, now, "availability-other").ID,
	}
	f.profileID = availabilityProfile(t, profiles, "Availability HD", false, now)
	f.copyID = availabilityProfile(t, profiles, "Availability 4K", true, now)
	createCatalogServer(t, pool, driver, availabilityServerID, "Availability", now)
	createCatalogServer(t, pool, driver, availabilityOtherID, "Availability Other", now)
	return f
}

func availabilityProfile(
	t *testing.T, writer core.RequestProfileWriter, name string, separate bool, now time.Time,
) string {
	t.Helper()
	profile := core.RequestProfile{
		ID: mustID(t), Name: name, Kinds: []core.MediaKind{core.MediaKindMovie, core.MediaKindSeries},
		DownloadManagerKind: "placeholder", DownloadManagerInstance: "future", QualityProfile: "Any",
		RootFolder: "/media", SeparateCopy: separate, CreatedAt: now, UpdatedAt: now,
	}
	if err := writer.CreateRequestProfile(t.Context(), profile); err != nil {
		t.Fatalf("CreateRequestProfile: %v", err)
	}
	return profile.ID
}

func (f availabilityFixture) walk(t *testing.T, serverID string, at time.Time, items ...core.LibraryItem) {
	t.Helper()
	for index := range items {
		items[index].MediaServerID = serverID
		items[index].FirstSeenAt, items[index].LastSeenAt, items[index].UpdatedAt = at, at, at
	}
	// A claim queues every registered server, so this one may already be waiting.
	if _, err := f.catalog.RequestLibrarySync(t.Context(), serverID); err != nil && !errors.Is(err, core.ErrLibrarySyncInProgress) {
		t.Fatalf("RequestLibrarySync: %v", err)
	}
	sync := claimScheduledCatalogSync(t, f.catalog, serverID, at)
	sync, err := f.catalog.CommitLibrarySyncPage(t.Context(), sync, items, "", at)
	if err != nil {
		t.Fatalf("CommitLibrarySyncPage: %v", err)
	}
	missing, err := f.catalog.ListLibrarySyncMissingIDs(t.Context(), sync, "", core.CatalogUserDataBatchSize)
	if err != nil {
		t.Fatalf("ListLibrarySyncMissingIDs: %v", err)
	}
	if len(missing) > 0 {
		if sync, err = f.catalog.CommitLibrarySyncArchives(t.Context(), sync, missing, "", at); err != nil {
			t.Fatalf("CommitLibrarySyncArchives: %v", err)
		}
	}
	if _, err := f.catalog.FinishLibrarySync(t.Context(), sync, at.Add(time.Second)); err != nil {
		t.Fatalf("FinishLibrarySync: %v", err)
	}
}

func (f availabilityFixture) holding(t *testing.T, kind core.MediaKind, id string) core.TitleHoldings {
	t.Helper()
	title := core.MetadataTitle{Kind: kind, Provider: core.MetadataProviderTMDB, ProviderID: id, Title: "Title"}
	other := title
	other.ProviderID = "999999"
	holdings, err := f.store.TitleHoldings(t.Context(), []core.MetadataTitle{title, other})
	if err != nil {
		t.Fatalf("TitleHoldings: %v", err)
	}
	if _, found := holdings[core.MetadataKey(other)]; found {
		t.Fatal("TitleHoldings answered for a title nobody holds")
	}
	return holdings[core.MetadataKey(title)]
}

func availabilityTitle(id, itemType string, tmdbID int64) core.LibraryItem {
	return core.LibraryItem{ItemID: id, LibraryID: "library-1", ItemType: itemType, Name: id, TMDBID: tmdbID}
}

func availabilityEpisode(id, series string, season, first int32, end *int32) core.LibraryItem {
	item := availabilityTitle(id, "Episode", 0)
	item.SeriesID, item.SeasonNumber, item.IndexNumber, item.IndexNumberEnd = series, &season, &first, end
	return item
}

func testAvailabilityFollowsCatalog(t *testing.T, f availabilityFixture) {
	t.Helper()
	virtual := availabilityEpisode("av-e4", "av-series", 1, 4, nil)
	virtual.Virtual = true
	f.walk(t, availabilityServerID, f.now,
		availabilityTitle("av-movie", "Movie", 7001), availabilityTitle("av-series", "Series", 7002),
		availabilityEpisode("av-e1", "av-series", 1, 1, nil), availabilityEpisode("av-e2", "av-series", 1, 2, new(int32(3))),
		virtual, availabilityEpisode("av-s2", "av-series", 2, 1, nil),
		availabilityEpisode("av-s3", "av-series", 3, 1, new(int32(5))))
	// A second copy overlaps the first and adds one episode. In season 3 one of
	// its files lies inside the first copy's range and one reaches past it.
	f.walk(t, availabilityOtherID, f.now,
		availabilityTitle("av-series-2", "Series", 7002),
		availabilityEpisode("av2-e3", "av-series-2", 1, 3, nil), availabilityEpisode("av2-e5", "av-series-2", 1, 5, nil),
		availabilityEpisode("av2-s3-e2", "av-series-2", 3, 2, nil),
		availabilityEpisode("av2-s3-e4", "av-series-2", 3, 4, new(int32(6))))
	if got := f.holding(t, core.MediaKindMovie, "7001"); !got.HoldsMovie() {
		t.Fatalf("movie holdings = %+v", got)
	}
	if got := f.holding(t, core.MediaKindSeries, "7001"); got.Copies != 0 {
		t.Fatalf("series holdings matched a movie: %+v", got)
	}
	series := f.holding(t, core.MediaKindSeries, "7002")
	if series.Copies != 2 || series.Episodes[1] != 4 || series.Episodes[2] != 1 {
		t.Fatalf("series holdings = %+v, want episodes 1,2,3,5 of season 1", series)
	}
	if series.Episodes[3] != 6 {
		t.Fatalf("season 3 episodes = %d, want 1 through 6 once each", series.Episodes[3])
	}
	later := f.now.Add(time.Hour)
	f.walk(t, availabilityServerID, later, availabilityTitle("av-series", "Series", 7002),
		availabilityEpisode("av-e1", "av-series", 1, 1, nil))
	if got := f.holding(t, core.MediaKindMovie, "7001"); got.HoldsMovie() {
		t.Fatalf("archived movie still held: %+v", got)
	}
	if got := f.holding(t, core.MediaKindSeries, "7002"); got.Episodes[1] != 3 || got.Episodes[2] != 0 {
		t.Fatalf("archived episodes still counted: %+v", got)
	}
}

func testTitleCopies(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	reader, writer, err := db.NewMediaServerStores(pool, driver)
	if err != nil {
		t.Fatalf("NewMediaServerStores: %v", err)
	}
	at := core.NormalizeTime(time.Date(2026, 11, 20, 14, 0, 0, 0, time.UTC))
	const public = "https://watch.example.test"
	if err = writer.UpdateMediaServerPublicURL(t.Context(), availabilityServerID, public, at); err != nil {
		t.Fatalf("UpdateMediaServerPublicURL: %v", err)
	}
	if err = writer.UpdateMediaServerPublicURL(t.Context(), mustID(t), public, at); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("unknown server error = %v, want ErrNotFound", err)
	}
	if err = writer.UpdateMediaServerPublicURL(t.Context(), availabilityServerID, "ftp://x", at); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("invalid address error = %v, want ErrInvalidArgument", err)
	}
	if server, getErr := reader.GetMediaServer(t.Context(), availabilityServerID); getErr != nil || server.PublicURL != public {
		t.Fatalf("GetMediaServer = %+v, %v", server.MediaServer, getErr)
	}
	titles, err := db.NewCatalogTitleStore(pool, driver)
	if err != nil {
		t.Fatalf("NewCatalogTitleStore: %v", err)
	}
	copies, err := titles.ListTitleCopies(t.Context(), core.MediaKindSeries, 7002, core.MaxTitleCopies)
	if err != nil || len(copies) != 2 || copies[0].ItemID != "av-series" || copies[0].Server.PublicURL != public ||
		copies[0].Server.BaseURL == "" || copies[1].Server.PublicURL != "" {
		t.Fatalf("ListTitleCopies = %+v, %v", copies, err)
	}
}

func testNeededRequests(t *testing.T, f availabilityFixture) {
	t.Helper()
	at := f.now.Add(2 * time.Hour)
	f.walk(t, availabilityServerID, at,
		availabilityTitle("need-movie", "Movie", 7101), availabilityTitle("need-series", "Series", 7102),
		availabilityEpisode("need-e1", "need-series", 1, 1, nil), availabilityEpisode("need-s2e1", "need-series", 2, 1, nil))
	exempt := core.RequestAdmission{QuotaExempt: true, AiredEpisodes: map[int]int{1: 1, 2: 8}}
	create := func(request core.MediaRequest, admission core.RequestAdmission) error {
		return f.writer.CreateRequest(t.Context(), request, at, admission)
	}
	movie := requestFixture(t, f.accountID, f.profileID, "7101", at)
	if err := create(movie, exempt); !errors.Is(err, core.ErrAlreadyAvailable) {
		t.Fatalf("held movie error = %v, want ErrAlreadyAvailable", err)
	}
	complete := seriesRequestFixture(t, f.accountID, f.profileID, "7102", []int{1, 2}, at)
	if err := create(complete, exempt); !errors.Is(err, core.ErrAlreadyAvailable) {
		t.Fatalf("complete season error = %v, want ErrAlreadyAvailable", err)
	}
	partial := seriesRequestFixture(t, f.accountID, f.profileID, "7102", []int{2}, at)
	if err := create(partial, exempt); err != nil {
		t.Fatalf("partial season: %v", err)
	}
	separate := exempt
	separate.SeparateCopy = true
	second := requestFixture(t, f.accountID, f.copyID, "7101", at)
	if err := create(second, separate); err != nil {
		t.Fatalf("separate copy of a held movie: %v", err)
	}
	duplicate := requestFixture(t, f.otherID, f.copyID, "7101", at)
	if err := create(duplicate, separate); !errors.Is(err, core.ErrAlreadyExists) {
		t.Fatalf("open separate copy error = %v, want ErrAlreadyExists", err)
	}
	f.fulfil(t, second.ID, at)
	if err := create(duplicate, separate); !errors.Is(err, core.ErrAlreadyAvailable) {
		t.Fatalf("delivered separate copy error = %v, want ErrAlreadyAvailable", err)
	}
	if got := f.holding(t, core.MediaKindSeries, "7102"); got.Open[2] != core.TitleRequested {
		t.Fatalf("open request = %+v, want requested season 2", got.Open)
	}
}

func (f availabilityFixture) fulfil(t *testing.T, id string, at time.Time) {
	t.Helper()
	if err := transitionSeriesToTerminal(t, f.writer, id, f.accountID, core.RequestAvailable, at); err != nil {
		t.Fatalf("fulfil request: %v", err)
	}
}

func testFulfilledBridge(t *testing.T, f availabilityFixture) {
	t.Helper()
	at := f.now.Add(3 * time.Hour)
	request := requestFixture(t, f.accountID, f.profileID, "7201", at)
	if err := f.writer.CreateRequest(t.Context(), request, at, core.RequestAdmission{QuotaExempt: true}); err != nil {
		t.Fatalf("create: %v", err)
	}
	f.fulfil(t, request.ID, at)
	if got := f.holding(t, core.MediaKindMovie, "7201"); !got.HoldsMovie() || got.Copies != 0 {
		t.Fatalf("fulfilled title before a walk = %+v, want held", got)
	}
	f.walk(t, availabilityServerID, at.Add(time.Hour))
	if got := f.holding(t, core.MediaKindMovie, "7201"); !got.HoldsMovie() {
		t.Fatalf("one server has not walked since, but the title is gone: %+v", got)
	}
	// Other suites leave servers that never walk; this one is about its own two.
	execTestSQL(t, f.pool, "UPDATE library_syncs SET completed_walk_started_at = $1 WHERE media_server_id NOT IN ($2, $3)",
		f.stamp(at.Add(time.Hour)), availabilityServerID, availabilityOtherID)
	f.walk(t, availabilityOtherID, at.Add(time.Hour))
	if got := f.holding(t, core.MediaKindMovie, "7201"); got.HoldsMovie() {
		t.Fatalf("title absent from the catalog is still held: %+v", got)
	}
	again := requestFixture(t, f.otherID, f.profileID, "7201", at)
	if err := f.writer.CreateRequest(t.Context(), again, at, core.RequestAdmission{QuotaExempt: true}); err != nil {
		t.Fatalf("request a title that disappeared: %v", err)
	}
}

func testCancelAndDelete(t *testing.T, f availabilityFixture) {
	t.Helper()
	at := f.now.Add(5 * time.Hour)
	request := seriesRequestFixture(t, f.accountID, f.profileID, "7301", []int{1}, at)
	if err := f.writer.CreateRequest(t.Context(), request, at, core.RequestAdmission{QuotaExempt: true}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := f.store.DeleteRequest(t.Context(), request.ID); !errors.Is(err, core.ErrInvalidTransition) {
		t.Fatalf("delete pending error = %v, want ErrInvalidTransition", err)
	}
	cancelled, err := f.store.CancelRequest(t.Context(), request.ID, f.accountID, at.Add(time.Minute))
	if err != nil || cancelled.Status != core.RequestCancelled || cancelled.CancelledAt == nil ||
		cancelled.Seasons[0].Status != core.SeasonCancelled {
		t.Fatalf("CancelRequest = %+v, %v", cancelled, err)
	}
	if _, err = f.store.CancelRequest(t.Context(), request.ID, f.accountID, at); !errors.Is(err, core.ErrInvalidTransition) {
		t.Fatalf("second cancel error = %v, want ErrInvalidTransition", err)
	}
	if got := f.holding(t, core.MediaKindSeries, "7301"); len(got.Open) != 0 {
		t.Fatalf("cancelled request is still open: %+v", got)
	}
	states, err := f.store.MetadataRequestStates(t.Context(), f.accountID,
		[]core.MetadataTitle{{Kind: core.MediaKindSeries, Provider: core.MetadataProviderTMDB, ProviderID: "7301", Title: "Title"}})
	if err != nil || len(states) != 0 {
		t.Fatalf("own state after cancelling = %v, %v; want none", states, err)
	}
	if err := f.store.DeleteRequest(t.Context(), request.ID); err != nil {
		t.Fatalf("DeleteRequest: %v", err)
	}
	if _, err := f.reader.GetRequest(t.Context(), request.ID); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("deleted request error = %v, want ErrNotFound", err)
	}
}

// approvedRequest creates an approved request and claims its dispatch.
func (f availabilityFixture) approvedRequest(t *testing.T, providerID string, at time.Time) (string, string) {
	t.Helper()
	request := approvedRequestFixture(t, f.writer, f.accountID, f.profileID, providerID, at)
	token := mustID(t)
	_, err := f.store.ClaimRequestDispatch(t.Context(), request.ID, core.RequestDispatchSnapshot{
		DownloadManagerID: mustID(t), QualityProfile: "Any", RootFolder: "/media",
	}, requestDispatchLease(token, at), at)
	if err != nil {
		t.Fatalf("ClaimRequestDispatch: %v", err)
	}
	return request.ID, token
}

func testCloseStuckRequest(t *testing.T, f availabilityFixture) {
	t.Helper()
	at := f.now.Add(5 * time.Hour)
	leased, token := f.approvedRequest(t, "7501", at)
	closed, err := f.store.CloseRequest(t.Context(), leased, f.otherID, "Never released", at)
	if err != nil || closed.Status != core.RequestDeclined || closed.DecisionReason != "Never released" ||
		closed.DecidedBy != f.otherID || closed.DispatchLeaseToken != "" {
		t.Fatalf("CloseRequest = %+v, %v", closed, err)
	}
	// The worker that held the lease comes back too late, either way.
	if _, err = f.store.RecordRequestDispatch(t.Context(), leased, token, "9", at); !errors.Is(err, core.ErrInvalidTransition) {
		t.Fatalf("late dispatch error = %v, want ErrInvalidTransition", err)
	}
	if _, err = f.store.FailRequestDispatch(t.Context(), leased, token, "late", at); !errors.Is(err, core.ErrInvalidTransition) {
		t.Fatalf("late failure error = %v, want ErrInvalidTransition", err)
	}
	if got := f.holding(t, core.MediaKindMovie, "7501"); got.HoldsMovie() || len(got.Open) != 0 {
		t.Fatalf("closed title = %+v, want neither held nor open", got)
	}

	processing, token := f.approvedRequest(t, "7502", at)
	if _, err = f.store.RecordRequestDispatch(t.Context(), processing, token, "10", at); err != nil {
		t.Fatalf("RecordRequestDispatch: %v", err)
	}
	assertOneCloser(t, f, processing, at)
	if err = f.store.DeleteRequest(t.Context(), leased); err != nil {
		t.Fatalf("delete closed request: %v", err)
	}
	pending := requestFixture(t, f.accountID, f.profileID, "7503", at)
	if err = f.writer.CreateRequest(t.Context(), pending, at, core.RequestAdmission{QuotaExempt: true}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err = f.store.CloseRequest(t.Context(), pending.ID, f.otherID, "x", at); !errors.Is(err, core.ErrInvalidTransition) {
		t.Fatalf("close pending error = %v, want ErrInvalidTransition", err)
	}
}

// assertOneCloser races an approver against the availability worker: exactly
// one of them ends the request.
func assertOneCloser(t *testing.T, f availabilityFixture, id string, at time.Time) {
	t.Helper()
	results := make(chan error, 2)
	go func() {
		_, err := f.store.CloseRequest(t.Context(), id, f.otherID, "Never released", at)
		results <- err
	}()
	go func() {
		_, err := f.writer.TransitionRequest(t.Context(), id, core.RequestProcessing, core.RequestAvailable, "", "", at)
		results <- err
	}()
	first, second := <-results, <-results
	if (first == nil) == (second == nil) || !errors.Is(errors.Join(first, second), core.ErrInvalidTransition) {
		t.Fatalf("race results = %v and %v, want one winner", first, second)
	}
}

// testProfileClaims proves the form's per-profile answer matches what the
// server does with a request through each profile.
func testProfileClaims(t *testing.T, f availabilityFixture) {
	t.Helper()
	at := f.now.Add(5 * time.Hour)
	separate := requestFixture(t, f.accountID, f.copyID, "7601", at)
	create := func(request core.MediaRequest) error {
		return f.writer.CreateRequest(t.Context(), request, at, core.RequestAdmission{
			QuotaExempt: true, SeparateCopy: request.ProfileID == f.copyID,
		})
	}
	if err := create(separate); err != nil {
		t.Fatalf("create separate copy: %v", err)
	}
	title := core.MetadataTitle{Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: "7601", Title: "Title"}
	claimed := func() []string {
		claims, err := f.store.TitleProfileClaims(t.Context(), title)
		if err != nil {
			t.Fatalf("TitleProfileClaims: %v", err)
		}
		return f.holding(t, title.Kind, title.ProviderID).ClaimedProfiles(claims, 0)
	}
	if got := claimed(); !slices.Equal(got, []string{f.copyID}) {
		t.Fatalf("claimed = %v, want only the separate-copy profile", got)
	}
	if err := create(requestFixture(t, f.accountID, f.copyID, "7601", at)); !errors.Is(err, core.ErrAlreadyExists) {
		t.Fatalf("second separate copy error = %v, want ErrAlreadyExists", err)
	}
	ordinary := requestFixture(t, f.accountID, f.profileID, "7601", at)
	if err := create(ordinary); err != nil {
		t.Fatalf("ordinary profile beside an open separate copy: %v", err)
	}
	if got := claimed(); len(got) != 2 {
		t.Fatalf("claimed = %v, want both profiles", got)
	}
	f.fulfil(t, separate.ID, at)
	if got := claimed(); !slices.Contains(got, f.copyID) {
		t.Fatalf("claimed after delivery = %v, want the separate-copy profile", got)
	}
}

func testHoldingsBound(t *testing.T, f availabilityFixture) {
	t.Helper()
	titles := make([]core.MetadataTitle, 0, core.MaxTitleStates+1)
	for index := range core.MaxTitleStates + 1 {
		titles = append(titles, core.MetadataTitle{
			Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: strconv.Itoa(7503 + index), Title: "Title",
		})
	}
	holdings, err := f.store.TitleHoldings(t.Context(), titles[:core.MaxTitleStates])
	if err != nil || len(holdings[core.MetadataKey(titles[0])].Open) == 0 {
		t.Fatalf("TitleHoldings(%d) = %d answers, %v", core.MaxTitleStates, len(holdings), err)
	}
	if _, err = f.store.MetadataRequestStates(t.Context(), f.accountID, titles[:core.MaxTitleStates]); err != nil {
		t.Fatalf("MetadataRequestStates(%d): %v", core.MaxTitleStates, err)
	}
	if _, err = f.store.TitleHoldings(t.Context(), titles); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("over-limit error = %v, want ErrInvalidArgument", err)
	}
}

func testRequestListFilters(t *testing.T, f availabilityFixture) {
	t.Helper()
	at := f.now.Add(6 * time.Hour)
	movie := requestFixture(t, f.otherID, f.profileID, "7401", at)
	series := seriesRequestFixture(t, f.otherID, f.profileID, "7402", []int{1}, at.Add(time.Second))
	last := requestFixture(t, f.otherID, f.profileID, "7403", at.Add(2*time.Second))
	for _, request := range []core.MediaRequest{movie, series, last} {
		if err := f.writer.CreateRequest(t.Context(), request, at, core.RequestAdmission{QuotaExempt: true}); err != nil {
			t.Fatalf("create: %v", err)
		}
	}
	if _, err := f.store.CancelRequest(t.Context(), last.ID, f.otherID, at); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	movies, pending, cancelled, declined := core.MediaKindMovie, core.RequestPending, core.RequestCancelled, core.RequestDeclined
	from := &core.RequestCursor{CreatedAt: at.Add(-time.Second), ID: mustID(t)}
	for name, test := range map[string]struct {
		filter core.RequestListFilter
		want   []string
	}{
		"oldest first":  {core.RequestListFilter{OldestFirst: true, After: from}, []string{movie.ID, series.ID, last.ID}},
		"oldest cursor": {core.RequestListFilter{OldestFirst: true, After: &core.RequestCursor{CreatedAt: movie.CreatedAt, ID: movie.ID}}, []string{series.ID, last.ID}},
		"kind":          {core.RequestListFilter{Kind: &movies, Status: &pending, OldestFirst: true, After: from}, []string{movie.ID}},
		"cancelled":     {core.RequestListFilter{Status: &cancelled}, []string{last.ID}},
		"declined":      {core.RequestListFilter{Status: &declined}, nil},
	} {
		test.filter.RequesterID, test.filter.PageSize = f.otherID, 50
		items, err := f.reader.ListRequests(t.Context(), test.filter)
		var got []string
		for _, item := range items {
			got = append(got, item.ID)
		}
		if err != nil || !slices.Equal(got, test.want) {
			t.Fatalf("%s = %v, %v; want %v", name, got, err, test.want)
		}
	}
	requesters, err := f.store.ListRequesters(t.Context(), core.MaxRequesters)
	if err != nil || !slices.ContainsFunc(requesters, func(r core.Requester) bool { return r.AccountID == f.otherID && r.Username != "" }) {
		t.Fatalf("ListRequesters = %+v, %v", requesters, err)
	}
}

func testRequestAllowance(t *testing.T, f availabilityFixture) {
	t.Helper()
	at := f.now.Add(6 * time.Hour)
	if got, err := f.store.RequestAllowance(t.Context(), f.otherID, at); err != nil || got.Movies != nil || got.Seasons != nil {
		t.Fatalf("unlimited allowance = %+v, %v", got, err)
	}
	err := f.quota.SetAccountRequestQuota(t.Context(), core.AccountRequestQuota{AccountID: f.otherID, Quota: core.RequestQuota{
		MovieLimit: 3, MoviePeriod: time.Hour, SeasonLimit: 1, SeasonPeriod: time.Hour,
	}})
	if err != nil {
		t.Fatalf("SetAccountRequestQuota: %v", err)
	}
	got, err := f.store.RequestAllowance(t.Context(), f.otherID, at)
	// One movie counts; the cancelled one does not.
	if err != nil || got.Movies == nil || got.Movies.Remaining != 2 || got.Seasons == nil || got.Seasons.Remaining != 0 {
		t.Fatalf("allowance = %+v / %+v, %v", got.Movies, got.Seasons, err)
	}
}

func testAvailabilityUsesIndexes(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	engine, prefix := "sqlite", "EXPLAIN QUERY PLAN "
	if driver == config.DriverPostgres {
		engine, prefix = "postgres", "EXPLAIN "
	}
	source, err := os.ReadFile("queries/title_availability_" + engine + ".sql")
	if err != nil {
		t.Fatalf("read query: %v", err)
	}
	_, query, _ := strings.Cut(string(source), ":many\n")
	query = prefix + strings.ReplaceAll(query, "sqlc.arg(title_keys_json)", "'[\"movie:7001\",\"series:7002\"]'")
	plan := explainPlan(t, pool, driver, query)
	for _, index := range []string{"library_items_tmdb_idx", "library_episode_files_series_idx"} {
		if !strings.Contains(plan, index) {
			t.Errorf("plan does not use %s:\n%s", index, plan)
		}
	}
}

// explainPlan reads a query's plan with sequential scans off: the suite's
// tables are tiny, so a scan would otherwise win on cost.
func explainPlan(t *testing.T, pool *sql.DB, driver config.Driver, query string) string {
	t.Helper()
	tx, err := pool.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			t.Errorf("rollback: %v", rollbackErr)
		}
	}()
	if driver == config.DriverPostgres {
		if _, err = tx.ExecContext(t.Context(), "SET LOCAL enable_seqscan = off"); err != nil {
			t.Fatalf("disable seqscan: %v", err)
		}
	}
	return readQueryPlan(t, tx, strings.TrimSuffix(strings.TrimSpace(query), ";"))
}
