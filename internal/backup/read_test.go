package backup_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/backup"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/testutil"
)

type restored struct {
	header  backup.Header
	records map[string][][]any
}

func writeSmall(t *testing.T) []byte {
	t.Helper()
	var file bytes.Buffer
	identity := backup.Identity{BloomVersion: "1.2.3", Installation: "here", SecretKey: "key"}
	if _, err := backup.Write(t.Context(), &file, source(), testutil.NewFakeClock(moment), identity); err != nil {
		t.Fatal(err)
	}
	return file.Bytes()
}

func readBack(ctx context.Context, file io.Reader) (restored, error) {
	reader, err := backup.NewReader(ctx, file)
	if err != nil {
		return restored{}, err
	}
	found := restored{header: reader.Header, records: map[string][][]any{}}
	err = reader.ReadRecords(ctx, func(_ context.Context, table core.BackupTable, values []any) error {
		found.records[table.Name] = append(found.records[table.Name], slices.Clone(values))
		return nil
	})
	return found, err
}

// onlyBytes hides every other way to read, as a pipe does.
type onlyBytes struct{ io.Reader }

func TestReaderReturnsWhatTheWriterGot(t *testing.T) {
	t.Parallel()
	found, err := readBack(t.Context(), onlyBytes{bytes.NewReader(writeSmall(t))})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(found.records, source().records) || !reflect.DeepEqual(found.header.BackupSchema, source().schema) {
		t.Errorf("read %#v", found)
	}
	if !found.header.CreatedAt.Equal(moment.Truncate(time.Microsecond)) || found.header.SecretKey != "key" {
		t.Errorf("header = %+v", found.header)
	}
}

// OP-15: each cut and each changed byte is refused, also where no record is.
func TestReaderRefusesDamage(t *testing.T) {
	t.Parallel()
	file := writeSmall(t)
	if _, err := readBack(t.Context(), bytes.NewReader(file)); err != nil {
		t.Fatal(err)
	}
	for size := range file {
		if _, err := readBack(t.Context(), bytes.NewReader(file[:size])); !errors.Is(err, core.ErrRestoreDamaged) {
			t.Fatalf("the first %d of %d bytes: %v", size, len(file), err)
		}
	}
	if _, err := readBack(t.Context(), bytes.NewReader(append(slices.Clone(file), 0))); !errors.Is(err, core.ErrRestoreDamaged) {
		t.Errorf("one more byte: %v", err)
	}
	for position := range file {
		changed := slices.Clone(file)
		changed[position] ^= 0x10
		if _, err := readBack(t.Context(), bytes.NewReader(changed)); err == nil {
			t.Errorf("the change of byte %d was accepted", position)
		}
	}
}

// The database refuses a value, or has a fault of its own. Only the checksum at the end of
// the file tells which of the two it is.
func TestReaderTellsDamageFromAFaultOfTheDatabase(t *testing.T) {
	t.Parallel()
	file := writeSmall(t)
	fault := errors.New("the database refuses it")
	refuse := func(content []byte) error {
		reader, err := backup.NewReader(t.Context(), bytes.NewReader(content))
		if err != nil {
			t.Fatal(err)
		}
		return reader.ReadRecords(t.Context(), func(context.Context, core.BackupTable, []any) error { return fault })
	}
	if err := refuse(file); !errors.Is(err, fault) || errors.Is(err, core.ErrRestoreDamaged) {
		t.Errorf("a whole file: %v", err)
	}
	changed := slices.Clone(file)
	changed[len(changed)-1] ^= 1 // Far behind the value that is refused.
	for name, content := range map[string][]byte{"changed": changed, "cut": file[:len(file)-1], "longer": append(slices.Clone(file), 0)} {
		if err := refuse(content); !errors.Is(err, core.ErrRestoreDamaged) || errors.Is(err, fault) || !strings.Contains(err.Error(), fault.Error()) {
			t.Errorf("a %s file: %v", name, err)
		}
	}
}

