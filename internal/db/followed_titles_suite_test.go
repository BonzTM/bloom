package db_test

import (
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// The statements of the version before migration 00043, copied from it. They
// must keep working against the newer schema (AC-14).
const (
	olderFollow = `INSERT INTO title_availability_subscriptions (account_id, provider, provider_id, created_at)
		VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`
	olderUnfollow = `DELETE FROM title_availability_subscriptions
		WHERE account_id = $1 AND provider = $2 AND provider_id = $3`
	olderExists = `SELECT EXISTS (SELECT 1 FROM title_availability_subscriptions
		WHERE account_id = $1 AND provider = $2 AND provider_id = $3)`
	olderRecipients = `INSERT INTO notification_event_recipients (event_id, account_id)
		SELECT $1, subscription.account_id FROM title_availability_subscriptions AS subscription
		WHERE subscription.provider = $2 AND subscription.provider_id = $3 ON CONFLICT DO NOTHING`
)

type followStore interface {
	core.TitleSubscriptionStore
	core.FollowedTitleStore
}

type followFixture struct {
	pool      *sql.DB
	driver    config.Driver
	accounts  core.AccountStore
	titles    followStore
	requests  core.RequestWriter
	requester string
	profileID string
	at        time.Time
}

func runFollowedTitleEngineTests(t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore) {
	t.Helper()
	f := newFollowFixture(t, pool, driver, accounts)
	t.Run("AC-9 each kind is followed and told on its own", func(t *testing.T) { testFollowEachKind(t, f) })
	t.Run("AC-9 a follow without a kind counts for both", func(t *testing.T) { testFollowWithoutKind(t, f) })
	t.Run("AC-9 a choice settles the kind", func(t *testing.T) { testChooseFollowedKinds(t, f) })
	t.Run("AC-14 the older version follows and stops, and nothing is lost", func(t *testing.T) { testOlderVersionFollows(t, f) })
	t.Run("AC-14 the older version chooses followers of a number", func(t *testing.T) { testOlderVersionRecipients(t, f) })
	t.Run("two kinds of one number use two of the limit", func(t *testing.T) { testFollowLimitCountsKinds(t, f) })
	t.Run("pages are stable and belong to one account", func(t *testing.T) { testFollowedTitlePages(t, f) })
	t.Run("stored details", func(t *testing.T) { testFollowedTitleDetails(t, f) })
}

func newFollowFixture(
	t *testing.T, pool *sql.DB, driver config.Driver, accounts core.AccountStore,
) followFixture {
	t.Helper()
	at := core.NormalizeTime(time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC))
	store, err := db.NewFollowedTitleStore(pool, driver)
	if err != nil {
		t.Fatalf("NewFollowedTitleStore: %v", err)
	}
	titles, ok := store.(followStore)
	if !ok {
		t.Fatal("the followed title store cannot follow")
	}
	_, profiles, err := db.NewRequestProfileStores(pool, driver)
	if err != nil {
		t.Fatalf("NewRequestProfileStores: %v", err)
	}
	_, requests, _, _, _, err := db.NewRequestStores(pool, driver)
	if err != nil {
		t.Fatalf("NewRequestStores: %v", err)
	}
	return followFixture{
		pool: pool, driver: driver, accounts: accounts, titles: titles, requests: requests, at: at,
		requester: requestTestAccount(t, accounts, at, "follow-requester").ID,
		profileID: availabilityProfile(t, profiles, "Followed titles", false, at),
	}
}

func (f followFixture) account(t *testing.T, name string) string {
	t.Helper()
	return requestTestAccount(t, f.accounts, f.at, name).ID
}

func (f followFixture) follow(t *testing.T, accountID, providerID string, kind core.MediaKind, at time.Time) {
	t.Helper()
	err := f.titles.SubscribeTitle(t.Context(), core.TitleSubscription{
		AccountID: accountID, Provider: core.MetadataProviderTMDB, ProviderID: providerID, Kind: kind, CreatedAt: at,
	})
	if err != nil {
		t.Fatalf("SubscribeTitle(%s, %q): %v", providerID, kind, err)
	}
}

