package records_test

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/test/runtime/records"
)

const schema = `
CREATE TABLE people (id INTEGER PRIMARY KEY, name TEXT, secret BLOB, note TEXT);
CREATE TABLE links (a INTEGER, b INTEGER, PRIMARY KEY (a, b));
INSERT INTO people VALUES (1, 'Ann', x'00ff', NULL), (2, 'Bob', x'01', 'NULL');
INSERT INTO links VALUES (1, 2);`

// Each change is one that a bad migration can make.
func TestCompareFindsEachKindOfLoss(t *testing.T) {
	t.Parallel()
	tests := map[string]struct {
		change string
		want   []string
	}{
		"nothing":         {"", nil},
		"only additions":  {"ALTER TABLE people ADD COLUMN age INTEGER; CREATE TABLE more (id INTEGER PRIMARY KEY)", nil},
		"a value":         {"UPDATE people SET name = 'Eve' WHERE id = 1", []string{"people.name: value changed [id=1]: 'Ann' -> 'Eve'"}},
		"a byte":          {"UPDATE people SET secret = x'00fe' WHERE id = 1", []string{"people.secret: value changed [id=1]: X'00FF' -> X'00FE'"}},
		"NULL for 'NULL'": {"UPDATE people SET note = NULL WHERE id = 2", []string{"people.note: value changed [id=2]: 'NULL' -> NULL"}},
		"a row":           {"DELETE FROM people WHERE id = 2", []string{"people: row is gone [id=2]"}},
		"a new row":       {"INSERT INTO links VALUES (2, 1)", []string{"links: row is new [a=2 b=1]"}},
		"a column":        {"ALTER TABLE people DROP COLUMN note", []string{"people.note: column is gone"}},
		"a table":         {"DROP TABLE links", []string{"links: table is gone"}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dsn := "file:" + filepath.Join(t.TempDir(), "test.db")
			run(t, dsn, schema)
			before := read(t, dsn)
			run(t, dsn, test.change)
			found := records.Compare(before, read(t, dsn))
			got := make([]string, 0, len(found))
			for _, difference := range found {
				got = append(got, difference.String())
			}
			if !slices.Equal(got, test.want) {
				t.Fatalf("differences = %q, want %q", got, test.want)
			}
		})
	}
}

func TestUndoBringsEachRecordBack(t *testing.T) {
	t.Parallel()
	dsn := "file:" + filepath.Join(t.TempDir(), "test.db") + "?_pragma=foreign_keys(1)"
	run(t, dsn, schema+`
		CREATE TABLE pets (id INTEGER PRIMARY KEY, name TEXT UNIQUE, owner INTEGER REFERENCES people (id) ON DELETE CASCADE);
		INSERT INTO pets VALUES (1, 'Rex', 1), (2, 'Tom', 2);`)
	database, err := records.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := database.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	before := read(t, dsn)
	for name, change := range map[string]string{
		"a value and a byte":        "UPDATE people SET name = NULL, secret = x'05' WHERE id = 1",
		"a row and what it takes":   "DELETE FROM people WHERE id = 1",
		"a new row":                 "INSERT INTO links VALUES (2, 1)",
		"a unique value moves over": "DELETE FROM pets WHERE id = 1; INSERT INTO pets VALUES (3, 'Rex', 2)",
	} {
		run(t, dsn, change)
		found := records.Compare(before, read(t, dsn))
		if len(found) == 0 {
			t.Errorf("%s: no change to undo", name)
		}
		if err := database.Undo(t.Context(), before, found); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if left := records.Compare(before, read(t, dsn)); len(left) != 0 {
			t.Errorf("%s: %v is left", name, left)
		}
	}
	if database.Undo(t.Context(), before, []records.Difference{{Table: "pets", What: records.LostTable}}) == nil {
		t.Error("Undo did not refuse a lost table")
	}
}