func TestReaderStopsWhileNothingComes(t *testing.T) {
	t.Parallel()
	in, out := io.Pipe()
	t.Cleanup(func() { _ = out.Close() })
	ctx, interrupt := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer interrupt()
	_, err := backup.NewReader(ctx, in)
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, core.ErrRestoreDamaged) {
		t.Errorf("NewReader = %v, want the end of the context", err)
	}
}

func TestReaderChecksTheKeyAndTheVersion(t *testing.T) {
	t.Parallel()
	reader, err := backup.NewReader(t.Context(), bytes.NewReader(writeSmall(t)))
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		key    string
		latest int64
		want   error
	}{
		"its own version": {"key", 47, nil},
		"a newer Bloom":   {"key", 48, nil},
		"an older Bloom":  {"key", 46, core.ErrRestoreLaterVersion},
		"another key":     {"other", 47, core.ErrRestoreWrongKey},
	} {
		if err := reader.CheckRestore(backup.Identity{SecretKey: test.key}, test.latest); !errors.Is(err, test.want) {
			t.Errorf("%s: CheckRestore = %v", name, err)
		}
	}
}

// A small file can have a very long record. Neither side may take memory for it.
func TestRecordsHaveALimit(t *testing.T) {
	t.Parallel()
	long := source()
	long.records = map[string][][]any{"children": {{strings.Repeat("a", backup.MaxRecordBytes)}}}
	_, err := backup.Write(t.Context(), io.Discard, long, testutil.NewFakeClock(moment), backup.Identity{})
	if err == nil || !strings.Contains(err.Error(), "table children: record 1 has") {
		t.Errorf("Write of a record that no restore takes = %v", err)
	}
	fits := source()
	fits.records = map[string][][]any{"children": {{strings.Repeat("a", backup.MaxRecordBytes-5)}}} // With [""] and the end of the line.
	var file bytes.Buffer
	if _, err := backup.Write(t.Context(), &file, fits, testutil.NewFakeClock(moment), backup.Identity{}); err != nil {
		t.Fatal(err)
	}
	if _, err := readBack(t.Context(), &file); err != nil {
		t.Errorf("the longest record: %v", err)
	}
}

//nolint:paralleltest // It measures the memory of the process.
func TestReaderStopsInALongRecord(t *testing.T) {
	file := fileWithRecord(t, 256<<20)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := readBack(t.Context(), bytes.NewReader(file))
	runtime.ReadMemStats(&after)
	if !errors.Is(err, core.ErrRestoreDamaged) {
		t.Errorf("a record of 256 MiB: %v", err)
	}
	if used := after.TotalAlloc - before.TotalAlloc; used > 128<<20 {
		t.Errorf("a file of %d KiB made the reader take %d MiB", len(file)>>10, used>>20)
	}
}

// fileWithRecord is what somebody else can make: a header, and then one long record.
func fileWithRecord(t *testing.T, size int) []byte {
	t.Helper()
	var file bytes.Buffer
	archive := zip.NewWriter(&file)
	header, err := archive.Create(backup.HeaderEntry)
	if err == nil {
		_, err = io.WriteString(header, `{"format":1,"created_at":"2027-01-02T03:04:05Z","secret_key_id":"key","schema_version":47,"tables":[{"name":"children","columns":[{"name":"id","kind":"text"}]}]}`)
	}
	records, createErr := archive.Create(backup.RecordsEntry("children"))
	if err = errors.Join(err, createErr); err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(records, `["`); err == nil {
		_, err = io.CopyN(records, endlessText{}, int64(size))
	}
	if err = errors.Join(err, archive.Close()); err != nil {
		t.Fatal(err)
	}
	return file.Bytes()
}

type endlessText struct{}

func (endlessText) Read(data []byte) (int, error) {
	for index := range data {
		data[index] = 'a'
	}
	return len(data), nil
}