func (f followFixture) unfollow(t *testing.T, accountID, providerID string, kind core.MediaKind) {
	t.Helper()
	if err := f.titles.UnsubscribeTitle(
		t.Context(), accountID, core.MetadataProviderTMDB, providerID, kind,
	); err != nil {
		t.Fatalf("UnsubscribeTitle(%s, %q): %v", providerID, kind, err)
	}
}

func (f followFixture) list(t *testing.T, accountID string) []core.FollowedTitle {
	t.Helper()
	titles, err := f.titles.ListFollowedTitles(t.Context(), accountID, nil, 50)
	if err != nil {
		t.Fatalf("ListFollowedTitles: %v", err)
	}
	return titles
}

// wantKinds checks the list and the per-kind reads, two paths to one state.
func (f followFixture) wantKinds(t *testing.T, accountID, providerID string, want ...core.MediaKind) {
	t.Helper()
	got := make([]core.MediaKind, 0, 2)
	for _, title := range f.list(t, accountID) {
		if title.ProviderID == providerID {
			got = append(got, title.Kind)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("listed kinds of %s = %q, want %q", providerID, got, want)
	}
	for _, kind := range []core.MediaKind{core.MediaKindMovie, core.MediaKindSeries} {
		followed, err := f.titles.TitleSubscribed(t.Context(), accountID, core.MetadataProviderTMDB, providerID, kind)
		if err != nil || followed != (slices.Contains(want, kind) || slices.Contains(want, "")) {
			t.Fatalf("TitleSubscribed(%s, %s) = %t, %v; listed %q", providerID, kind, followed, err, want)
		}
	}
}

// recipients counts how often the message about a request names an account.
func (f followFixture) recipients(t *testing.T, requestID, accountID string) int {
	t.Helper()
	var count int
	err := f.pool.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM notification_event_recipients AS recipient
		JOIN notification_events AS event ON event.id = recipient.event_id
		WHERE event.request_id = $1 AND event.event_type = 'available' AND recipient.account_id = $2`,
		requestID, accountID).Scan(&count)
	if err != nil {
		t.Fatalf("read recipients: %v", err)
	}
	return count
}

// told makes both titles of a number available and reports which of the two
// messages names the account.
func (f followFixture) told(t *testing.T, accountID, providerID string) (movie, series int) {
	t.Helper()
	requests := []core.MediaRequest{
		requestFixture(t, f.requester, f.profileID, providerID, f.at),
		seriesRequestFixture(t, f.requester, f.profileID, providerID, []int{1}, f.at),
	}
	counts := make([]int, len(requests))
	for index, request := range requests {
		fulfilRequestForNotification(t, f.requests, request, f.requester, f.at)
		counts[index] = f.recipients(t, request.ID, accountID)
	}
	return counts[0], counts[1]
}

func (f followFixture) wantTold(t *testing.T, accountID, providerID string, movie, series int) {
	t.Helper()
	if gotMovie, gotSeries := f.told(t, accountID, providerID); gotMovie != movie || gotSeries != series {
		t.Fatalf("messages for %s = %d movie, %d series; want %d and %d", providerID, gotMovie, gotSeries, movie, series)
	}
}

func testFollowEachKind(t *testing.T, f followFixture) {
	t.Helper()
	for index, removed := range []core.MediaKind{core.MediaKindMovie, core.MediaKindSeries} {
		t.Run("remove "+string(removed), func(t *testing.T) {
			account := f.account(t, "follow-each-"+string(removed))
			number := strconv.Itoa(41001 + index)
			f.follow(t, account, number, core.MediaKindMovie, f.at)
			f.wantKinds(t, account, number, core.MediaKindMovie)
			f.follow(t, account, number, core.MediaKindSeries, f.at.Add(time.Minute))
			f.follow(t, account, number, core.MediaKindSeries, f.at.Add(time.Hour))
			f.wantKinds(t, account, number, core.MediaKindMovie, core.MediaKindSeries)
			f.unfollow(t, account, number, removed)
			f.unfollow(t, account, number, removed)
			if removed == core.MediaKindMovie {
				f.wantKinds(t, account, number, core.MediaKindSeries)
				f.wantTold(t, account, number, 0, 1)
				return
			}
			f.wantKinds(t, account, number, core.MediaKindMovie)
			f.wantTold(t, account, number, 1, 0)
		})
	}
}

func testFollowWithoutKind(t *testing.T, f followFixture) {
	t.Helper()
	account := f.account(t, "follow-no-kind")
	f.follow(t, account, "41010", "", f.at)
	f.wantKinds(t, account, "41010", "")
	f.follow(t, account, "41010", core.MediaKindMovie, f.at)
	f.wantKinds(t, account, "41010", "")
	f.wantTold(t, account, "41010", 1, 1)
	f.unfollow(t, account, "41010", core.MediaKindMovie)
	f.wantKinds(t, account, "41010", core.MediaKindSeries)
	// A client that names no kind follows the number, so the movie counts again.
	f.follow(t, account, "41010", "", f.at)
	f.wantKinds(t, account, "41010", core.MediaKindMovie, core.MediaKindSeries)
	f.unfollow(t, account, "41010", "")
	f.wantKinds(t, account, "41010")
}

func testChooseFollowedKinds(t *testing.T, f followFixture) {
	t.Helper()
	account, other := f.account(t, "follow-choose"), f.account(t, "follow-choose-other")
	choose := func(accountID string, kinds ...core.MediaKind) error {
		return f.titles.ChooseFollowedKinds(t.Context(), accountID, core.MetadataProviderTMDB, "41020", kinds)
	}
	if err := choose(account, core.MediaKindMovie); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("choose before following = %v, want ErrNotFound", err)
	}
	f.wantKinds(t, account, "41020")
	f.follow(t, account, "41020", "", f.at)
	if err := choose(other, core.MediaKindMovie); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("choose for another account = %v, want ErrNotFound", err)
	}
	if err := choose(account); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("choose nothing = %v, want ErrInvalidArgument", err)
	}
	f.wantKinds(t, account, "41020", "")
	if err := choose(account, core.MediaKindMovie, core.MediaKindSeries); err != nil {
		t.Fatalf("choose both: %v", err)
	}
	f.wantKinds(t, account, "41020", core.MediaKindMovie, core.MediaKindSeries)
	for _, title := range f.list(t, account) {
		if !title.FollowedAt.Equal(f.at) {
			t.Errorf("%s followed at %v, want the first time %v", title.Kind, title.FollowedAt, f.at)
		}
	}
	if err := choose(account, core.MediaKindSeries); err != nil {
		t.Fatalf("choose the series: %v", err)
	}
	f.wantKinds(t, account, "41020", core.MediaKindSeries)
}

func (f followFixture) older(t *testing.T, query, accountID, providerID string) {
	t.Helper()
	args := []any{accountID, "tmdb", providerID}
	if query == olderFollow {
		args = append(args, availabilityFixture{driver: f.driver}.stamp(f.at))
	}
	execTestSQL(t, f.pool, query, args...)
}

func testOlderVersionFollows(t *testing.T, f followFixture) {
	t.Helper()
	account := f.account(t, "follow-older")
	f.follow(t, account, "41030", core.MediaKindMovie, f.at)
	f.follow(t, account, "41030", core.MediaKindSeries, f.at)
	f.follow(t, account, "41031", core.MediaKindSeries, f.at)
	f.follow(t, account, "41032", core.MediaKindMovie, f.at)
	for _, number := range []string{"41030", "41031", "41032"} {
		var exists bool
		if err := f.pool.QueryRowContext(t.Context(), olderExists, account, "tmdb", number).Scan(&exists); err != nil || !exists {
			t.Fatalf("the older version sees %s = %t, %v", number, exists, err)
		}
	}
	f.older(t, olderFollow, account, "41031")
	f.older(t, olderFollow, account, "41033")
	f.older(t, olderUnfollow, account, "41032")
	f.older(t, olderUnfollow, account, "41030")
	f.older(t, olderFollow, account, "41030")
	// After the second upgrade: kept, kept, gone, and two that need an answer.
	f.wantKinds(t, account, "41031", core.MediaKindSeries)
	f.wantKinds(t, account, "41032")
	f.wantKinds(t, account, "41033", "")
	f.wantKinds(t, account, "41030", "")
	f.wantTold(t, account, "41033", 1, 1)
}

// The lookup of the older version, on events of a movie and of a series. It knows
// no kinds, so it chooses everybody who follows the number. That the older version
// then sends the messages needs its binary, which the proof of the change ran.
func testOlderVersionRecipients(t *testing.T, f followFixture) {
	t.Helper()
	const number = "41035"
	accounts := map[string]string{"none": f.account(t, "older-told-none")}
	for name, kind := range map[string]core.MediaKind{
		"movie": core.MediaKindMovie, "series": core.MediaKindSeries, "no kind": "",
	} {
		accounts[name] = f.account(t, "older-told-"+strings.ReplaceAll(name, " ", "-"))
		f.follow(t, accounts[name], number, kind, f.at)
	}
	for _, request := range []core.MediaRequest{
		requestFixture(t, f.requester, f.profileID, number, f.at),
		seriesRequestFixture(t, f.requester, f.profileID, number, []int{1}, f.at),
	} {
		fulfilRequestForNotification(t, f.requests, request, f.requester, f.at)
		var eventID string
		if err := f.pool.QueryRowContext(t.Context(), `SELECT id FROM notification_events
			WHERE request_id = $1 AND event_type = 'available'`, request.ID).Scan(&eventID); err != nil {
			t.Fatalf("read the available event: %v", err)
		}
		// Only the older lookup below may choose anybody.
		execTestSQL(t, f.pool, "DELETE FROM notification_event_recipients WHERE event_id = $1", eventID)
		execTestSQL(t, f.pool, olderRecipients, eventID, "tmdb", number)
		for name, accountID := range accounts {
			want := 1
			if name == "none" {
				want = 0
			}
			if got := f.recipients(t, request.ID, accountID); got != want {
				t.Errorf("the older version chooses the follower of %q %d times for the %s, want %d", name, got, request.Kind, want)
			}
		}
	}
}

func testFollowLimitCountsKinds(t *testing.T, f followFixture) {
	t.Helper()
	account := f.account(t, "follow-limit")
	for index := 1; index < core.MaxTitleSubscriptions; index++ {
		f.older(t, olderFollow, account, strconv.Itoa(index))
	}
	followLast := func(kind core.MediaKind) error {
		return f.titles.SubscribeTitle(t.Context(), core.TitleSubscription{
			AccountID: account, Provider: core.MetadataProviderTMDB, ProviderID: "900", Kind: kind, CreatedAt: f.at,
		})
	}
	both := []core.MediaKind{core.MediaKindMovie, core.MediaKindSeries}
	if err := followLast(core.MediaKindMovie); err != nil {
		t.Fatalf("follow title 500: %v", err)
	}
	if err := followLast(core.MediaKindSeries); !errors.Is(err, core.ErrTitleSubscriptionLimit) {
		t.Fatalf("follow title 501 = %v, want the limit", err)
	}
	if err := f.titles.ChooseFollowedKinds(
		t.Context(), account, core.MetadataProviderTMDB, "1", both,
	); !errors.Is(err, core.ErrTitleSubscriptionLimit) {
		t.Fatalf("choose both at the limit = %v, want the limit", err)
	}
	if err := followLast(core.MediaKindMovie); err != nil {
		t.Fatalf("follow a followed title at the limit: %v", err)
	}
	f.unfollow(t, account, "2", "")
	if err := followLast(core.MediaKindSeries); err != nil {
		t.Fatalf("follow after making room: %v", err)
	}
}

func testFollowedTitlePages(t *testing.T, f followFixture) {
	t.Helper()
	account, other := f.account(t, "follow-pages"), f.account(t, "follow-pages-other")
	f.follow(t, account, "41050", core.MediaKindMovie, f.at)
	f.follow(t, account, "41050", core.MediaKindSeries, f.at)
	f.follow(t, account, "41052", "", f.at)
	f.follow(t, account, "41051", core.MediaKindSeries, f.at)
	f.follow(t, account, "41053", core.MediaKindMovie, f.at.Add(time.Minute))
	f.follow(t, other, "41059", core.MediaKindMovie, f.at)
	want := []string{"41053 movie", "41050 movie", "41050 series", "41051 series", "41052 "}
	got := make([]string, 0, len(want))
	var after *core.FollowedTitleCursor
	for range len(want) + 1 {
		page, err := f.titles.ListFollowedTitles(t.Context(), account, after, 1)
		if err != nil {
			t.Fatalf("ListFollowedTitles: %v", err)
		}
		if len(page) == 0 {
			break
		}
		got = append(got, page[0].ProviderID+" "+string(page[0].Kind))
		after = &core.FollowedTitleCursor{FollowedAt: page[0].FollowedAt, ProviderID: page[0].ProviderID, Kind: page[0].Kind}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("pages = %q, want %q", got, want)
	}
	if titles := f.list(t, other); len(titles) != 1 || titles[0].ProviderID != "41059" {
		t.Fatalf("the other account sees %+v", titles)
	}
	for _, size := range []int{0, 102} {
		if _, err := f.titles.ListFollowedTitles(t.Context(), account, nil, size); !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("page size %d = %v, want ErrInvalidArgument", size, err)
		}
	}
}

func testFollowedTitleDetails(t *testing.T, f followFixture) {
	t.Helper()
	account, other := f.account(t, "follow-details"), f.account(t, "follow-details-other")
	for _, accountID := range []string{account, other} {
		f.follow(t, accountID, "41060", core.MediaKindMovie, f.at)
		f.follow(t, accountID, "41060", core.MediaKindSeries, f.at)
	}
	movie := core.MetadataTitle{
		Kind: core.MediaKindMovie, Provider: core.MetadataProviderTMDB, ProviderID: "41060",
		Title: "Élan", Year: 2026, PosterPath: "/elan.jpg",
	}
	unfollowed := movie
	unfollowed.ProviderID = "41061"
	if err := f.titles.SaveFollowedTitleDetails(
		t.Context(), account, []core.MetadataTitle{movie, unfollowed}, f.at.Add(time.Hour),
	); err != nil {
		t.Fatalf("SaveFollowedTitleDetails: %v", err)
	}
	titles := f.list(t, account)
	if len(titles) != 2 || titles[0].Title != "Élan" || titles[0].Year != 2026 || titles[0].PosterPath != "/elan.jpg" ||
		!titles[0].DetailsAt.Equal(f.at.Add(time.Hour)) {
		t.Fatalf("titles after saving = %+v", titles)
	}
	if titles[1].Title != "" || !titles[1].DetailsAt.IsZero() {
		t.Fatalf("the series took the movie's details: %+v", titles[1])
	}
	if titles := f.list(t, other); titles[0].Title != "" {
		t.Fatalf("another account's copy changed: %+v", titles[0])
	}
	movie.Title = ""
	if err := f.titles.SaveFollowedTitleDetails(
		t.Context(), account, []core.MetadataTitle{movie}, f.at,
	); !errors.Is(err, core.ErrInvalidArgument) {
		t.Fatalf("save an invalid title = %v, want ErrInvalidArgument", err)
	}
}
