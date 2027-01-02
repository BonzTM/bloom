package db_test

import (
	"database/sql"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	"github.com/BonzTM/bloom/internal/testutil"
)

// definitionSuite is an installation without a set of definitions.
type definitionSuite struct {
	pool   *sql.DB
	driver config.Driver
	store  *db.DefinitionSetStore
	clock  *testutil.FakeClock
}

func runDefinitionEngineTests(t *testing.T, pool *sql.DB, driver config.Driver) {
	t.Helper()
	for name, test := range map[string]func(*testing.T, *definitionSuite){
		"a set is used as a whole, and the one before stays": testDefinitionsKept,
		"a failure and its wait stay after a restart":        testDefinitionsFailureStays,
		"the files of a set are read page by page":           testDefinitionsRead,
		"one process loads at a time":                        testDefinitionsLease,
	} {
		t.Run("definitions: "+name, func(t *testing.T) { test(t, newDefinitionSuite(t, pool, driver)) })
	}
}

func newDefinitionSuite(t *testing.T, pool *sql.DB, driver config.Driver) *definitionSuite {
	t.Helper()
	s := &definitionSuite{pool: pool, driver: driver, clock: testutil.NewFakeClock(time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC))}
	s.exec(t, "DELETE FROM definition_source")
	s.exec(t, "DELETE FROM definition_sets")
	store, err := db.NewDefinitionSetStore(pool, driver)
	if err != nil {
		t.Fatal(err)
	}
	s.store = store
	return s
}

func (s *definitionSuite) exec(t *testing.T, statement string) {
	t.Helper()
	if _, err := s.pool.ExecContext(t.Context(), statement); err != nil {
		t.Fatalf("%s: %v", statement, err)
	}
}

// wantTexts reads values behind the back of the store.
func (s *definitionSuite) wantTexts(t *testing.T, values map[string]string) {
	t.Helper()
	for query, want := range values {
		var value sql.NullString
		if err := s.pool.QueryRowContext(t.Context(), query).Scan(&value); err != nil || value.String != want {
			t.Errorf("%s: %q, %v, want %q", query, value.String, err, want)
		}
	}
}

