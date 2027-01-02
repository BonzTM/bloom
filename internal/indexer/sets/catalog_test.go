package sets

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/indexer/own"
)

// shelf has the files of each set, and counts how often they are read.
type shelf struct {
	setID string
	files map[string][]core.SiteDefinition
	reads int
	// during is called while somebody reads.
	during func()
}

func (s *shelf) DefinitionSource(context.Context) (core.DefinitionSourceState, error) {
	return core.DefinitionSourceState{SetID: s.setID}, nil
}

func (s *shelf) DefinitionState(context.Context, int) (core.DefinitionSourceState, *core.DefinitionSetSummary, error) {
	if s.setID == "" {
		return core.DefinitionSourceState{}, nil, nil
	}
	return core.DefinitionSourceState{SetID: s.setID}, &core.DefinitionSetSummary{Set: core.DefinitionSet{ID: s.setID, Version: "v" + s.setID}}, nil
}

func (s *shelf) Definitions(_ context.Context, setID, after string, size int) ([]core.SiteDefinition, error) {
	s.reads++
	if s.during != nil {
		s.during()
	}
	var page []core.SiteDefinition
	for _, file := range s.files[setID] {
		if file.SiteID > after && len(page) < size {
			page = append(page, file)
		}
	}
	return page, nil
}

func (s *shelf) Definition(_ context.Context, setID, siteID string) (core.SiteDefinition, error) {
	for _, file := range s.files[setID] {
		if file.SiteID == siteID {
			return file, nil
		}
	}
	return core.SiteDefinition{}, core.ErrNotFound
}

const keySite = `id: %ID%
name: %ID% of films
type: private
language: en-US
links: [https://site.test/, https://other.test/]
settings:
  - {name: apikey, type: text, label: API key}
  - {name: note, type: info, label: Note, default: Find it in your profile}
  - {name: free, type: checkbox, label: Only free, default: true}
  - {name: sort, type: select, label: Sort, default: new, options: {new: Newest, big: Largest}}
caps:
  categorymappings:
    - {id: 1, cat: Movies}
  modes: {search: [q]}
search:
  paths: [{path: api, response: {type: json}}]
  rows: {selector: data}
  fields: {title: {selector: name}, download: {selector: file}}
`

func file(id, text string) core.SiteDefinition {
	return core.SiteDefinition{SiteID: id, Name: id + " of films", Type: "private", Format: 11, Content: []byte(strings.ReplaceAll(text, "%ID%", id))}
}

