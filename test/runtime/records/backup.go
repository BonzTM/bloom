package records

import (
	"bufio"
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"strings"
)

// Backup is what a backup file says. This reader shares no code with Bloom.
type Backup struct {
	Header struct {
		Format       int
		Version      int64  `json:"schema_version"`
		CreatedAt    string `json:"created_at"`
		Installation string `json:"installation_id"`
		SecretKey    string `json:"secret_key_id"`
		Tables       []struct {
			Name    string
			Columns []struct{ Name, Kind string }
		}
	}
	Digests map[string]Digest
}

// Columns returns the columns of each table, as Digests takes them.
func (b *Backup) Columns() map[string][]string {
	columns := make(map[string][]string, len(b.Header.Tables))
	for _, table := range b.Header.Tables {
		for _, column := range table.Columns {
			columns[table.Name] = append(columns[table.Name], column.Name)
		}
	}
	return columns
}

// checksum is one line about an entry in checksums.json.
type checksum struct {
	Entry   string
	Records int64
	SHA256  string
}

// ReadBackup reads a backup once from start to end, as from a pipe. It checks each
// count and checksum. each gets every record, with its values as in Digest.
func ReadBackup(from io.Reader, each func(table string, row Row)) (*Backup, error) {
	whole := &lastKept{sum: sha256.New()}
	in := bufio.NewReaderSize(io.TeeReader(from, whole), 1<<16)
	backup := &Backup{Digests: map[string]Digest{}}
	var found []checksum
	for {
		name, err := beginEntry(in)
		if err != nil {
			return nil, fmt.Errorf("after %d entries: %w", len(found), err)
		}
		hash := sha256.New()
		content := io.TeeReader(flate.NewReader(in), hash)
		if name == "checksums.json" {
			return backup, errors.Join(compareChecksums(content, found), checkEnd(in, len(found)+1), whole.check())
		}
		records, err := backup.readEntry(name, content, each)
		if err == nil {
			err = endEntry(in)
		}
		if err != nil {
			return nil, fmt.Errorf("entry %s: %w", name, err)
		}
		found = append(found, checksum{name, records, hex.EncodeToString(hash.Sum(nil))})
	}
}

// beginEntry reads the header of an entry in a zip, up to its content.
func beginEntry(in io.Reader) (string, error) {
	var header struct {
		Signature             uint32
		_                     [22]byte // Versions, times, and sizes that come later.
		NameLength, ExtraSize uint16
	}
	if err := binary.Read(in, binary.LittleEndian, &header); err != nil {
		return "", fmt.Errorf("the file is cut: %w", err)
	}
	if header.Signature != 0x04034b50 {
		return "", errors.New("no checksums before the end of the entries")
	}
	rest := make([]byte, int(header.NameLength)+int(header.ExtraSize))
	if _, err := io.ReadFull(in, rest); err != nil {
		return "", fmt.Errorf("the file is cut: %w", err)
	}
	return string(rest[:header.NameLength]), nil
}

// endEntry skips the sizes behind the content. They have 8 bytes each in a large entry.
func endEntry(in *bufio.Reader) error {
	for _, size := range []int{16, 24} {
		next, err := in.Peek(size + 4)
		if err != nil {
			return fmt.Errorf("the file is cut: %w", err)
		}
		if binary.LittleEndian.Uint32(next[size:]) == 0x04034b50 {
			_, err = in.Discard(size)
			return err
		}
	}
	return errors.New("no entry follows")
}

// lastKept hashes everything but the last 64 bytes, which are the checksum of the rest.
type lastKept struct {
	sum  hash.Hash
	last []byte
}

func (l *lastKept) Write(data []byte) (int, error) {
	all := append(l.last, data...) //nolint:gocritic // The rest becomes the new last part.
	keep := max(0, len(all)-64)
	l.last = bytes.Clone(all[keep:])
	if _, err := l.sum.Write(all[:keep]); err != nil {
		return 0, err
	}
	return len(data), nil
}

