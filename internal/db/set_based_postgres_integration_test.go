//go:build integration

package db_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

const (
	freshServerID = "89000000-0000-4000-8000-000000000001"
	smallServerID = "89000000-0000-4000-8000-000000000002"
)

// planLog has what PostgreSQL did for one connection: each statement and each plan that it used.
type planLog struct {
	mu         sync.Mutex
	statements []string
	plans      []string
}

func (l *planLog) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.statements = append(l.statements, data.SQL)
	return ctx
}

func (*planLog) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (l *planLog) notice(_ *pgconn.PgConn, notice *pgconn.Notice) {
	if _, plan, found := strings.Cut(notice.Message, "plan:"); found {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.plans = append(l.plans, plan)
	}
}

func (l *planLog) take() (statements, plans []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	statements, plans = l.statements, l.plans
	l.statements, l.plans = nil, nil
	return statements, plans
}

// openWithPlans opens a pool with one connection that reports its plans.
func openWithPlans(t *testing.T, dsn string) (*sql.DB, *planLog) {
	t.Helper()
	parsed, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	log := &planLog{}
	parsed.Tracer, parsed.OnNotice = log, log.notice
	pool := stdlib.OpenDB(*parsed, stdlib.OptionAfterConnect(func(ctx context.Context, connection *pgx.Conn) error {
		_, execErr := connection.Exec(ctx, `LOAD 'auto_explain'; SET auto_explain.log_min_duration = 0;
SET auto_explain.log_format = 'json'; SET auto_explain.log_level = 'notice'`)
		return execErr
	}))
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	return pool, log
}

// newFreshLibrary has a library that arrived after the last statistics, and nothing makes new
// ones. They are from a time with one small server, as after the first sync of a second one, or
// there are none at all, as after the first sync or a restore.
func newFreshLibrary(t *testing.T, hasOldStatistics bool) string {
	t.Helper()
	dsn := os.Getenv("BLOOM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BLOOM_TEST_POSTGRES_DSN not set; skipping live PostgreSQL test")
	}
	dsn = ownSchema(t, dsn, "fresh")
	pool, err := db.Open(t.Context(), config.DatabaseConfig{Driver: config.DriverPostgres, DSN: dsn, MaxOpenConns: 1}, discardLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pool.Close() }()
	if err = db.Migrate(t.Context(), pool, config.DriverPostgres); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	createCatalogServer(t, pool, config.DriverPostgres, smallServerID, "Small", now)
	createCatalogServer(t, pool, config.DriverPostgres, freshServerID, "Fresh", now)
	for _, table := range []string{"library_items", "library_item_genres", "watches"} {
		execTestSQL(t, pool, "ALTER TABLE "+table+" SET (autovacuum_enabled = false)")
	}
	seedFreshLibrary(t, pool, smallServerID, 5, now)
	if hasOldStatistics {
		execTestSQL(t, pool, "ANALYZE")
	}
	seedFreshLibrary(t, pool, freshServerID, 50, now)
	return dsn
}

// seedFreshLibrary adds so many series with 40 episodes each, 20 times as many movies, and two
// watches of each movie and each episode. Only a series and a movie have genres.
func seedFreshLibrary(t *testing.T, pool *sql.DB, serverID string, series int, now time.Time) {
	t.Helper()
	items := func(count int, library, itemType, seriesID string) {
		execTestSQL(t, pool, fmt.Sprintf(`INSERT INTO library_items
(media_server_id, item_id, library_id, item_type, name, series_id, first_seen_at, last_seen_at, updated_at)
SELECT $1, lower('%[2]s') || '-' || n, '%[1]s', '%[2]s', '%[2]s ' || n, %[3]s, $2, $2, $2 FROM generate_series(1, %[4]d) AS n`,
			library, itemType, seriesID, count), serverID, now)
	}
	items(series, "tv", "Series", "''")
	items(series*40, "tv", "Episode", fmt.Sprintf("'series-' || (n %% %d + 1)", series))
	items(series*20, "movies", "Movie", "''")
	execTestSQL(t, pool, `INSERT INTO library_item_genres (media_server_id, item_id, genre)
SELECT media_server_id, item_id, genre FROM library_items CROSS JOIN (VALUES ('Comedy'), ('Drama')) AS genres (genre)
WHERE media_server_id = $1 AND item_type IN ('Series', 'Movie')`, serverID)
	execTestSQL(t, pool, `INSERT INTO watches
(id, media_server_id, media_user_id, username, device_id, device_name, client, server_session_id, item_id, item_name,
 item_type, series_name, library_id, library_name, play_method, state, started_at, last_seen_at, ended_at, active_seconds,
 last_position_ms, source, created_at, updated_at)
SELECT md5($1 || item_id || n)::uuid::text, media_server_id, 'user-' || n, 'u', 'd', 'd', 'c', item_id || n, item_id, name, item_type, series_id,
 '', '', 'direct_play', 'stopped', $2::timestamptz - n * interval '1 day', $2, $2, 60, 0, 'poll', $2, $2
FROM library_items CROSS JOIN generate_series(1, 2) AS n WHERE media_server_id = $1 AND item_type <> 'Series'`, serverID, now)
}