func (s *definitionSuite) state(t *testing.T) core.DefinitionSourceState {
	t.Helper()
	state, err := s.store.DefinitionSource(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return state
}

// claim returns an empty token when another process has the lease.
func (s *definitionSuite) claim(t *testing.T) (token string) {
	t.Helper()
	lease := core.DefinitionLease{Token: mustID(t), ExpiresAt: s.clock.Now().Add(3 * time.Minute)}
	claimed, err := s.store.ClaimDefinitionSource(t.Context(), lease, s.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !claimed {
		return ""
	}
	return lease.Token
}

// definitionSet has one good file, and one that Bloom cannot use.
func (s *definitionSuite) definitionSet(t *testing.T, version string) core.DefinitionSet {
	t.Helper()
	date := time.Date(2026, 12, 29, 11, 12, 40, 0, time.UTC)
	return core.DefinitionSet{
		ID: mustID(t), Address: "https://sets.test/set.zip", Version: version, SHA256: strings.Repeat("a", 64),
		Date: &date, License: "The Test License", AddedAt: s.clock.Now(),
		Definitions: []core.SiteDefinition{
			{SiteID: "api", Name: "Api é", Type: "public", Format: 11, Content: []byte("id: api")},
			{SiteID: "broken", Format: 12, Problem: "line 1, file: the file is not valid YAML"},
		},
	}
}

func testDefinitionsKept(t *testing.T, s *definitionSuite) {
	t.Helper()
	for _, version := range []string{"1", "2", "3"} {
		if err := s.store.UseDefinitionSet(t.Context(), s.claim(t), s.definitionSet(t, version)); err != nil {
			t.Fatal(err)
		}
	}
	s.wantTexts(t, map[string]string{
		"SELECT version FROM definition_sets JOIN definition_source ON current_set_id = definition_sets.id":  "3",
		"SELECT version FROM definition_sets JOIN definition_source ON previous_set_id = definition_sets.id": "2",
		"SELECT COUNT(*) FROM definition_sets":                                                                   "2",
		"SELECT COUNT(*) FROM definitions":                                                                       "4",
		"SELECT address || license FROM definition_sets WHERE version = '3'":                                     "https://sets.test/set.zipThe Test License",
		"SELECT COUNT(*) FROM definition_sets WHERE published_at > '2026-12-29' AND published_at < '2026-12-30'": "2",
		"SELECT name || site_type FROM definitions WHERE site_id = 'api' AND format = 11 LIMIT 1":                "Api épublic",
		"SELECT problem FROM definitions WHERE site_id = 'broken' AND format = 12 LIMIT 1":                       "line 1, file: the file is not valid YAML",
	})
	s.checkContentIsBytes(t)
	// The same site twice refuses the new set as a whole.
	set := s.definitionSet(t, "4")
	set.Definitions = append(set.Definitions, set.Definitions[0])
	token := s.claim(t)
	if err := s.store.UseDefinitionSet(t.Context(), token, set); err == nil {
		t.Error("a set with the same site twice is accepted")
	}
	s.wantTexts(t, map[string]string{
		"SELECT COUNT(*) FROM definition_sets WHERE version = '4'":                                          "0",
		"SELECT version FROM definition_sets JOIN definition_source ON current_set_id = definition_sets.id": "3",
	})
}

// checkContentIsBytes: SQLite would also keep text in this column, and then no backup
// works. A file with a problem has an empty content.
func (s *definitionSuite) checkContentIsBytes(t *testing.T) {
	t.Helper()
	source, err := db.NewBackupSource(s.pool, s.driver, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	err = source.ReadSnapshot(t.Context(), func(snapshot core.BackupSnapshot) error {
		for _, table := range snapshot.Schema().Tables {
			if table.Name != "definitions" {
				continue
			}
			content := slices.IndexFunc(table.Columns, func(column core.BackupColumn) bool { return column.Name == "content" })
			return snapshot.ReadRecords(t.Context(), table, func(values []any) error {
				checked++
				if _, isBytes := values[content].([]byte); !isBytes {
					t.Errorf("the content is a %T", values[content])
				}
				return nil
			})
		}
		return nil
	})
	if err != nil || checked != 4 {
		t.Errorf("checked %d definitions, %v", checked, err)
	}
}

func testDefinitionsRead(t *testing.T, s *definitionSuite) {
	t.Helper()
	set := s.definitionSet(t, "1")
	if err := s.store.UseDefinitionSet(t.Context(), s.claim(t), set); err != nil {
		t.Fatal(err)
	}
	first, err := s.store.Definitions(t.Context(), set.ID, "", 1)
	if err != nil || len(first) != 1 || !reflect.DeepEqual(first[0], set.Definitions[0]) {
		t.Errorf("the first page: %+v, %v", first, err)
	}
	second, err := s.store.Definitions(t.Context(), set.ID, "api", 10)
	if err != nil || len(second) != 1 || second[0].SiteID != "broken" || second[0].Problem == "" || len(second[0].Content) != 0 {
		t.Errorf("the second page: %+v, %v", second, err)
	}
	if end, endErr := s.store.Definitions(t.Context(), set.ID, "broken", 10); endErr != nil || len(end) != 0 {
		t.Errorf("after the last one: %+v, %v", end, endErr)
	}
	if one, oneErr := s.store.Definition(t.Context(), set.ID, "api"); oneErr != nil || !reflect.DeepEqual(one, set.Definitions[0]) {
		t.Errorf("one site: %+v, %v", one, oneErr)
	}
	for _, missing := range [][2]string{{set.ID, "gone"}, {mustID(t), "api"}} {
		if _, err := s.store.Definition(t.Context(), missing[0], missing[1]); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%v: %v, want not found", missing, err)
		}
	}
}

func testDefinitionsFailureStays(t *testing.T, s *definitionSuite) {
	t.Helper()
	if state := s.state(t); !reflect.DeepEqual(state, core.DefinitionSourceState{Wanted: true}) {
		t.Errorf("before the first try: %+v", state)
	}
	s.exec(t, "INSERT INTO definition_source (id, address, hosts) VALUES (1, 'https://sets.test/set.zip', 'files.test more.test')")
	retryAt := s.clock.Now().Add(5 * time.Minute)
	failed := core.DefinitionSourceState{Failures: 2, Failure: "the source cannot be reached", RetryAt: &retryAt}
	if err := s.store.ReleaseDefinitionSource(t.Context(), s.claim(t), failed); err != nil {
		t.Fatal(err)
	}
	// The address and the hosts belong to the operator, and a failure does not change them.
	failed.Wanted, failed.Address, failed.Hosts = true, "https://sets.test/set.zip", []string{"files.test", "more.test"}
	if state := s.state(t); !reflect.DeepEqual(state, failed) {
		t.Errorf("after the failure: %+v, want %+v", state, failed)
	}
	if err := s.store.UseDefinitionSet(t.Context(), s.claim(t), s.definitionSet(t, "1")); err != nil {
		t.Fatal(err)
	}
	if state := s.state(t); state.SetID == "" || state.Wanted || state.Failures != 0 || state.Failure != "" || state.RetryAt != nil {
		t.Errorf("after the good try: %+v", state)
	}
}

func testDefinitionsLease(t *testing.T, s *definitionSuite) {
	t.Helper()
	killed := s.claim(t)
	if killed == "" || s.claim(t) != "" {
		t.Fatal("two processes have the lease")
	}
	// The first process was killed, and its lease ends by itself.
	s.clock.Advance(3 * time.Minute)
	next := s.claim(t)
	if next == "" {
		t.Fatal("nobody gets the lease of a killed process")
	}
	// It was only slow, and changes nothing any more.
	if err := s.store.UseDefinitionSet(t.Context(), killed, s.definitionSet(t, "late")); !errors.Is(err, core.ErrDefinitionLeaseLost) {
		t.Errorf("a late set: %v", err)
	}
	if err := s.store.ReleaseDefinitionSource(t.Context(), killed, core.DefinitionSourceState{Failures: 9}); !errors.Is(err, core.ErrDefinitionLeaseLost) {
		t.Errorf("a late failure: %v", err)
	}
	s.wantTexts(t, map[string]string{"SELECT COUNT(*) FROM definition_sets": "0", "SELECT failures FROM definition_source": "0"})
	if err := s.store.ReleaseDefinitionSource(t.Context(), next, core.DefinitionSourceState{}); err != nil || s.claim(t) == "" {
		t.Errorf("the lease is not free after its release: %v", err)
	}
	// A process whose clock was a day ahead cannot keep the others away for a day.
	s.clock.Advance(-24 * time.Hour)
	if s.claim(t) == "" {
		t.Error("a lease of a wrong clock counts")
	}
}