func (l *lastKept) check() error {
	if got := hex.EncodeToString(l.sum.Sum(nil)); got != string(l.last) {
		return fmt.Errorf("the file has the checksum %s and says %q", got, l.last)
	}
	return nil
}

// checkEnd reads the directory of the zip, which must have each entry and end with
// the file. It comes after the sizes of the last entry.
func checkEnd(in io.Reader, entries int) error {
	end, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	begin := bytes.Index(end, []byte("PK\x01\x02"))
	if begin != 16 && begin != 24 {
		return errors.New("the file is cut: no directory")
	}
	directory := end[begin:]
	for range entries {
		const fixed = 46
		if len(directory) < fixed || !bytes.HasPrefix(directory, []byte("PK\x01\x02")) {
			return errors.New("the file is cut: the directory misses an entry")
		}
		lengths := directory[28:34] // Of the name, the extra fields, and the comment.
		size := fixed
		for at := 0; at < len(lengths); at += 2 {
			size += int(binary.LittleEndian.Uint16(lengths[at:]))
		}
		if len(directory) < size {
			return errors.New("the file is cut: the directory ends early")
		}
		directory = directory[size:]
	}
	// A file above 4 GB has two more records here, of 56 and 20 bytes.
	if bytes.HasPrefix(directory, []byte("PK\x06\x06")) && len(directory) > 76 {
		directory = directory[76:]
	}
	if len(directory) != 22+64 || !bytes.HasPrefix(directory, []byte("PK\x05\x06")) || int(binary.LittleEndian.Uint16(directory[10:])) != entries {
		return errors.New("the file is cut, or something follows its end")
	}
	return nil
}

func compareChecksums(content io.Reader, found []checksum) error {
	var sums struct{ Entries []checksum }
	lines := json.NewDecoder(content)
	if err := lines.Decode(&sums); err != nil {
		return fmt.Errorf("read the checksums: %w", err)
	}
	if err := atEnd(lines); err != nil {
		return err
	}
	if len(sums.Entries) != len(found) {
		return fmt.Errorf("%d entries, but %d checksums", len(found), len(sums.Entries))
	}
	for index, want := range sums.Entries {
		if found[index] != want {
			return fmt.Errorf("entry %+v has the checksum %+v", found[index], want)
		}
	}
	return nil
}

func (b *Backup) readEntry(name string, content io.Reader, each func(string, Row)) (int64, error) {
	lines := json.NewDecoder(content)
	lines.UseNumber()
	if name == "backup.json" {
		if err := lines.Decode(&b.Header); err != nil {
			return 0, err
		}
		return 0, atEnd(lines)
	}
	for _, table := range b.Header.Tables {
		if name != "records/"+table.Name+".jsonl" {
			continue
		}
		var digest Digest
		for lines.More() {
			var values []any
			if err := lines.Decode(&values); err != nil {
				return 0, err
			}
			if len(values) != len(table.Columns) {
				return 0, fmt.Errorf("%d values for %d columns", len(values), len(table.Columns))
			}
			row := make(Row, len(values))
			for index, column := range table.Columns {
				value, err := fileLiteral(column.Kind, values[index])
				if err != nil {
					return 0, fmt.Errorf("column %s: %w", column.Name, err)
				}
				row[column.Name] = value
			}
			digest.add(row)
			each(table.Name, row)
		}
		b.Digests[table.Name] = digest
		return digest.Records, atEnd(lines)
	}
	return 0, errors.New("no such table in the header")
}

func atEnd(lines *json.Decoder) error {
	if _, err := lines.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("more content than expected: %w", err)
	}
	return nil
}

func fileLiteral(kind string, value any) (string, error) {
	switch typed := value.(type) {
	case nil:
		return "null", nil
	case json.Number:
		if kind == "real" {
			return realLiteral(typed.String())
		}
		return "n" + typed.String(), nil
	case string:
		if kind == "bytes" {
			data, err := base64.StdEncoding.DecodeString(typed)
			return "b" + strings.ToUpper(hex.EncodeToString(data)), err
		}
		return "t" + typed, nil
	}
	return "", fmt.Errorf("a %T for %s", value, kind)
}
