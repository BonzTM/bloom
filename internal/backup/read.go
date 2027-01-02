package backup

import (
	"bufio"
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"io"
	"math"

	"github.com/BonzTM/bloom/internal/core"
)

// Signatures of the parts of a zip.
const (
	zipEntry      = 0x04034b50
	zipDescriptor = 0x08074b50
	zipDirectory  = 0x02014b50
	zipEnd        = 0x06054b50
	zipEndSize    = 22 + sealSize // With the comment.
)

// maxDescription bounds what the reader keeps in memory: the header, the checksums,
// and the directory at the end of the file.
const maxDescription = 16 << 20

// Reader reads a backup once, from start to end. It checks everything that it read
// only at the end, so what it gave before can still be damaged.
type Reader struct {
	Header Header

	in      *bufio.Reader
	whole   *seal
	entries []Checksum
}

// NewReader reads the first entry. The end of ctx ends every read.
func NewReader(ctx context.Context, in io.Reader) (*Reader, error) {
	whole := newSeal(io.Discard)
	r := &Reader{whole: whole, in: bufio.NewReaderSize(io.TeeReader(interruptibleReader{ctx: ctx, in: in}, whole), outputBuffer)}
	err := r.readEntry(HeaderEntry, func(content io.Reader) (int64, error) {
		return 0, decodeOne(content, &r.Header)
	})
	if err != nil {
		return nil, err
	}
	if r.Header.Format > Format {
		return nil, fmt.Errorf("%w (format %d)", core.ErrRestoreLaterVersion, r.Header.Format)
	}
	if r.Header.Format != Format || r.Header.CreatedAt.IsZero() || r.Header.Version < 1 {
		return nil, damaged(errors.New("its description is not complete"))
	}
	return r, nil
}

// ReadRecords gives each record to add, which must not keep the values, and then
// checks the counts, the checksums and the end of the file.
func (r *Reader) ReadRecords(ctx context.Context, add core.AddRecord) error {
	for _, table := range r.Header.Tables {
		err := r.readEntry(RecordsEntry(table.Name), func(content io.Reader) (int64, error) {
			return readTable(ctx, content, table, add)
		})
		if refused, ok := errors.AsType[errAdd](err); ok {
			return r.reasonOf(ctx, refused.error)
		}
		if err != nil {
			return err
		}
	}
	var want Checksums
	known := r.entries
	err := r.readEntry(ChecksumsEntry, func(content io.Reader) (int64, error) { return 0, decodeOne(content, &want) })
	if err != nil {
		return err
	}
	if len(want.Entries) != len(known) {
		return damaged(fmt.Errorf("it has %d entries and %d checksums", len(known), len(want.Entries)))
	}
	for index, sum := range want.Entries {
		if sum != known[index] {
			return damaged(fmt.Errorf("%s was changed", known[index].Entry))
		}
	}
	return r.readEnd()
}

// reasonOf tells whether a record was refused because the file was changed. A changed
// date or key can look like one until the database refuses it, and only the checksum at
// the end of the file knows. So it reads the rest. When the file is as Bloom wrote it, the
// fault is one of the database.
func (r *Reader) reasonOf(ctx context.Context, refusal error) error {
	if ctx.Err() != nil {
		return refusal
	}
	if _, err := io.Copy(io.Discard, r.in); err != nil {
		if ctx.Err() != nil {
			return refusal
		}
		return damaged(fmt.Errorf("%w, after a record was refused: %v", err, refusal)) //nolint:errorlint // The refusal follows from the damage.
	}
	if string(r.whole.last) == r.whole.text() {
		return refusal
	}
	return damaged(fmt.Errorf("it was changed, or it is cut at its end, and a record was refused: %v", refusal)) //nolint:errorlint // See above.
}

// damaged leaves an interrupt as it is, because it says nothing about the file.
func damaged(reason error) error {
	if errors.Is(reason, context.Canceled) || errors.Is(reason, context.DeadlineExceeded) {
		return reason
	}
	return fmt.Errorf("%w: %w", core.ErrRestoreDamaged, reason)
}

