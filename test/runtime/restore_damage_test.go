//go:build runtime

package runtime_test

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"io"
	"regexp"
	"testing"
)

// damages are places in a backup where a disk or a copy can change something, so that the
// value there is one that nobody can read or that the database refuses. Each change is at
// a fixed place, because a random one meets most of them rarely.
var damages = []struct {
	name, entry string
	value       *regexp.Regexp // The first group is what changes.
	becomes     string
}{
	{"a date", "records/accounts.jsonl", regexp.MustCompile(`"20(\d)\d-\d\d-\d\dT`), "a"},
	{"the date of a session", "records/sessions.jsonl", regexp.MustCompile(`"20(\d)\d-\d\d-\d\dT`), "a"},
	{"a number", "records/requests.jsonl", regexp.MustCompile(`,(\d+),`), "1e99"},
	{"a truth value", "records/roles.jsonl", regexp.MustCompile(`,([01])[,\]]`), "7"},
	{"a key", "records/accounts.jsonl", regexp.MustCompile(`^\["([0-9a-f])`), "x"},
	{"a zero byte in a text", "records/roles.jsonl", regexp.MustCompile(`^\["[^"]+","([^"])`), `\u0000`},
	{"bytes", "records/sessions.jsonl", regexp.MustCompile(`"([A-Za-z0-9+/])[A-Za-z0-9+/]{30,}={0,2}"`), "*"},
	{"the structure of a record", "records/accounts.jsonl", regexp.MustCompile(`^(\[)`), "{"},
	{"a value too many", "records/accounts.jsonl", regexp.MustCompile(`(\])\n`), ",0]"},
}

// damagedFiles has the backup with each of the damages, and with a wrong length. What is
// behind the damage, also each checksum, stays as it was.
func damagedFiles(t *testing.T, file []byte) map[string][]byte {
	t.Helper()
	archive, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]*zip.File{}
	for _, entry := range archive.File {
		entries[entry.Name] = entry
	}
	damaged := map[string][]byte{}
	for _, damage := range damages {
		damaged[damage.name] = replaceIn(t, file, entries[damage.entry], func(content []byte) []byte {
			place := damage.value.FindSubmatchIndex(content)
			if place == nil {
				t.Fatalf("%s: %s has no such value", damage.name, damage.entry)
			}
			return bytes.Join([][]byte{content[:place[2]], content[place[3]:]}, []byte(damage.becomes))
		})
	}
	start, err := entries["records/accounts.jsonl"].DataOffset()
	if err != nil {
		t.Fatal(err)
	}
	length := bytes.Clone(file)
	length[start-int64(len("records/accounts.jsonl"))-4] ^= 1 // The length of the name is there.
	damaged["a length"] = length
	return damaged
}

func replaceIn(t *testing.T, file []byte, entry *zip.File, change func([]byte) []byte) []byte {
	t.Helper()
	content, err := entry.Open()
	if err != nil {
		t.Fatal(err)
	}
	text, err := io.ReadAll(content)
	if err != nil {
		t.Fatal(err)
	}
	start, err := entry.DataOffset()
	if err != nil {
		t.Fatal(err)
	}
	var packed bytes.Buffer
	writer, err := flate.NewWriter(&packed, flate.DefaultCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = writer.Write(change(text)); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.Join([][]byte{file[:start], file[start+int64(entry.CompressedSize64):]}, packed.Bytes())
}
