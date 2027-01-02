package own

import (
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/indexer/definition"
	"github.com/BonzTM/bloom/internal/outbound"
)

// What a form, the record, and the list need of each site.
func TestEachSiteIsDescribed(t *testing.T) {
	for _, id := range IDs() {
		file, known := File(id)
		about, described := Describe(file.Content)
		if !known || !described || !IsSite(file.Content) || about.ID != id || file.SiteID != id || file.Format < 1 {
			t.Errorf("%s: %+v, %+v", id, file, about)
			continue
		}
		secrets := 0
		for _, setting := range about.Settings {
			if setting.Secret() {
				secrets++
			}
			if setting.Label == "" || setting.Secret() && setting.Type != "password" {
				t.Errorf("%s: setting %+v", id, setting)
			}
		}
		origin, err := outbound.Origin(about.Links[0])
		if secrets == 0 || err != nil || !strings.HasPrefix(origin, "https://") || about.Type != "private" || about.Description == "" {
			t.Errorf("%s: %d secrets, origin %q, %v", id, secrets, origin, err)
		}
		offered := about.Offers()
		if len(offered.Modes) == 0 || len(offered.Categories) == 0 || offered.Categories[0] == 0 {
			t.Errorf("%s offers %+v", id, offered)
		}
		if _, err := definition.Read(file.Content); err == nil {
			t.Errorf("%s: a definition can look like its line", id)
		}
	}
}

// Only the exact line of a site that this version knows counts.
func TestDescribeIsStrict(t *testing.T) {
	file, _ := File("filelist")
	line := string(file.Content)
	for _, content := range []string{
		line + "\n", " " + line, line + "\n" + line, line + " ", strings.ToUpper(line), line + "1", line + " 1",
		"bloom-own-site: filelist 2", "bloom-own-site: filelist 01", "bloom-own-site: nobody 1", "bloom-own-site:  filelist 1", "",
	} {
		if about, known := Describe([]byte(content)); known {
			t.Errorf("%q is %s", content, about.ID)
		}
	}
	if !IsSite([]byte("bloom-own-site: filelist 2")) || !IsSite([]byte("bloom-own-site: nobody 1")) {
		t.Error("a site of a later version is not seen as one")
	}
	if _, known := File("nobody"); known {
		t.Error("nobody is a site")
	}
}