// errAdd marks an error that did not come from the file.
type errAdd struct{ error }

func (e errAdd) Unwrap() error { return e.error }

// readTable reads one line for each record. It refuses a longer line than the writer
// makes before it has all of it, so that a small file cannot take much memory.
func readTable(ctx context.Context, content io.Reader, table core.BackupTable, add core.AddRecord) (int64, error) {
	lines := bufio.NewScanner(content)
	lines.Buffer(make([]byte, 0, 1<<16), MaxRecordBytes+1)
	var records int64
	for lines.Scan() {
		records++
		values, err := recordValues(lines.Bytes())
		if err != nil {
			return 0, fmt.Errorf("record %d: %w", records, err)
		}
		if len(values) != len(table.Columns) {
			return 0, fmt.Errorf("record %d has %d values, not %d", records, len(values), len(table.Columns))
		}
		for index, column := range table.Columns {
			value, err := recordValue(column.Kind, values[index])
			if err != nil {
				return 0, fmt.Errorf("record %d, column %s: %w", records, column.Name, err)
			}
			values[index] = value
		}
		if err := add(ctx, table, values); err != nil {
			return 0, errAdd{err}
		}
	}
	if err := lines.Err(); err != nil {
		return 0, fmt.Errorf("after record %d: %w", records, err)
	}
	return records, nil
}

func recordValues(line []byte) ([]any, error) {
	document := json.NewDecoder(bytes.NewReader(line))
	document.UseNumber()
	var values []any
	if err := document.Decode(&values); err != nil {
		return nil, err
	}
	return values, onlyEnd(document)
}

// recordValue turns JSON into the value that the database gave to the writer.
func recordValue(kind core.BackupKind, value any) (any, error) {
	switch typed := value.(type) {
	case nil:
		return value, nil
	case json.Number:
		if kind == core.BackupInteger {
			return typed.Int64()
		}
		if kind == core.BackupReal {
			return typed.Float64()
		}
	case string:
		if kind == core.BackupText {
			return typed, nil
		}
		if kind == core.BackupBytes {
			return base64.StdEncoding.Strict().DecodeString(typed)
		}
	case map[string]any:
		if encoded, ok := typed["bytes"].(string); ok && len(typed) == 1 && kind == core.BackupText {
			text, err := base64.StdEncoding.Strict().DecodeString(encoded)
			return string(text), err
		}
	}
	return nil, fmt.Errorf("a %T is no value for %s", value, kind)
}

func decodeOne(content io.Reader, into any) error {
	document := json.NewDecoder(io.LimitReader(content, maxDescription))
	if err := document.Decode(into); err != nil {
		return err
	}
	return onlyEnd(document)
}

func onlyEnd(document *json.Decoder) error {
	if _, err := document.Token(); !errors.Is(err, io.EOF) {
		return errors.Join(errors.New("there is more than expected"), err)
	}
	return nil
}

// counted hashes and counts the content of an entry while it is read.
type counted struct {
	from io.Reader
	sum  hash.Hash
	crc  hash.Hash32
	size uint64
}

func (c *counted) Read(data []byte) (int, error) {
	read, err := c.from.Read(data)
	_, _ = c.sum.Write(data[:read]) // A hash returns no error.
	_, _ = c.crc.Write(data[:read])
	c.size += uint64(read) //nolint:gosec // A count is not negative.
	return read, err
}

