//go:build runtime

package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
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
	definition, err := os.ReadFile(filepath.Join(*repository, "internal/indexer/definition/testdata/api.yml"))
	if err != nil {
		t.Fatal(err)
	}
	source, err := standin.NewSets(ctx, *address, definition)
	if err != nil {
		t.Fatal(err)
	}
	s.closeLater(t, "sets", source.Server)
	s.changeSource(ctx, t, "UPDATE definition_source SET retry_at = NULL, address = '"+source.URL+"/set.zip'")
	return &definitionSource{source}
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

func (s *site) definitionsLoaded(ctx context.Context, t *testing.T) {
	t.Helper()
	s.wait(ctx, t, 2*time.Minute, "the set is there", func(ctx context.Context) error {
		if sets := s.snapshot(ctx, t)["definition_sets"].Rows; len(sets) != 1 {
			return fmt.Errorf("%d sets", len(sets))
		}
		return nil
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
	s.startSecond(ctx, t)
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
	s.wait(ctx, t, loaderPass, "the failure is stored", func(ctx context.Context) error {
		row := find(s.snapshot(ctx, t)["definition_source"], "id", "1")
		if text(row["failures"]) != "1" || text(row["failure"]) != "the file is not a whole .zip archive" {
			return fmt.Errorf("the source is %v", row)
		}
		return nil
	})
	source.Cut.Store(false)
	callsAre(1, "during the wait of one minute")
	s.definitionsLoaded(ctx, t)
	callsAre(2, "with two processes")
	if err := errors.Join(s.bloom.Kill(), s.bloom.Start(ctx, *binary)); err != nil {
		t.Fatal(err)
	}
	callsAre(2, "after a restart")
	s.checkStoredSet(ctx, t, source.URL+"/set.zip")
}

func (s *site) startSecond(ctx context.Context, t *testing.T) {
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
}

func (s *site) checkStoredSet(ctx context.Context, t *testing.T, address string) {
	t.Helper()
	snapshot := s.snapshot(ctx, t)
	set := find(snapshot["definition_sets"], "address", address)
	if set == nil || text(set["version"]) != standin.SetVersion || !strings.HasPrefix(text(set["published_at"]), "2026-12-29") {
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
	for table, key := range map[string]string{"definition_sets": "id", "definitions": "site_id", "definition_source": "id"} {
		before := state.before[table]
		if len(before.Rows) == 0 {
			t.Errorf("the newer version left no %s behind", table)
		}
		for _, row := range before.Rows {
			if got := find(after[table], key, row[key]); !maps.Equal(got, row) {
				t.Errorf("%s was %v, and is now %v", table, row, got)
			}
		}
	}
}