func catalogOf(t *testing.T, store *shelf) *Catalog {
	t.Helper()
	catalog, err := NewCatalog(store, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func named(sites []AvailableSite, id string) AvailableSite {
	index := slices.IndexFunc(sites, func(site AvailableSite) bool { return site.ID == id })
	if index < 0 {
		return AvailableSite{}
	}
	return sites[index]
}

// SD-10: the list says which sites can need the helper, as their definitions do.
func TestSD10SitesThatMayNeedTheHelper(t *testing.T) {
	t.Parallel()
	marked := strings.Replace(keySite, "settings:\n", "settings:\n  - {name: info_flaresolverr, type: info_flaresolverr}\n", 1)
	store := &shelf{setID: "1", files: map[string][]core.SiteDefinition{"1": {file("alpha", keySite), file("beta", marked)}}}
	catalog := catalogOf(t, store)
	sites, err := catalog.Sites(t.Context())
	if err != nil || named(sites, "alpha").MayNeedHelper || !named(sites, "beta").MayNeedHelper || named(sites, "beta").Problem != "" {
		t.Errorf("without the mark %+v, with it %+v, %v", named(sites, "alpha"), named(sites, "beta"), err)
	}
	// Any site with a definition takes it, and none that Bloom reaches with code of its own.
	for id, want := range map[string]bool{"alpha": true, "beta": true, "filelist": false} {
		if form, err := catalog.Form(t.Context(), id); err != nil || form.Problem != "" || form.TakesHelper != want {
			t.Errorf("the form of %s: %+v, %v, want the helper: %t", id, form, err, want)
		}
	}
}

// SD-10: each site is there by its name, and one that Bloom cannot use has the reason.
func TestSD10ListOfSites(t *testing.T) {
	t.Parallel()
	form := strings.Replace(keySite, "search:\n", "login: {method: post, path: login}\nsearch:\n", 1)
	store := &shelf{setID: "1", files: map[string][]core.SiteDefinition{"1": {
		file("alpha", keySite), file("beta", form), file("brasiltracker", keySite), file("later", "id: later\nname: x\nnew: part"),
		{SiteID: "broken", Problem: "line 1, file: the file is not valid YAML"},
	}}}
	sites, err := catalogOf(t, store).Sites(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got := named(sites, "alpha"); got.Problem != "" || got.Name != "alpha of films" || got.Type != "private" || got.Language != "en-US" || !slices.Equal(got.MediaKinds, []core.IndexerMediaKind{"movies"}) {
		t.Errorf("a site that works: %+v", got)
	}
	for id, want := range map[string]string{
		"beta": "Bloom cannot tell whether a sign-in at this site was good", "broken": "Bloom cannot read its definition: line 1, file", "later": "Bloom cannot read its definition: ",
		"beyondhd": "Bloom does not support this site yet", "rss-feed": "Bloom does not support this site yet",
	} {
		if got := named(sites, id); got.Name == "" || !strings.HasPrefix(got.Problem, want) {
			t.Errorf("%s: %+v, want %q", id, got, want)
		}
	}
	if got := named(sites, "brasiltracker"); got.Problem != "" || len(sites) != 5+67 {
		t.Errorf("%d sites, and the one that is in both lists is %+v", len(sites), got)
	}
	if !slices.IsSortedFunc(sites, func(a, b AvailableSite) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) }) {
		t.Error("the sites are not in the order of their names")
	}
}

// Opening the page again reads nothing, and a new set shows at once.
func TestListIsReadOnceForEachSet(t *testing.T) {
	t.Parallel()
	many := make([]core.SiteDefinition, 0, catalogPage+1)
	for index := range catalogPage + 1 {
		many = append(many, file("site"+string(rune('0'+index/10))+string(rune('0'+index%10)), keySite))
	}
	store := &shelf{files: map[string][]core.SiteDefinition{"1": many, "2": {file("only", keySite)}, "3": many}}
	catalog := catalogOf(t, store)
	count := func(want, reads int, when string) {
		t.Helper()
		sites, err := catalog.Sites(t.Context())
		if err != nil || len(sites) != want || store.reads != reads {
			t.Errorf("%s: %d sites after %d reads, %v, want %d after %d", when, len(sites), store.reads, err, want, reads)
		}
	}
	count(68, 0, "before the first set")
	store.setID = "1"
	count(catalogPage+1+68, 2, "two pages")
	count(catalogPage+1+68, 2, "again")
	store.setID = "2"
	// Two newer sets arrive while this one is read, and the store removes it halfway. Nobody
	// gets a part of it as if it were all.
	store.during = func() {
		store.setID, store.during = "3", nil
		delete(store.files, "2")
	}
	count(catalogPage+1+68, 5, "during a change")
	count(catalogPage+1+68, 5, "after it")
	// It does not end when the sets never stop changing.
	store.setID = "a"
	store.during = func() { store.setID += "a" }
	if sites, err := catalog.Sites(t.Context()); !errors.Is(err, core.ErrDatabaseBusy) || sites != nil {
		t.Errorf("without an end: %d sites, %v", len(sites), err)
	}
}

func TestListEndsWithItsRequest(t *testing.T) {
	t.Parallel()
	ctx, leave := context.WithCancel(t.Context())
	store := &shelf{setID: "1", files: map[string][]core.SiteDefinition{"1": {file("alpha", keySite)}}, during: leave}
	catalog := catalogOf(t, store)
	if _, err := catalog.Sites(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	store.during = nil
	if sites, err := catalog.Sites(t.Context()); err != nil || len(sites) != 69 {
		t.Errorf("the next person gets %d sites, %v", len(sites), err)
	}
}

func TestFormOfASite(t *testing.T) {
	t.Parallel()
	store := &shelf{setID: "1", files: map[string][]core.SiteDefinition{"1": {file("alpha", keySite), {SiteID: "broken", Problem: "x"}}}}
	catalog := catalogOf(t, store)
	form, err := catalog.Form(t.Context(), "alpha")
	if err != nil || form.Problem != "" || !slices.Equal(form.Addresses, []string{"https://site.test/", "https://other.test/"}) || len(form.Settings) != 4 || form.Checksum != file("alpha", keySite).Checksum() {
		t.Fatalf("%+v, %v", form, err)
	}
	for index, secret := range []bool{true, false, false, false} {
		if form.Settings[index].Secret() != secret {
			t.Errorf("%s is secret: %t", form.Settings[index].Name, !secret)
		}
	}
	if form, err = catalog.Form(t.Context(), "broken"); err != nil || form.Problem == "" || len(form.Settings) != 0 {
		t.Errorf("an unreadable one: %+v, %v", form, err)
	}
	for _, id := range []string{"gone", "beyondhd"} {
		if _, err := catalog.Form(t.Context(), id); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("%s: %v", id, err)
		}
	}
}

func TestFileOfASite(t *testing.T) {
	t.Parallel()
	store := &shelf{files: map[string][]core.SiteDefinition{"1": {file("alpha", keySite)}}}
	catalog := catalogOf(t, store)
	if _, _, err := catalog.File(t.Context(), "alpha"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("before the first set: %v", err)
	}
	store.setID = "1"
	if found, version, err := catalog.File(t.Context(), "alpha"); err != nil || found.SiteID != "alpha" || version.Version != "v1" {
		t.Errorf("%+v of %s, %v", found, version.Version, err)
	}
	if _, _, err := catalog.File(t.Context(), "gone"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("a site that is not in the set: %v", err)
	}
}

// The names are the ones of the research, which also says where they are from.
func TestOwnCodeSitesAreTheOnesOfTheResearch(t *testing.T) {
	t.Parallel()
	research, err := os.ReadFile("../../../docs/research/indexers-and-download-clients.md")
	if err != nil {
		t.Fatal(err)
	}
	sites := ownCodeSites(nil)
	for _, site := range sites {
		if !strings.Contains(string(research), strings.TrimSuffix(site.Name, " feed")) {
			t.Errorf("the research does not have %s", site.Name)
		}
	}
	if len(sites) != 48+20 {
		t.Errorf("%d sites, want 68", len(sites))
	}
}

// SD-10: each of the 68 entries is a site that Bloom can reach, or has its reason.
func TestSD10EachEntryWorksOrHasItsReason(t *testing.T) {
	t.Parallel()
	works := 0
	for _, site := range ownCodeSites(nil) {
		_, known := own.File(site.ID)
		hasNoKind := site.ID == "exoticaz" // Bloom has no kind of media for content for adults.
		if known != (site.Problem == "") || known && (len(site.MediaKinds) == 0) != hasNoKind {
			t.Errorf("%+v, and Bloom can reach it: %t", site, known)
		}
		if known {
			works++
		}
	}
	if works != len(own.IDs()) || works == 0 {
		t.Errorf("%d sites work in the list, and Bloom can reach %d", works, len(own.IDs()))
	}
}

// A set can have a file with the ID of such a site, or with the line of one. It can change
// neither, and the site is there before the first set.
func TestASetDoesNotReplaceASiteThatBloomKnows(t *testing.T) {
	t.Parallel()
	known, _ := own.File("filelist")
	store := &shelf{files: map[string][]core.SiteDefinition{"1": {
		file("filelist", strings.ReplaceAll(keySite, "alpha", "filelist")), file("alpha", string(known.Content)), file("passthepopcorn", "broken: ["),
	}}}
	catalog := catalogOf(t, store)
	for _, set := range []string{"", "1"} {
		store.setID = set
		sites, err := catalog.Sites(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range own.IDs() {
			form, formErr := catalog.Form(t.Context(), id)
			mine, _ := own.File(id)
			if got := named(sites, id); got.Problem != "" || got.Name != mine.Name || formErr != nil || form.Checksum != mine.Checksum() || len(form.Settings) == 0 {
				t.Errorf("set %q: %s is %+v, its form %+v, %v", set, id, got, form, formErr)
			}
		}
		if set == "" {
			continue
		}
		form, err := catalog.Form(t.Context(), "alpha")
		if got := named(sites, "alpha"); got.Problem == "" || err != nil || form.Problem == "" || len(form.Settings) != 0 {
			t.Errorf("a file with the line of a site is %+v, its form %+v, %v", got, form, err)
		}
	}
}
