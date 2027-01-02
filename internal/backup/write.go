// Package backup writes every record of Bloom into one file that does not depend on
// the kind of database (ADR 0014). The file is a zip with these entries, in this order:
//
//	backup.json            what the backup is: Header
//	records/<table>.jsonl  one JSON array for each record, in the order of the columns
//	checksums.json         how many records each entry has, and its SHA-256: Checksums
//
// It is written and can be read from start to end, without a seek or a temporary file.
// Without its last entry it is not complete. The comment of the zip is a checksum of the
// whole file.
package backup

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BonzTM/bloom/internal/core"
)

// Format is the version of the layout of the file. The schema has its own version.
const Format = 1

// MaxRecordBytes is the longest line for a record. The largest value that Bloom stores
// has 1 MiB. JSON can make a text of that size six times as long, so this leaves room
// for the other columns.
const MaxRecordBytes = 16 << 20

// The names of the entries.
const (
	HeaderEntry    = "backup.json"
	ChecksumsEntry = "checksums.json"
)

// RecordsEntry is the name of the entry with the records of a table.
func RecordsEntry(table string) string { return "records/" + table + ".jsonl" }

// Identity says where a backup comes from.
type Identity struct {
	BloomVersion string `json:"bloom_version"`
	Installation string `json:"installation_id"`
	// SecretKey tells two keys apart and does not reveal them.
	SecretKey string `json:"secret_key_id"`
}

// Header is the first entry.
type Header struct {
	Format    int       `json:"format"`
	CreatedAt time.Time `json:"created_at"`
	Identity
	core.BackupSchema
}

// Checksum describes one entry that came before. Records is 0 for the header.
type Checksum struct {
	Entry   string `json:"entry"`
	Records int64  `json:"records"`
	SHA256  string `json:"sha256"`
}

// Checksums is the last entry. It finds damage. It is no proof of who wrote the file.
type Checksums struct {
	Entries []Checksum `json:"entries"`
}

// Records is how many records the whole backup has.
func (c Checksums) Records() int64 {
	var sum int64
	for _, entry := range c.Entries {
		sum += entry.Records
	}
	return sum
}

// Written says what a backup has.
type Written struct {
	Records int64
	// Unreadable counts the stored credentials that another key made. The backup has
	// them as they are.
	Unreadable int
}

// Write writes a complete backup of one moment. After an error or the end of ctx, out
// has a file without its last entry, or nothing. Write uses out only until it returns. When
// a write to out can wait for ever, out must end it: see Interruptible.
func Write(
	ctx context.Context, out io.Writer, source core.BackupSource, clock core.Clock, identity Identity,
) (Written, error) {
	var written Written
	err := source.ReadSnapshot(ctx, func(snapshot core.BackupSnapshot) error {
		unreadable, err := countUnreadable(ctx, snapshot, identity.SecretKey)
		if err != nil {
			return err
		}
		buffer := bufio.NewWriterSize(out, outputBuffer)
		whole := newSeal(buffer)
		file := &writer{zip: zip.NewWriter(whole), modified: core.NormalizeTime(clock.Now())}
		header := Header{Format: Format, CreatedAt: file.modified, Identity: identity, BackupSchema: snapshot.Schema()}
		if err := file.writeAll(ctx, snapshot, header); err != nil {
			return err
		}
		if err := whole.close(); err != nil {
			return err
		}
		written = Written{Records: file.checksums.Records(), Unreadable: unreadable}
		return buffer.Flush()
	})
	if err != nil {
		return Written{}, fmt.Errorf("write the backup: %w", err)
	}
	return written, nil
}

type writer struct {
	zip       *zip.Writer
	modified  time.Time
	checksums Checksums
}

func (w *writer) writeAll(ctx context.Context, snapshot core.BackupSnapshot, header Header) error {
	if err := w.writeOne(HeaderEntry, header); err != nil {
		return err
	}
	for _, table := range header.Tables {
		if err := w.writeRecords(ctx, snapshot, table); err != nil {
			return fmt.Errorf("table %s: %w", table.Name, err)
		}
	}
	if err := w.writeOne(ChecksumsEntry, w.checksums); err != nil {
		return err
	}
	if err := w.zip.SetComment(strings.Repeat("0", sealSize)); err != nil { // The seal replaces it.
		return err
	}
	return w.zip.Close()
}

func (w *writer) writeOne(name string, value any) error {
	entry, err := w.begin(name)
	if err != nil {
		return err
	}
	if err := entry.json.Encode(value); err != nil {
		return fmt.Errorf("write %s: %w", name, err)
	}
	w.end(entry)
	return nil
}

func (w *writer) writeRecords(ctx context.Context, snapshot core.BackupSnapshot, table core.BackupTable) error {
	entry, err := w.begin(RecordsEntry(table.Name))
	if err != nil {
		return err
	}
	err = snapshot.ReadRecords(ctx, table, func(values []any) error {
		entry.records++
		before := entry.size
		if encodeErr := entry.json.Encode(exactValues(values)); encodeErr != nil {
			return encodeErr
		}
		if entry.size-before > MaxRecordBytes {
			return fmt.Errorf("record %d has %d bytes, and a restore takes at most %d", entry.records, entry.size-before, MaxRecordBytes)
		}
		return nil
	})
	if err != nil {
		return err
	}
	w.end(entry)
	return nil
}

// exactValues keeps a text that is not valid UTF-8, which SQLite can hold and JSON
// cannot, as {"bytes": "<base64>"}. It changes the values in place.
func exactValues(values []any) []any {
	for index, value := range values {
		if text, ok := value.(string); ok && !utf8.ValidString(text) {
			values[index] = map[string][]byte{"bytes": []byte(text)}
		}
	}
	return values
}

// entry is the one that is being written. It hashes what goes into the zip.
type entry struct {
	name    string
	records int64
	size    int
	sum     hash.Hash
	json    *json.Encoder
}

// Write counts and hashes the content.
func (e *entry) Write(data []byte) (int, error) {
	e.size += len(data)
	return e.sum.Write(data)
}

func (w *writer) begin(name string) (*entry, error) {
	compressed, err := w.zip.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: w.modified})
	if err != nil {
		return nil, fmt.Errorf("begin %s: %w", name, err)
	}
	next := &entry{name: name, sum: sha256.New()}
	next.json = json.NewEncoder(io.MultiWriter(compressed, next))
	next.json.SetEscapeHTML(false)
	return next, nil
}

func (w *writer) end(done *entry) {
	w.checksums.Entries = append(w.checksums.Entries, Checksum{
		Entry: done.name, Records: done.records, SHA256: hex.EncodeToString(done.sum.Sum(nil)),
	})
}