// readEntry reads the entry that must come next. Its compressed content says itself
// where it ends, so nobody needs the directory at the end of the file.
func (r *Reader) readEntry(name string, read func(io.Reader) (int64, error)) error {
	if err := r.beginEntry(name); err != nil {
		return damaged(err)
	}
	compressed := &countingReader{Reader: r.in}
	content := &counted{from: flate.NewReader(compressed), sum: sha256.New(), crc: crc32.NewIEEE()}
	records, err := read(content)
	if _, ok := errors.AsType[errAdd](err); ok {
		return err
	}
	if err == nil {
		err = r.endEntry(content, compressed.size)
	}
	if err != nil {
		return damaged(fmt.Errorf("%s: %w", name, err))
	}
	r.entries = append(r.entries, Checksum{Entry: name, Records: records, SHA256: hex.EncodeToString(content.sum.Sum(nil))})
	return nil
}

func (r *Reader) beginEntry(name string) error {
	var header struct {
		Signature               uint32
		Version, Flags, Method  uint16
		ModifiedAt              uint32
		CRC, Compressed, Size   uint32
		NameLength, ExtraLength uint16
	}
	if err := binary.Read(r.in, binary.LittleEndian, &header); err != nil {
		return fmt.Errorf("it ends before %s: %w", name, err)
	}
	const sizesFollow, deflate = 0x8, 8
	if header.Signature != zipEntry || header.Flags&sizesFollow == 0 || header.Method != deflate {
		return fmt.Errorf("%s does not begin where it must", name)
	}
	rest := make([]byte, int(header.NameLength)+int(header.ExtraLength))
	if _, err := io.ReadFull(r.in, rest); err != nil {
		return fmt.Errorf("it ends before %s: %w", name, err)
	}
	if found := string(rest[:header.NameLength]); found != name {
		return fmt.Errorf("it has %q where %s must be", found, name)
	}
	return nil
}

// endEntry compares the sizes and the CRC behind the content. Large ones need 8 bytes.
func (r *Reader) endEntry(content *counted, compressed uint64) error {
	want := binary.LittleEndian.AppendUint32(nil, zipDescriptor)
	want = binary.LittleEndian.AppendUint32(want, content.crc.Sum32())
	for _, size := range []uint64{compressed, content.size} {
		if compressed >= math.MaxUint32 || content.size >= math.MaxUint32 {
			want = binary.LittleEndian.AppendUint64(want, size)
		} else {
			want = binary.LittleEndian.AppendUint32(want, uint32(size)) //nolint:gosec // It is checked above.
		}
	}
	got := make([]byte, len(want))
	if _, err := io.ReadFull(r.in, got); err != nil {
		return fmt.Errorf("it is cut: %w", err)
	}
	if string(got) != string(want) {
		return errors.New("its sizes or its CRC are wrong")
	}
	return nil
}

// readEnd checks that the directory of the zip is there to its last byte, and that the
// comment belongs to everything that was read.
func (r *Reader) readEnd() error {
	end, err := io.ReadAll(io.LimitReader(r.in, maxDescription))
	if err != nil {
		return damaged(err)
	}
	if len(end) < zipEndSize || binary.LittleEndian.Uint32(end) != zipDirectory {
		return damaged(errors.New("it is cut at its end"))
	}
	last := end[len(end)-zipEndSize:]
	entries := int(binary.LittleEndian.Uint16(last[10:]))
	if binary.LittleEndian.Uint32(last) != zipEnd || entries != len(r.entries) || string(r.whole.last) != r.whole.text() {
		return damaged(errors.New("it was changed, or it is cut at its end"))
	}
	return nil
}

// countingReader counts what the decompression takes. It reads single bytes where it
// can, so that it never takes more than the entry has.
type countingReader struct {
	*bufio.Reader

	size uint64
}

func (c *countingReader) Read(data []byte) (int, error) {
	read, err := c.Reader.Read(data)
	c.size += uint64(read) //nolint:gosec // A count is not negative.
	return read, err
}

func (c *countingReader) ReadByte() (byte, error) {
	value, err := c.Reader.ReadByte()
	if err == nil {
		c.size++
	}
	return value, err
}

// Checksum is the SHA-256 at the end of the file, after ReadRecords has checked it.
func (r *Reader) Checksum() string { return r.whole.text() }
