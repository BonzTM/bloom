//go:build definitions

package definition

import (
	"archive/zip"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// The public set of spec 0007 at the version that the count is for. Nothing of it is
// in this repository: scripts/fetch-definitions.sh downloads it.
const (
	setDigest = "9ae01fcf3d7c993915160ce85636c7b44f2ec33df11ffc549d92b62308b8ec0c"
	setFiles  = 577
	// usableSites are those of which no part is missing. It grows with each part of the
	// format that Bloom learns.
	usableSites = 571
	// neededSites are the 95% that spec 0007 demands (SD-2).
	neededSites = 549
	// formSites have a login form without a picture.
	formSites = 84
	setCommit = "ed76c8a33982323ed26881b330c68d103a95b83d"
)

// SD-2: how many definitions of the real set Bloom reads, and why it does
// not read the others. CI demands the 95% of the spec, and the exact number, so that each
// change of it is seen.
func TestSD2CountTheRealSet(t *testing.T) {
	files := realSet(t)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	started := time.Now()
	read, refused, kinds, missing := []*Definition{}, []string{}, map[string]int{}, map[string]int{}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		definition, err := Read(files[name])
		if err != nil {
			refused = append(refused, strings.TrimSuffix(path.Base(name), ".yml")+": "+err.Error())
			continue
		}
		read = append(read, definition)
		kinds[kind(definition)]++
		missing[definition.Missing()]++
	}
	took := time.Since(started)
	runtime.GC()
	runtime.ReadMemStats(&after)
	t.Logf("read %d of %d definitions (%.1f%%) in %s, and they keep %d MiB", len(read), len(files),
		100*float64(len(read))/float64(len(files)), took.Round(time.Millisecond), (after.HeapAlloc-before.HeapAlloc)>>20)
	for _, name := range slices.SortedFunc(maps.Keys(kinds), func(a, b string) int { return cmp.Or(kinds[b]-kinds[a], cmp.Compare(a, b)) }) {
		t.Logf("read: %3d %s", kinds[name], name)
	}
	forms := 0
	for name, count := range kinds {
		if strings.Contains(name, ", form") && !strings.Contains(name, "captcha") {
			forms += count
		}
	}
	if forms != formSites {
		t.Errorf("%d sites have a login form, want %d", forms, formSites)
	}
	for reason, count := range missing {
		t.Logf("read: %3d with the reason %q", count, reason)
	}
	if missing[""] != usableSites {
		t.Errorf("Bloom can use %d sites, want %d", missing[""], usableSites)
	}
	if missing[""] < neededSites {
		t.Errorf("Bloom can use %d of %d sites, and spec 0007 demands %d", missing[""], setFiles, neededSites)
	}
	for _, reason := range refused {
		t.Logf("not read: %s", reason)
	}
	// Control: the same files with one unknown instruction are not counted.
	for name, data := range files {
		if _, err := Read(append(slices.Clone(data), "\nunheard: of\n"...)); err == nil {
			t.Errorf("%s is read with an unknown instruction", name)
		}
	}
	runtime.KeepAlive(read)
}

// SD-1, for the archive: the real one is read as a set, with its version and date, and
// with the same definitions as the files one by one.
func TestSD1ArchiveOfTheRealSet(t *testing.T) {
	files := realSet(t) // It checks the digest.
	archive, err := os.ReadFile(os.Getenv("BLOOM_DEFINITIONS"))
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	set, err := ReadSet(t.Context(), archive)
	if err != nil {
		t.Fatal(err)
	}
	took, good := time.Since(started), 0
	for _, file := range set.Files {
		if file.Problem == nil {
			good++
		}
	}
	one := 0
	for _, data := range files {
		if _, err := Read(data); err == nil {
			one++
		}
	}
	if len(set.Files) != len(files) || good != one || set.Version != setCommit || set.Date.Format(time.DateOnly) != "2026-12-29" || set.License != "" {
		t.Errorf("%d files, %d good, want %d and %d. Version %s, date %s, license %q", len(set.Files), good, len(files), one, set.Version, set.Date, set.License)
	}
	t.Logf("read the archive in %s: version %s of %s with %d files, %d good", took.Round(time.Millisecond), set.Version[:12], set.Date.Format(time.DateOnly), len(set.Files), good)
}