func TestUnexpectedKeepsWhatNoReasonCovers(t *testing.T) {
	t.Parallel()
	change := func(table, column, after string) records.Difference {
		return records.Difference{Table: table, Column: column, What: records.Changed, Before: records.Row{column: "1"}, After: records.Row{column: after}}
	}
	expected := []records.Expected{{
		Table: "a", Columns: []string{"x"}, What: records.Changed, Reason: "a worker counts up",
		Only: func(before, after records.Row) bool { return after["x"] > before["x"] },
	}}
	found := []records.Difference{
		change("a", "x", "2"), change("a", "x", "0"), change("a", "y", "2"), change("b", "x", "2"),
		{Table: "a", Column: "x", What: records.LostColumn},
	}
	if got := records.Unexpected(found, expected); len(got) != 4 || got[0].After["x"] != "0" {
		t.Fatalf("unexpected = %v, want all but the first", got)
	}
}

func TestWrongCountsFindsTooManyAndTooFew(t *testing.T) {
	t.Parallel()
	row := func(key string) records.Difference {
		return records.Difference{Table: "a", Key: key, What: records.NewRow}
	}
	expected := []records.Expected{{Table: "a", What: records.NewRow, Reason: "one event", Times: 1}}
	for count, found := range map[int][]records.Difference{0: nil, 1: {row("1")}, 2: {row("1"), row("2")}} {
		if wrong := records.WrongCounts(found, expected); (len(wrong) == 0) != (count == 1) {
			t.Errorf("%d rows: %q", count, wrong)
		}
	}
}

func TestReadRefusesATableWithoutAKey(t *testing.T) {
	t.Parallel()
	dsn := "file:" + filepath.Join(t.TempDir(), "test.db")
	run(t, dsn, "CREATE TABLE loose (a INTEGER)")
	if _, err := records.Read(t.Context(), "sqlite", dsn); err == nil {
		t.Fatal("Read accepted a table whose rows it cannot compare")
	}
}

// A cut at the very end leaves every record and every checksum in the file.
func TestReadBackupRefusesACutFile(t *testing.T) {
	t.Parallel()
	complete := smallBackup(t)
	if _, err := records.ReadBackup(bytes.NewReader(complete), func(string, records.Row) {}); err != nil {
		t.Fatal(err)
	}
	for _, cut := range []int{1, 30, len(complete) / 2} {
		if _, err := records.ReadBackup(bytes.NewReader(complete[:len(complete)-cut]), func(string, records.Row) {}); err == nil {
			t.Errorf("without its last %d bytes, the file was accepted", cut)
		}
	}
	if _, err := records.ReadBackup(bytes.NewReader(append(complete, 0)), func(string, records.Row) {}); err == nil {
		t.Error("with one more byte, the file was accepted")
	}
	for position := range complete {
		changed := bytes.Clone(complete)
		changed[position] ^= 1
		if _, err := records.ReadBackup(bytes.NewReader(changed), func(string, records.Row) {}); err == nil {
			t.Errorf("with another byte %d, the file was accepted", position)
		}
	}
}

// smallBackup has one table with one record.
func smallBackup(t *testing.T) []byte {
	t.Helper()
	header := `{"format":1,"tables":[{"name":"people","columns":[{"name":"name","kind":"text"}]}]}`
	people := `["Ann"]`
	var file bytes.Buffer
	archive := zip.NewWriter(&file)
	for _, entry := range [][2]string{
		{"backup.json", header},
		{"records/people.jsonl", people},
		{"checksums.json", fmt.Sprintf(`{"entries":[{"entry":"backup.json","records":0,"sha256":"%x"},{"entry":"records/people.jsonl","records":1,"sha256":"%x"}]}`,
			sha256.Sum256([]byte(header)), sha256.Sum256([]byte(people)))},
	} {
		content, err := archive.Create(entry[0])
		if err == nil {
			_, err = content.Write([]byte(entry[1]))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(archive.SetComment(strings.Repeat("0", 64)), archive.Close()); err != nil {
		t.Fatal(err)
	}
	content := file.Bytes()[:file.Len()-64]
	return fmt.Appendf(content, "%x", sha256.Sum256(content))
}

func read(t *testing.T, dsn string) records.Snapshot {
	t.Helper()
	snapshot, err := records.Read(t.Context(), "sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func run(t *testing.T, dsn, statements string) {
	t.Helper()
	pool, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.ExecContext(t.Context(), statements); err != nil {
		t.Fatal(err)
	}
	if err := pool.Close(); err != nil {
		t.Fatal(err)
	}
}
