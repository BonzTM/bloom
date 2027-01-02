//go:build runtime

package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/harness"
	"github.com/BonzTM/bloom/test/runtime/records"
	"github.com/BonzTM/bloom/test/runtime/standin"
)

// loaderPass is longer than the time between two looks of Bloom for a set.
const loaderPass = 20 * time.Second

// holdDefinitions keeps Bloom from calling the public source: it waits until 2999. An
// older version does not have the table and makes no call.
func (s *site) holdDefinitions(ctx context.Context) error {
	_, err := records.Exec(ctx, s.database.Driver, s.database.DSN,
		"INSERT INTO definition_source (id, retry_at) VALUES (1, '2999-01-01T00:00:00.000000Z') ON CONFLICT DO NOTHING")
	if err != nil && (strings.Contains(err.Error(), "no such table") || strings.Contains(err.Error(), "does not exist")) {
		return nil
	}
	return err
}

// useDefinitionSource starts a source, and Bloom may call it.
func (s *site) useDefinitionSource(ctx context.Context, t *testing.T) *definitionSource {
	t.Helper()
	source, err := standin.NewSets(ctx, *address, s.definition(t))
	if err != nil {
		t.Fatal(err)
	}
	s.closeLater(t, "sets", source.Server)
	s.changeSource(ctx, t, "UPDATE definition_source SET retry_at = NULL, load_wanted = TRUE, address = '"+source.URL+"/set.zip'")
	return &definitionSource{source}
}

const uploadPath = "/indexers/definitions/set"

// uploadDefinitions uses a small set, as an operator without the public source does.
func (s *site) uploadDefinitions(ctx context.Context, t *testing.T) {
	t.Helper()
	status, body, err := s.api.SendText(ctx, http.MethodPut, uploadPath, "application/zip", s.definitionArchive(t))
	if err != nil || status != http.StatusOK || !strings.Contains(string(body), `"uploaded":true`) {
		t.Fatalf("the upload gets %d %s, %v", status, body, err)
	}
}

// definition is one that the tests of Bloom own.
func (s *site) definition(t *testing.T) []byte {
	t.Helper()
	definition, err := os.ReadFile(filepath.Join(*repository, "internal/indexer/definition/testdata/api.yml"))
	if err != nil {
		t.Fatal(err)
	}
	return definition
}