// SD-3 on the real set: each form of a date in it reads back the moment that it was
// written from, and each filter in it is one that Bloom applies.
func TestSD3EachDateFormOfTheRealSet(t *testing.T) {
	written := strings.NewReplacer("yyyy", "2006", "yy", "06", "MMMM", "January", "MMM", "Jan", "MM", "01", "M", "1", "dddd", "Monday", "ddd", "Mon",
		"dd", "02", "d", "2", "HH", "15", "H", "15", "hh", "03", "h", "3", "mm", "04", "m", "4", "ss", "05", "tt", "PM", "zzz", "-07:00")
	moment := time.Date(2026, 9, 3, 16, 5, 7, 0, time.FixedZone("", 3*3600))
	now := time.Date(2026, 9, 3, 18, 0, 0, 0, time.UTC)
	forms, filters := map[string]int{}, map[string]int{}
	count := func(list []Filter) {
		for _, filter := range list {
			filters[filter.Name]++
			if filter.Name == "dateparse" || filter.Name == "timeparse" {
				forms[filter.Args[0].Source]++
			}
		}
	}
	for _, data := range realSet(t) {
		definition, err := Read(data)
		if err != nil {
			continue // TestSD2CountTheRealSet lists it.
		}
		count(definition.Search.KeywordsFilters)
		count(definition.Search.Rows.Filters)
		if definition.Search.Rows.DateHeaders != nil {
			count(definition.Search.Rows.DateHeaders.Filters)
		}
		for _, field := range definition.Search.Fields {
			count(field.Block.Filters)
		}
	}
	good := 0
	for form, files := range forms {
		layout := written.Replace(form)
		text := moment.Format(layout)
		want, err := time.Parse(layout, text) // Without a year or day, compare only the time.
		if err != nil {
			t.Fatal(err)
		}
		got, ok := parseForm(text, form, now)
		complete := strings.Contains(form, "yy") && strings.Contains(form, "d") && strings.Contains(form, "M")
		if !ok || complete && !got.Equal(want) || !complete && (got.Hour() != want.UTC().Hour() || got.Year() != 2026 || got.Month() != 9) {
			t.Errorf("%q (%d uses): %q is %s, %v, want %s", form, files, text, got, ok, want)
			continue
		}
		good++
	}
	t.Logf("read %d of %d forms of a date", good, len(forms))
	for _, name := range slices.Sorted(maps.Keys(filters)) {
		t.Logf("filter: %4d %s", filters[name], name)
	}
}

// kind is what a site needs before it works.
func kind(d *Definition) string {
	login := "no login"
	if d.Login != nil {
		login = d.Login.method()
	}
	kind := string(d.Search.Answer) + ", " + login
	if d.Login != nil && d.Login.Captcha != nil {
		kind += ", captcha"
	}
	if slices.ContainsFunc(d.Settings, func(s Setting) bool { return s.Type == "info_flaresolverr" }) {
		kind += ", helper"
	}
	return kind
}

// realSet returns the definitions of formats 11 and 12. It fails when the set is not
// there or is not the expected one, because a count of something else proves nothing.
func realSet(t *testing.T) map[string][]byte {
	t.Helper()
	archive, err := zip.OpenReader(os.Getenv("BLOOM_DEFINITIONS"))
	if err != nil {
		t.Fatalf("BLOOM_DEFINITIONS must name the archive of scripts/fetch-definitions.sh: %v", err)
	}
	defer func() { _ = archive.Close() }()
	files := map[string][]byte{}
	for _, entry := range archive.File {
		_, name, _ := strings.Cut(entry.Name, "/")
		if directory := path.Dir(name); path.Ext(name) != ".yml" || directory != "definitions/v11" && directory != "definitions/v12" {
			continue
		}
		content, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		if files[name], err = io.ReadAll(io.LimitReader(content, maxFileBytes+1)); err != nil {
			t.Fatal(err)
		}
		if err := content.Close(); err != nil {
			t.Fatal(err)
		}
	}
	// The digest is over the files and not the archive: GitHub packs it on demand, and
	// does not promise the same bytes next time.
	digest := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		fmt.Fprintf(digest, "%x  %s\n", sha256.Sum256(files[name]), name)
	}
	if got := hex.EncodeToString(digest.Sum(nil)); got != setDigest || len(files) != setFiles {
		t.Fatalf("the set has %d files with SHA-256 %s, want %d with %s", len(files), got, setFiles, setDigest)
	}
	return files
}

// Most sites with a picture run the same software, NexusPHP. Each of their definitions finds its
// picture on a page as that software writes it, and puts the answer beside the hidden field
// that belongs to the picture.
func TestSD2PicturesOfTheRealSet(t *testing.T) {
	const page = `<form method="post" action="takelogin.php"><input type="hidden" name="secret" value="s-1"><input type="text" name="username"><input type="password" name="password">` +
		`<input type="text" name="two_step_code"><img src="image.php?action=regimage&amp;imagehash=h-41&amp;secret=s-1" border="0" alt="CAPTCHA" />` +
		`<input type="text" name="imagestring"><input type="hidden" name="imagehash" value="h-41"></form>`
	pictures, found := 0, 0
	reader := NewReader(slog.New(slog.DiscardHandler))
	for name, data := range realSet(t) {
		definition, err := Read(data)
		if err != nil || definition.Login == nil || definition.Login.Captcha == nil {
			continue
		}
		pictures++
		if definition.Login.Captcha.Input != "imagestring" || definition.Login.Captcha.Selector.Source.Source != `img[alt="CAPTCHA"]` {
			continue
		}
		found++
		site := Site{Definition: definition, Address: definition.Links[0], Settings: map[string]string{"username": "me", "password": "p-1"}}
		_, run, err := site.FormRequest(t.Context(), time.Now())
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		form, err := reader.ReadForm(t.Context(), definition, run, []byte(page))
		if err != nil || form.Picture == nil || form.Picture.Address != "image.php?action=regimage&imagehash=h-41&secret=s-1" {
			t.Errorf("%s: %+v, %v", name, form, err)
			continue
		}
		filled, err := site.FillForm(t.Context(), run, form, "aB3x")
		for _, want := range []FormField{{"imagestring", "aB3x"}, {"imagehash", "h-41"}, {"username", "me"}, {"password", "p-1"}} {
			if err != nil || !slices.Contains(filled.Fields, want) {
				t.Errorf("%s: %s is not in %+v, %v", name, want.Name, filled.Fields, err)
			}
		}
	}
	if pictures != 42 || found != 31 {
		t.Errorf("%d definitions have a picture, and %d are of NexusPHP, want 42 and 31", pictures, found)
	}
}
