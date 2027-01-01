package db

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

var originKinds = []originKind{originPlugin, originReference, originBackup, originWatch, originMark}

// hostileIDs look like stored origins, like those of drafts, or are as long as a source allows.
func hostileIDs() []string {
	ids := []string{
		"1", "42", "042", "=", "#", "=42", "#42", "bloom:1:", "bloom:1:s", "bloom:1:s:", "bloom:1:s:=", "bloom:1:x:=42",
		"bloom:1:s:#42", "bloom:2:s:=42", "jellystat:42", "bloom_export:42", "jellyfin_userdata:movie", "Ünïcode", " 42", "42 ",
	}
	for _, length := range []int{116, 117, 118, 119, 127, 128, 129, core.MaxImportRecordIDBytes} {
		ids = append(ids, strings.Repeat("a", length), strings.Repeat("a", length-1)+"b")
	}
	// Stored values used as IDs, and the stored values of those.
	for range 2 {
		for _, id := range slices.Clip(ids) {
			for _, kind := range originKinds {
				if stored := newOriginRecord(kind, id).stored(); len(ids) < 2000 {
					ids = append(ids, stored)
				}
			}
		}
	}
	return ids
}

func randomIDs(count int) []string {
	random := rand.New(rand.NewPCG(1, 2))
	parts := []string{"bloom:1:", "p:", "r:", "s:", "w:", "m:", "=", "#", ":", "4", "2", "a", strings.Repeat("f", 64), strings.Repeat("z", 50)}
	ids := make([]string, 0, count)
	for range count {
		var id strings.Builder
		for range 1 + random.IntN(6) {
			id.WriteString(parts[random.IntN(len(parts))])
		}
		ids = append(ids, id.String())
	}
	return ids
}

func TestStoredOriginsAreUniqueBoundedAndReadable(t *testing.T) {
	seen := make(map[string]originRecord)
	for _, id := range append(hostileIDs(), randomIDs(20_000)...) {
		for _, kind := range originKinds {
			record := newOriginRecord(kind, id)
			stored := record.stored()
			if stored == "" || len(stored) > core.MaxImportOriginRecordIDBytes {
				t.Fatalf("%c %q is stored as %d bytes", kind, id, len(stored))
			}
			if earlier, ok := seen[stored]; ok && earlier != record {
				t.Fatalf("%c %q and %c %q are both stored as %q", kind, id, earlier.kind, earlier.text, stored)
			}
			seen[stored] = record
			read := parseOrigin(stored)
			if read.kind != kind || !read.sameID(record) || read.stored() != stored {
				t.Fatalf("%c %q is stored as %q and read as %+v", kind, id, stored, read)
			}
		}
	}
	if len(seen) < 20_000 {
		t.Fatalf("only %d different origins were compared", len(seen))
	}
}

// The origins that earlier versions stored are plain references.
func TestPlainOriginsStayReferences(t *testing.T) {
	for _, value := range []string{
		"77", "activity", "jellystat:42", "jellyfin_userdata:movie", "bloom:1:", "bloom:1:s:42", "bloom:1:s:=",
		"bloom:1:s:#42", "bloom:1:s:#" + strings.Repeat("F", 64), "bloom:1:x:=42", "bloom:1:r:=42", "bloom:2:s:=42",
	} {
		if read := parseOrigin(value); read != newOriginRecord(originReference, value) {
			t.Errorf("%q is read as %+v", value, read)
		}
	}
	if empty := (originRecord{kind: originBackup}); empty.stored() != "" || empty.sameID(empty) {
		t.Error("a missing ID is a record")
	}
}