// definitionArchive is what an operator uploads. It has no date, because the access matrix
// writes dates as their distance from now.
func (s *site) definitionArchive(t *testing.T) string {
	t.Helper()
	archive, err := standin.PackSet(s.definition(t), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return string(archive)
}

// definitionsState is what the page shows.
type definitionsState struct {
	Source struct {
		Address   string
		IsDefault bool `json:"is_default"`
	}
	Loading bool
	Failure *struct {
		Message string
		Tries   int
		RetryAt time.Time `json:"retry_at"`
	}
	Before *struct {
		ID    string
		Sites int
	}
	Set *struct {
		SHA256      string
		Uploaded    bool
		Address     string
		Version     string
		PublishedAt string `json:"published_at"`
		License     string
		Definitions int
		Unreadable  int
	}
}

func (s *site) definitions(ctx context.Context, t *testing.T, name string) definitionsState {
	t.Helper()
	var state definitionsState
	s.do(ctx, t, http.StatusOK, name, http.MethodGet, "/indexers/definitions", nil, &state)
	return state
}

// definitionSource is a source that counts its calls.
type definitionSource struct{ *standin.Sets }

func (s *definitionSource) callsSince(moment time.Time) (count int) {
	for _, call := range s.Calls("", "") {
		if call.At.After(moment) {
			count++
		}
	}
	return count
}

func (s *site) changeSource(ctx context.Context, t *testing.T, statement string) {
	t.Helper()
	if changed, err := records.Exec(ctx, s.database.Driver, s.database.DSN, statement); err != nil || changed == 0 {
		t.Fatalf("%s changed %d records (%v)", statement, changed, err)
	}
}

// definitionsLoaded waits for a set of the source. One that somebody uploaded before has no
// address.
func (s *site) definitionsLoaded(ctx context.Context, t *testing.T) {
	t.Helper()
	s.wait(ctx, t, 2*time.Minute, "the set is there", func(ctx context.Context) error {
		for _, set := range s.snapshot(ctx, t)["definition_sets"].Rows {
			if text(set["address"]) != "" {
				return nil
			}
		}
		return errors.New("no set of the source")
	})
}

// TestDefinitions is the proof for SD-1 of spec 0007 in the running program, without
// its page.
func TestDefinitions(t *testing.T) {
	if *older != "" || *manyTitles {
		return // Another test is the one that runs.
	}
	t.Parallel()
	ctx := expect(t, len(strings.Split(*engines, ",")), 10*time.Minute)
	for engine := range strings.SplitSeq(*engines, ",") {
		t.Run(engine, func(t *testing.T) {
			t.Parallel()
			s := newSite(ctx, t, engine, engine+"-definitions", *binary)
			t.Cleanup(func() { record(t, s.evidence) })
			s.checkDefinitions(ctx, t)
		})
	}
}

// checkDefinitions: the source first sends a cut archive, and then a whole one. Two
// processes load it once. All of that happens only while Indexers is on.
func (s *site) checkDefinitions(ctx context.Context, t *testing.T) {
	t.Helper()
	source := s.useDefinitionSource(ctx, t)
	source.Cut.Store(true)
	second := s.startSecond(ctx, t)
	callsAre := func(want int, when string) {
		t.Helper()
		select {
		case <-time.After(loaderPass):
		case <-ctx.Done():
		}
		if calls := source.callsSince(time.Time{}); calls != want {
			t.Errorf("%s: %d calls at the source, want %d", when, calls, want)
		}
	}
	callsAre(0, "while it is off")
	s.switchModule(ctx, t, "indexers", true)
	s.wait(ctx, t, loaderPass, "the page says why", func(ctx context.Context) error {
		state := s.definitions(ctx, t, "definitions-failed")
		if state.Failure == nil || state.Failure.Tries != 1 || state.Failure.Message != "the file is not a whole .zip archive" || !state.Loading || state.Set != nil {
			return fmt.Errorf("the state is %+v", state)
		}
		return nil
	})
	s.addIndexer(ctx, t, "Site beside a source that is away") // It has an API and needs no set.
	source.Cut.Store(false)
	callsAre(1, "during the wait of one minute")
	s.definitionsLoaded(ctx, t)
	callsAre(2, "with two processes")
	if err := errors.Join(s.bloom.Kill(), s.bloom.Start(ctx, *binary)); err != nil {
		t.Fatal(err)
	}
	callsAre(2, "after a restart")
	s.checkStoredSet(ctx, t, source.URL+"/set.zip")
	s.checkDailyLook(ctx, t, source, second)
	s.checkOwnSet(ctx, t, source)
}

// checkDailyLook is SD-7 for the set itself. The process that loads the newer set is killed
// while the source answers, and the other one loads it when the lease has ended.
func (s *site) checkDailyLook(ctx context.Context, t *testing.T, source *definitionSource, second *harness.Bloom) {
	t.Helper()
	first := s.definitions(ctx, t, "definitions-first").Set.SHA256
	// The time is from before the change, because Bloom can look at the same moment.
	dayIsOver := func() time.Time {
		began := time.Now()
		s.changeSource(ctx, t, "UPDATE definition_source SET next_look_at = '2020-01-01T00:00:00.000000Z'")
		return began
	}
	looked := func(since time.Time, calls int, sha256, when string) {
		t.Helper()
		select {
		case <-time.After(loaderPass):
		case <-ctx.Done():
		}
		state := s.definitions(ctx, t, "definitions-"+when)
		if got := source.callsSince(since); got != calls || state.Set.SHA256 != sha256 || state.Loading || state.Failure != nil {
			t.Errorf("%s: %d calls, want %d, and %+v", when, got, calls, state)
		}
	}
	looked(dayIsOver(), 1, first, "nothing-new")
	if err := source.Publish(s.definition(t), "second"); err != nil {
		t.Fatal(err)
	}
	s.killWhileItLoads(ctx, t, source, second, dayIsOver)
	s.wait(ctx, t, shortPass, "the newer set is used", func(ctx context.Context) error {
		if state := s.definitions(ctx, t, "definitions-second"); state.Set.SHA256 == first || state.Before == nil {
			return fmt.Errorf("the state is %+v", state)
		}
		return nil
	})
	state := s.definitions(ctx, t, "definitions-second")
	newer := state.Set.SHA256
	body := object{"id": state.Before.ID}
	s.do(ctx, t, http.StatusOK, "definitions-back", http.MethodPost, "/indexers/definitions/before", body, &state)
	if state.Set.SHA256 != first {
		t.Errorf("after going back: %+v", state)
	}
	if status, refused := s.answer(ctx, t, s.api, http.MethodPost, "/indexers/definitions/before", body); status != http.StatusConflict || refused.Code != "definition_set_changed" {
		t.Errorf("going back a second time gets %d %+v", status, refused)
	}
	looked(dayIsOver(), 1, first, "bad-one-skipped")
	if newer == first {
		t.Error("both sets are the same")
	}
}

// killWhileItLoads lets only one process run, so that it is the one with the lease. The other
// one starts before the kill.
func (s *site) killWhileItLoads(ctx context.Context, t *testing.T, source *definitionSource, second *harness.Bloom, dayIsOver func() time.Time) {
	t.Helper()
	if err := second.Stop(); err != nil {
		t.Fatal(err)
	}
	sets := len(s.snapshot(ctx, t)["definition_sets"].Rows)
	source.Hold.Store(true)
	began := dayIsOver()
	s.wait(ctx, t, loaderPass, "the process asks the source", func(context.Context) error {
		if calls := source.callsSince(began); calls != 1 {
			return fmt.Errorf("%d calls", calls)
		}
		return nil
	})
	if err := errors.Join(second.Start(ctx, *binary), s.bloom.Kill()); err != nil {
		t.Fatal(err)
	}
	source.Hold.Store(false)
	select {
	case <-time.After(loaderPass):
	case <-ctx.Done():
	}
	lease := find(s.snapshot(ctx, t)["definition_source"], "id", "1")
	if calls := source.callsSince(began); calls != 1 || text(lease["lease_token"]) == "" {
		t.Errorf("%d calls during the lease of the killed process, and its token is %q", calls, text(lease["lease_token"]))
	}
	s.changeSource(ctx, t, "UPDATE definition_source SET lease_expires_at = '2020-01-01T00:00:00.000000Z'")
	s.wait(ctx, t, loaderPass, "the other process loads the set", func(ctx context.Context) error {
		if stored := len(s.snapshot(ctx, t)["definition_sets"].Rows); source.callsSince(began) != 2 || stored != sets+1 {
			return fmt.Errorf("%d calls and %d sets, before %d", source.callsSince(began), stored, sets)
		}
		return nil
	})
	if err := s.bloom.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	if calls := source.callsSince(began); calls != 2 {
		t.Errorf("%d calls in all, want one of each process", calls)
	}
}

// checkOwnSet does what an operator does without the public source: another one that is
// wrong first, and then an upload.
func (s *site) checkOwnSet(ctx context.Context, t *testing.T, source *definitionSource) {
	t.Helper()
	if state := s.definitions(ctx, t, "definitions-loaded"); state.Loading || state.Failure != nil || state.Set == nil || state.Set.Uploaded ||
		state.Set.Version != standin.SetVersion || state.Set.Definitions != 1 || state.Set.Unreadable != 0 || !strings.HasPrefix(state.Set.PublishedAt, "2020-02-03") {
		t.Errorf("the page shows %+v", state)
	}
	var state definitionsState
	s.do(ctx, t, http.StatusUnprocessableEntity, "definitions-refused", http.MethodPut, "/indexers/definitions/source", object{"address": "http://127.0.0.1/set.zip"}, nil)
	s.do(ctx, t, http.StatusOK, "definitions-source", http.MethodPut, "/indexers/definitions/source", object{"address": source.URL + "/other.zip"}, &state)
	if state.Source.IsDefault || !state.Loading || state.Set == nil {
		t.Errorf("after another source the page shows %+v", state)
	}
	s.wait(ctx, t, loaderPass, "the set of the other source is used", func(ctx context.Context) error {
		if state := s.definitions(ctx, t, "definitions-other"); state.Loading || state.Set.Address != source.URL+"/other.zip" {
			return fmt.Errorf("the state is %+v", state)
		}
		return nil
	})
	s.uploadDefinitions(ctx, t)
	status, body, err := s.api.SendText(ctx, http.MethodPut, uploadPath, "application/zip", "<html>")
	if err != nil || status != http.StatusUnprocessableEntity || !strings.Contains(string(body), "not a whole .zip archive") {
		t.Errorf("a web page as an upload gets %d %s, %v", status, body, err)
	}
	if state := s.definitions(ctx, t, "definitions-uploaded"); state.Loading || !state.Set.Uploaded {
		t.Errorf("after the upload the page shows %+v", state)
	}
}

func (s *site) startSecond(ctx context.Context, t *testing.T) *harness.Bloom {
	t.Helper()
	folder := filepath.Join(s.evidence, "second")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	second, err := harness.NewBloom(ctx, s.database, folder, slices.Concat(s.proxy, settings)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeIt(t, second.Stop) })
	if err := second.Start(ctx, *binary); err != nil {
		t.Fatal(err)
	}
	return second
}