// planNode is the part of a plan that says what PostgreSQL does, and for what.
type planNode struct {
	Type         string     `json:"Node Type"`
	Relation     string     `json:"Relation Name"`
	Index        string     `json:"Index Name"`
	CTE          string     `json:"CTE Name"`
	Relationship string     `json:"Parent Relationship"`
	Plans        []planNode `json:"Plans"`
}

func readPlans(t *testing.T, texts []string) []planNode {
	t.Helper()
	nodes := make([]planNode, 0, len(texts))
	for _, text := range texts {
		var plan struct{ Plan planNode }
		if err := json.Unmarshal([]byte(text), &plan); err != nil {
			t.Fatalf("read a plan: %v in %s", err, text)
		}
		nodes = append(nodes, plan.Plan)
	}
	return nodes
}

// repeated returns what a nested loop reads once for each row of its other side. The few
// exclusions and media servers do not count, and a subquery is no part of the join.
func (n planNode) repeated() []string {
	var found []string
	for _, child := range n.Plans {
		if n.Type == "Nested Loop" && child.Relationship == "Inner" {
			found = append(found, child.sources()...)
		}
		found = append(found, child.repeated()...)
	}
	return found
}

func (n planNode) sources() []string {
	var found []string
	if name := n.Relation + n.CTE; name != "" && name != "media_server_exclusions" && name != "media_servers" {
		found = append(found, name)
	}
	for _, child := range n.Plans {
		if child.Relationship != "SubPlan" && child.Relationship != "InitPlan" {
			found = append(found, child.sources()...)
		}
	}
	return found
}

func (n planNode) indexesOf(relation string) []string {
	var found []string
	if n.Relation == relation {
		found = append(found, n.Type+" "+n.Index)
	}
	for _, child := range n.Plans {
		found = append(found, child.indexesOf(relation)...)
	}
	return found
}

type libraryRead struct {
	call func(context.Context) (any, error)
	want string
}

