package definition

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"strings"
	"testing"
	"time"
)

const testCommit = "0123456789abcdef0123456789abcdef01234567"

var testDate = time.Date(2026, 12, 29, 11, 12, 40, 0, time.UTC)

// pack makes an archive of names and texts, in this order.
func pack(t *testing.T, comment string, pairs ...string) []byte {
	t.Helper()
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for index := 0; index < len(pairs); index += 2 {
		entry, err := writer.CreateHeader(&zip.FileHeader{Name: pairs[index], Method: zip.Deflate, Modified: testDate.Add(-time.Duration(index) * time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(pairs[index+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(writer.SetComment(comment), writer.Close()); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}

func site(t *testing.T, id string) string {
	t.Helper()
	return change(t, fixture(t, "api"), "id: api\n", "id: "+id+"\n")
}

func ids(set *Set) string {
	text := make([]string, 0, len(set.Files))
	for _, file := range set.Files {
		text = append(text, fmt.Sprintf("%s/%d/%v", file.ID, file.Format, file.Problem == nil))
	}
	return strings.Join(text, " ")
}

// SD-1, for the archive: a set has its version, date, license, and definitions.
func TestSD1SetOfAnArchive(t *testing.T) {
	t.Parallel()
	const top = "Sets-0123/"
	archive := pack(t, testCommit,
		top+"README.md", "x", top+"LICENSE.txt", "\n\n  The  Test License \nmore", top+".github/workflows/ci.yml", "a: b",
		top+"definitions/v10/old.yml", site(t, "old"), top+"definitions/v11/b-file.yml", site(t, "b"), top+"definitions/v11/a.yml", site(t, "a"),
		top+"definitions/v11/broken.yml", "a: b", top+"definitions/v11/schema.json", "{}", top+"definitions/v13/new.yml", site(t, "new"),
		top+"definitions/v12/a.yml", site(t, "a"), top+"definitions/v12/b.yml", "broken",
	)
	set, err := ReadSet(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	if set.Version != testCommit || len(set.SHA256) != 64 || !set.Date.Equal(testDate) || set.License != "The Test License" {
		t.Errorf("version %s, hash %s, date %s, license %q", set.Version, set.SHA256, set.Date, set.License)
	}
	// The newer format wins, except when Bloom cannot read it.
	if got := ids(set); got != "a/12/true b/11/true broken/11/false" {
		t.Errorf("files %s", got)
	}
	good, bad := set.Files[0], set.Files[2]
	if good.Name != "Api" || good.Type != "public" || string(good.Content) != site(t, "a") || bad.Content != nil || !strings.Contains(bad.Problem.Error(), `unknown instruction "a"`) {
		t.Errorf("good %+v, bad %+v", good, bad.Problem)
	}

	set, err = ReadSet(t.Context(), pack(t, "made by hand", "mine/x.yaml", site(t, "x"), ".hidden/y.yml", site(t, "y"), "mine/.z.yml", site(t, "z"), "deep/LICENSE/notes/COPYING", "no"))
	if err != nil || ids(set) != "x/11/true" || set.Version != set.SHA256[:12] || set.License != "" {
		t.Errorf("an own archive: %+v, %v", set, err)
	}
}

// SD-6 for sets: each hostile archive is refused as a whole, and soon. The controls are
// just inside the limit.
func TestSD6HostileArchivesAreRefused(t *testing.T) {
	t.Parallel()
	good := []string{"definitions/v11/a.yml", site(t, "a")}
	with := func(pairs ...string) []byte { return pack(t, "", append(append([]string{}, good...), pairs...)...) }
	entries := func(count int) []byte {
		more := make([]string, 0, 2*count)
		for index := range count - 1 {
			more = append(more, fmt.Sprintf("x/%d", index), "")
		}
		return with(more...)
	}
	zeros := func(size int) string { return strings.Repeat("\x00", size) }
	rest := maxUnpackedBytes - len(good[1])
	rows := map[string]struct {
		archive []byte
		want    string
	}{
		"32 MiB unpacked":     {with("x", zeros(rest)), ""},
		"1 byte more":         {with("x", zeros(rest+1)), "larger than 32 MB when it is unpacked"},
		"many files together": {with("x", zeros(rest/2), "y", zeros(rest/2), "z", zeros(10)), "larger than 32 MB when it is unpacked"},
		"5,000 entries":       {entries(5000), ""},
		"5,001 entries":       {entries(5001), "more than 5000 entries"},
		"20 levels":           {with(strings.Repeat("d/", 19)+"f", ""), ""},
		"21 levels":           {with(strings.Repeat("d/", 20)+"f", ""), "more than 20 levels"},
		"a path outside":      {with("../a.yml", ""), "a path that is not allowed"},
		"outside in between":  {with("a/../../b.yml", ""), "a path that is not allowed"},
		"an absolute path":    {with("/etc/passwd", ""), "a path that is not allowed"},
		"a path of Windows":   {with(`a\..\b.yml`, ""), "a path that is not allowed"},
		"a drive":             {with("C:x.yml", ""), "a path that is not allowed"},
		"a zero in a path":    {with("a\x00.yml", ""), "a path that is not allowed"},
		"an empty path":       {with("a//b", ""), "a path that is not allowed"},
		"the same entry":      {with(good...), "the same entry twice: definitions/v11/a.yml"},
		"two definitions":     {with("definitions/v11/b.yml", site(t, "a")), "two definitions of the site \"a\""},
		"too large packed":    {make([]byte, MaxSetBytes+1), "larger than 16 MB"},
		"no archive":          {[]byte("<html>Sign in</html>"), "not a whole .zip"},
		"nothing":             {nil, "not a whole .zip"},
		"no definitions":      {pack(t, "", "README.md", "x"), "has no definitions"},
		"only unreadable":     {pack(t, "", "definitions/v11/a.yml", "a: b"), "cannot read any definition"},
		"only a new format":   {pack(t, "", "definitions/v13/a.yml", site(t, "a")), "other formats than 11 and 12"},
	}
	for name, row := range rows {
		started := time.Now()
		set, err := ReadSet(t.Context(), row.archive)
		if (err == nil) != (row.want == "") || (set == nil) != (err != nil) || err != nil && !strings.Contains(err.Error(), row.want) {
			t.Errorf("%s: %v, want %q", name, err, row.want)
		}
		if took := time.Since(started); took > 5*time.Second {
			t.Errorf("%s took %s", name, took)
		}
	}
}

// SD-1 and SD-6: a cut or changed archive is refused. An archive can also lie about the
// size of a file, and then the real size decides.
func TestSD6DamagedArchivesAreRefused(t *testing.T) {
	t.Parallel()
	const name = "definitions/v11/a.yml"
	good := pack(t, "", name, site(t, "a"))
	for _, length := range []int{len(good) - 1, len(good) / 2, 30} {
		if _, err := ReadSet(t.Context(), good[:length]); err == nil || !strings.Contains(err.Error(), "not a whole .zip") {
			t.Errorf("cut to %d of %d: %v", length, len(good), err)
		}
	}
	changed := bytes.Clone(good)
	changed[30+len(name)+40] ^= 0xff
	if _, err := ReadSet(t.Context(), changed); err == nil || !strings.Contains(err.Error(), "is damaged") {
		t.Errorf("a changed byte: %v", err)
	}
	liar := pack(t, "", name, site(t, "a"), "definitions/v11/b.yml", strings.Repeat("#", 20<<20))
	header := bytes.LastIndex(liar, entryHeader)
	binary.LittleEndian.PutUint32(liar[header+24:], 100)
	if set, err := ReadSet(t.Context(), liar); err == nil {
		t.Errorf("a wrong size: %s", ids(set))
	}
	// A file that is too large is one problem, and the others stay.
	set, err := ReadSet(t.Context(), pack(t, "", name, site(t, "a"), "definitions/v11/b.yml", strings.Repeat("#", maxFileBytes+1)))
	if err != nil || ids(set) != "a/11/true b/11/false" || !strings.Contains(set.Files[1].Problem.Text, "larger than 256 KB") {
		t.Errorf("a file that is too large: %+v, %v", set, err)
	}
}

func TestSD6OtherKindsOfEntriesAreRefused(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(*zip.FileHeader){
		"an entry that is not a file": func(header *zip.FileHeader) { header.SetMode(fs.ModeSymlink | 0o777) },
		"has a password":              func(header *zip.FileHeader) { header.Flags |= 1 },
	} {
		var archive bytes.Buffer
		writer := zip.NewWriter(&archive)
		header := &zip.FileHeader{Name: "definitions/v11/a.yml"}
		prepare(header)
		entry, err := writer.CreateRaw(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(nil); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadSet(t.Context(), archive.Bytes()); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// SD-6: 300,000 empty entries in 15 MB are refused before the library makes a record
// for each. Not parallel, because it counts memory.
func TestSD6ManyEntriesTakeLittleMemory(t *testing.T) {
	one := pack(t, "", "a", "")
	start := bytes.Index(one, entryHeader)
	end := bytes.LastIndex(one, []byte("PK\x05\x06"))
	entry := one[start:end]
	archive := append(bytes.Clone(one[:start]), bytes.Repeat(entry, (MaxSetBytes-1000)/len(entry))...)
	archive = append(archive, one[end:]...)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := ReadSet(t.Context(), archive)
	runtime.ReadMemStats(&after)
	if made := (after.TotalAlloc - before.TotalAlloc) >> 20; err == nil || !strings.Contains(err.Error(), "more than 5000 entries") || made > 1 {
		t.Errorf("%d entries: %v after %d MiB", len(archive)/len(entry), err, made)
	}
}

func TestReadSetEndsWithItsContext(t *testing.T) {
	t.Parallel()
	over, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReadSet(over, pack(t, "", "definitions/v11/a.yml", site(t, "a"))); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
}

func FuzzReadSet(f *testing.F) {
	f.Add([]byte("PK\x05\x06"))
	f.Fuzz(func(t *testing.T, archive []byte) {
		set, err := ReadSet(t.Context(), archive)
		if _, ok := errors.AsType[*Error](err); (err == nil) == (set == nil) || err != nil && !ok {
			t.Fatalf("%v, %v", set, err)
		}
	})
}

// SD-1: an operator selects some files and compresses them, so they are at the top.
func TestSD1FilesAtTheTopOfAnArchive(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"alpha.yml", "alpha.yaml", "mine/alpha.yml"} {
		set, err := ReadSet(t.Context(), pack(t, "", name, site(t, "alpha"), ".hidden.yml", "a: b", ".git/x.yml", "a: b"))
		if err != nil || ids(set) != "alpha/11/true" {
			t.Errorf("%s: %+v, %v", name, set, err)
		}
	}
}

// Some tools leave the dates out, and the format then says 1980.
func TestSetWithoutADate(t *testing.T) {
	t.Parallel()
	for name, modified := range map[string]time.Time{"no date": {}, "1980": time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)} {
		var archive bytes.Buffer
		writer := zip.NewWriter(&archive)
		entry, err := writer.CreateHeader(&zip.FileHeader{Name: "a.yml", Modified: modified})
		if err != nil {
			t.Fatal(err)
		}
		_, err = entry.Write([]byte(site(t, "a")))
		if err = errors.Join(err, writer.Close()); err != nil {
			t.Fatal(err)
		}
		if set, err := ReadSet(t.Context(), archive.Bytes()); err != nil || !set.Date.IsZero() {
			t.Errorf("%s: %v, %v", name, set.Date, err)
		}
	}
}