func (s *site) checkStoredSet(ctx context.Context, t *testing.T, address string) {
	t.Helper()
	snapshot := s.snapshot(ctx, t)
	set := find(snapshot["definition_sets"], "address", address)
	if set == nil || text(set["version"]) != standin.SetVersion || !strings.HasPrefix(text(set["published_at"]), "2020-02-03") {
		t.Errorf("the set is %v", set)
	}
	if site := find(snapshot["definitions"], "site_id", "api"); site == nil || text(site["problem"]) != "" || site["set_id"] != set["id"] {
		t.Errorf("the definition is %v", site)
	}
	if source := find(snapshot["definition_source"], "id", "1"); text(source["failures"]) != "0" || source["current_set_id"] != set["id"] {
		t.Errorf("the source is %v", source)
	}
}

// checkDefinitionsAfterReturn: the older version kept the set that it does not know, and
// the newer one uses it again. The source gets no call from either (spec 0007, SD-12).
func checkDefinitionsAfterReturn(ctx context.Context, t *testing.T, s *site, state *rollback) {
	t.Helper()
	select {
	case <-time.After(loaderPass):
	case <-ctx.Done():
	}
	if before, since := state.source.callsSince(time.Time{}), state.source.callsSince(state.backAt); before != 1 || since != 0 {
		t.Errorf("%d calls at the source, and %d of them after the step back, want 1 and 0", before, since)
	}
	after := s.snapshot(ctx, t)
	for table, keys := range map[string][]string{"definition_sets": {"id"}, "definitions": {"set_id", "site_id"}, "definition_source": {"id"}} {
		before := state.before[table]
		if len(before.Rows) == 0 {
			t.Errorf("the newer version left no %s behind", table)
		}
		for _, row := range before.Rows {
			var wanted []string
			for _, key := range keys {
				wanted = append(wanted, key, row[key])
			}
			if got := find(after[table], wanted...); !maps.Equal(got, row) {
				t.Errorf("%s was %v, and is now %v", table, row, got)
			}
		}
	}
}