func libraryReads(t *testing.T, pool *sql.DB) map[string]libraryRead {
	t.Helper()
	catalog, err := db.NewLibraryCatalogStore(pool, config.DriverPostgres)
	if err != nil {
		t.Fatal(err)
	}
	stats, err := db.NewStatsReader(pool, config.DriverPostgres)
	if err != nil {
		t.Fatal(err)
	}
	window, err := core.NewStatsWindow(30, freshServerID, "UTC", time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	genres := func(library string) func(context.Context) (any, error) {
		return func(ctx context.Context) (any, error) {
			found, readErr := catalog.ListCatalogGenres(ctx, freshServerID, library, core.CatalogWindow{})
			return fmt.Sprintf("%+v", found), readErr
		}
	}
	read := func(query core.StatsQuery, part func(core.StatsResult) any) func(context.Context) (any, error) {
		query.Window = window
		return func(ctx context.Context) (any, error) {
			result, readErr := stats.ReadStats(ctx, query)
			return part(result), readErr
		}
	}
	plays := func(result core.StatsResult) any { return result.Totals.Plays }
	titles := func(result core.StatsResult) any {
		var sum int64
		for _, title := range result.Titles {
			sum += title.Plays
		}
		return fmt.Sprint(len(result.Titles), " titles with ", sum)
	}
	return map[string]libraryRead{
		"genres of movies": {genres("movies"), "[{Genre:Comedy Items:1000 Plays:2000 WatchSeconds:120000} {Genre:Drama Items:1000 Plays:2000 WatchSeconds:120000}]"},
		"genres of series": {genres("tv"), "[{Genre:Comedy Items:50 Plays:4000 WatchSeconds:240000} {Genre:Drama Items:50 Plays:4000 WatchSeconds:240000}]"},
		"libraries": {func(ctx context.Context) (any, error) {
			found, readErr := catalog.ListCatalogLibraries(ctx, freshServerID, core.CatalogWindow{})
			all := make([]string, 0, len(found))
			for _, one := range found {
				var plays int64
				for _, kind := range one.Types {
					plays += kind.Plays
				}
				all = append(all, fmt.Sprint(one.LibraryID, " ", plays, " ", one.UniqueUsers))
			}
			slices.Sort(all)
			return strings.Join(all, ", "), readErr
		}, "movies 2000 2, tv 4000 2"},
		"overview": {read(core.StatsQuery{Report: core.StatsReportOverview}, plays), "6000"},
		"movies":   {read(core.StatsQuery{Report: core.StatsReportTitles, TitleKind: core.StatsTitleMovie, TitleOrder: core.StatsTitleOrderPlays}, titles), "50 titles with 100"},
		"series":   {read(core.StatsQuery{Report: core.StatsReportTitles, TitleKind: core.StatsTitleSeries, TitleOrder: core.StatsTitleOrderPlays}, titles), "50 titles with 4000"},
		"user":     {read(core.StatsQuery{Report: core.StatsReportUser, MediaUserID: "user-1", UserServerID: freshServerID}, plays), "3000"},
	}
}

// Right after a sync, PostgreSQL knows nothing about the new rows. These reads still join them
// as a whole, and never walk through a large table once for each row of another one.
func TestPostgresReadsOfAFreshLibrary(t *testing.T) {
	for state, hasOldStatistics := range map[string]bool{"old statistics": true, "no statistics": false} {
		t.Run(state, func(t *testing.T) { testReadsOfAFreshLibrary(t, newFreshLibrary(t, hasOldStatistics)) })
	}
}

func testReadsOfAFreshLibrary(t *testing.T, dsn string) {
	t.Helper()
	pool, log := openWithPlans(t, dsn)
	for name, read := range libraryReads(t, pool) {
		t.Run(name, func(t *testing.T) {
			log.take()
			got, err := read.call(t.Context())
			if err != nil || fmt.Sprint(got) != read.want {
				t.Errorf("got %v, %v, want %s", got, err, read.want)
			}
			statements, plans := log.take()
			if len(plans) < 1 || !slices.Contains(statements, "begin read only") || statements[len(statements)-1] != "rollback" {
				t.Errorf("%d plans, and the statements are %q", len(plans), statements)
			}
			for _, plan := range readPlans(t, plans) {
				if again := plan.repeated(); len(again) != 0 {
					t.Errorf("a nested loop reads %q once for each row", again)
				}
			}
		})
	}
}

// The activity stops after one page, so it goes along the watches. It finds the library of each
// one by the key of its item, and does not search the whole library for it.
func TestPostgresActivityOfAFreshLibrary(t *testing.T) {
	for state, hasOldStatistics := range map[string]bool{"old statistics": true, "no statistics": false} {
		t.Run(state, func(t *testing.T) {
			pool, log := openWithPlans(t, newFreshLibrary(t, hasOldStatistics))
			activity, ok := newPlaybackTestStore(t, pool, config.DriverPostgres).(core.ActivityStore)
			if !ok {
				t.Fatal("playback store does not implement ActivityStore")
			}
			log.take()
			watches, err := activity.ListActivity(t.Context(), core.ActivityQuery{MediaServerID: freshServerID, LibraryID: "movies", Limit: 50})
			if err != nil || len(watches) != 50 {
				t.Errorf("%d watches, %v", len(watches), err)
			}
			_, plans := log.take()
			if len(plans) != 1 {
				t.Fatalf("%d plans, want one", len(plans))
			}
			if used := readPlans(t, plans)[0].indexesOf("library_items"); !slices.Contains(used, "Index Scan library_items_pkey") {
				t.Errorf("it reads the library with %q", used)
			}
		})
	}
}

// A sync or a backup can hold a lock for longer than a request waits. The read then ends with the
// request, and the one connection is free again, with its usual settings.
func TestPostgresReadOfALibraryGivesItsConnectionBack(t *testing.T) {
	dsn := newFreshLibrary(t, true)
	pool, log := openWithPlans(t, dsn)
	other, _ := openWithPlans(t, dsn)
	usual := settingsOf(t, pool)
	for name, read := range libraryReads(t, pool) {
		good := t.Run(name, func(t *testing.T) {
			lock, err := other.BeginTx(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = lock.ExecContext(t.Context(), "LOCK TABLE library_items, watches IN ACCESS EXCLUSIVE MODE"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			defer cancel()
			if _, err = read.call(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("behind a lock: %v", err)
			}
			if err = lock.Rollback(); err != nil {
				t.Fatal(err)
			}
			waitForFreeConnections(t, pool)
			if got, readErr := read.call(t.Context()); readErr != nil || fmt.Sprint(got) != read.want {
				t.Errorf("after it: %v, %v", got, readErr)
			}
			if now := settingsOf(t, pool); now != usual {
				t.Errorf("the connection has the settings %s, want %s", now, usual)
			}
		})
		if !good {
			return // A read that kept its transaction also keeps locks, and the next one would wait for them.
		}
	}
	log.take()
}

// waitForFreeConnections waits because database/sql ends the transaction of a context that is
// over in a goroutine of its own. The caller can have its error before the connection is free.
func waitForFreeConnections(t *testing.T, pool *sql.DB) {
	t.Helper()
	const limit = 10 * time.Second
	for deadline := time.Now().Add(limit); pool.Stats().InUse != 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d connections are still in use after %s", pool.Stats().InUse, limit)
		}
	}
}

func settingsOf(t *testing.T, pool *sql.DB) string {
	t.Helper()
	var settings string
	if err := pool.QueryRowContext(t.Context(), `SELECT current_setting('enable_nestloop') || ' ' || current_setting('jit') || ' ' || current_setting('transaction_read_only')`).Scan(&settings); err != nil {
		t.Fatal(err)
	}
	return settings
}
