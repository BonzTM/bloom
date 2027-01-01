package backup_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/backup"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/testutil"
)

var moment = time.Date(2027, 1, 2, 3, 4, 5, 6789, time.UTC)

// fakeSource has the records of each table, and can fail after the last one.
type fakeSource struct {
	schema  core.BackupSchema
	records map[string][][]any
	err     error
}

func (f fakeSource) ReadSnapshot(_ context.Context, read func(core.BackupSnapshot) error) error {
	return read(f)
}

func (f fakeSource) Schema() core.BackupSchema { return f.schema }

func (f fakeSource) ReadRecords(_ context.Context, table core.BackupTable, add func([]any) error) error {
	for _, values := range f.records[table.Name] {
		if err := add(slices.Clone(values)); err != nil {
			return err
		}
	}
	return f.err
}

func source() fakeSource {
	return fakeSource{
		schema: core.BackupSchema{Version: 47, Tables: []core.BackupTable{
			{Name: "parents", Columns: []core.BackupColumn{
				{Name: "name", Kind: core.BackupText},
				{Name: "count", Kind: core.BackupInteger},
				{Name: "share", Kind: core.BackupReal},
				{Name: "data", Kind: core.BackupBytes},
			}},
			{Name: "children", Columns: []core.BackupColumn{{Name: "id", Kind: core.BackupText}}},
		}},
		records: map[string][][]any{"parents": {
			{"<a>\x00\n", int64(9007199254740993), 0.1, []byte{0, 255}},
			{"", int64(-1), float64(5), []byte{}},
			{nil, nil, nil, nil},
			{"bad \xff", int64(0), 1e-300, nil},
		}},
	}
}

func TestWriteKeepsEveryValue(t *testing.T) {
	t.Parallel()
	identity := backup.Identity{BloomVersion: "1.2.3", Installation: "here", SecretKey: "key"}
	var file bytes.Buffer
	written, err := backup.Write(t.Context(), &file, source(), testutil.NewFakeClock(moment), identity)
	if err != nil {
		t.Fatal(err)
	}
	entries := readEntries(t, file.Bytes())
	names := []string{"backup.json", "records/parents.jsonl", "records/children.jsonl", "checksums.json"}
	if len(entries) != len(names) {
		t.Fatalf("%d entries, want %d", len(entries), len(names))
	}
	for index, name := range names {
		if entries[index].name != name {
			t.Errorf("entry %d = %s, want %s", index, entries[index].name, name)
		}
	}
	wantHeader := `{"format":1,"created_at":"2027-01-02T03:04:05.000006Z","bloom_version":"1.2.3","installation_id":"here",` +
		`"secret_key_id":"key","schema_version":47,"tables":[{"name":"parents","columns":[{"name":"name","kind":"text"},` +
		`{"name":"count","kind":"integer"},{"name":"share","kind":"real"},{"name":"data","kind":"bytes"}]},` +
		`{"name":"children","columns":[{"name":"id","kind":"text"}]}]}` + "\n"
	if got := entries[0].content; got != wantHeader {
		t.Errorf("header = %s\nwant     %s", got, wantHeader)
	}
	wantRecords := `["<a>\u0000\n",9007199254740993,0.1,"AP8="]` + "\n" + `["",-1,5,""]` + "\n" +
		`[null,null,null,null]` + "\n" + `[{"bytes":"YmFkIP8="},0,1e-300,null]` + "\n"
	if got := entries[1].content; got != wantRecords {
		t.Errorf("records = %s\nwant      %s", got, wantRecords)
	}
	checkSums(t, entries, []int64{0, 4, 0})
	end := file.Len() - 64
	if want := sha256.Sum256(file.Bytes()[:end]); string(file.Bytes()[end:]) != hex.EncodeToString(want[:]) {
		t.Errorf("the file ends with %q, want the SHA-256 of what is before it", file.Bytes()[end:])
	}
	if written.Records != 4 {
		t.Errorf("records = %d, want 4", written.Records)
	}
}

func checkSums(t *testing.T, entries []entry, records []int64) {
	t.Helper()
	var sums backup.Checksums
	if err := json.Unmarshal([]byte(entries[len(entries)-1].content), &sums); err != nil {
		t.Fatal(err)
	}
	if len(sums.Entries) != len(records) {
		t.Fatalf("%d checksums, want %d", len(sums.Entries), len(records))
	}
	for index, sum := range sums.Entries {
		content := sha256.Sum256([]byte(entries[index].content))
		want := backup.Checksum{Entry: entries[index].name, Records: records[index], SHA256: hex.EncodeToString(content[:])}
		if sum != want {
			t.Errorf("checksum = %+v, want %+v", sum, want)
		}
	}
}

// A backup that did not end well must not look complete.
func TestWriteLeavesNoCompleteFileAfterAnError(t *testing.T) {
	t.Parallel()
	failed := errors.New("the connection is gone")
	broken := source()
	broken.err = failed
	wrong := source()
	wrong.records = map[string][][]any{"parents": {{func() {}}}}
	for name, test := range map[string]struct {
		source fakeSource
		limit  int
		want   error
	}{
		"the source fails":       {broken, 1 << 20, failed},
		"no value of JSON":       {wrong, 1 << 20, nil},
		"the disk is full":       {source(), 100, errFull},
		"only the end is missed": {source(), completeSize(t) - 1, errFull},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out := &limited{left: test.limit}
			_, err := backup.Write(t.Context(), out, test.source, testutil.NewFakeClock(moment), backup.Identity{})
			if err == nil || (test.want != nil && !errors.Is(err, test.want)) {
				t.Fatalf("Write = %v, want %v", err, test.want)
			}
			if _, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len())); err == nil {
				t.Error("the unfinished file opens like a complete one")
			}
		})
	}
}

func completeSize(t *testing.T) int {
	t.Helper()
	var file bytes.Buffer
	if _, err := backup.Write(t.Context(), &file, source(), testutil.NewFakeClock(moment), backup.Identity{}); err != nil {
		t.Fatal(err)
	}
	return file.Len()
}

var errFull = errors.New("no space left")

type limited struct {
	bytes.Buffer
	left int
}

func (l *limited) Write(data []byte) (int, error) {
	if len(data) > l.left {
		written, err := l.Buffer.Write(data[:l.left])
		l.left = 0
		return written, errors.Join(err, errFull)
	}
	l.left -= len(data)
	return l.Buffer.Write(data)
}

type entry struct{ name, content string }

func readEntries(t *testing.T, file []byte) []entry {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	entries := make([]entry, 0, len(archive.File))
	for _, item := range archive.File {
		reader, err := item.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(reader)
		if err = errors.Join(err, reader.Close()); err != nil {
			t.Fatal(err)
		}
		if item.Method != zip.Deflate || strings.HasPrefix(item.Name, "/") {
			t.Errorf("entry %s has the method %d", item.Name, item.Method)
		}
		entries = append(entries, entry{item.Name, string(content)})
	}
	return entries
}
