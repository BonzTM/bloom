package standin

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// SetVersion is the commit that the archive of Sets names.
const SetVersion = "0123456789abcdef0123456789abcdef01234567"

// Sets is a source of definitions for sites without an API, with one archive.
type Sets struct {
	*Server

	// Cut makes it send only the first half, as a broken connection or a full disk at
	// the source does.
	Cut atomic.Bool
	// Hold keeps every answer back until the caller has gone or it is false again.
	Hold atomic.Bool
	// archive is the version that it has now.
	archive atomic.Pointer[[]byte]
}

// Publish puts a newer version with this definition there. Its SHA-256 is another one.
func (s *Sets) Publish(definition []byte, version string) error {
	archive, err := packSites(time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC), map[string][]byte{"api": append(bytes.Clone(definition), "\n# "+version+"\n"...)})
	s.archive.Store(&archive)
	return err
}

// NewSets starts a source on a private address. Its archive has one definition.
func NewSets(ctx context.Context, host string, definition []byte) (*Sets, error) {
	archive, err := PackSet(definition, time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC))
	if err != nil {
		return nil, fmt.Errorf("pack the set: %w", err)
	}
	s := &Sets{}
	s.archive.Store(&archive)
	s.Server, err = serve(ctx, host, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for s.Hold.Load() {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
		answer := *s.archive.Load()
		if s.Cut.Load() {
			answer = answer[:len(answer)/2]
		}
		if _, sendErr := w.Write(answer); sendErr != nil {
			return // Bloom has stopped.
		}
	}))
	return s, err
}

// PackSet returns an archive with the definition api. A zero date leaves the date out.
func PackSet(definition []byte, date time.Time) ([]byte, error) {
	return packSites(date, map[string][]byte{"api": definition})
}

// PackTrackers returns an archive with the definitions of the sites of Indexer that have no
// API: the two trackers, the ones with a cookie, with a password, and with a picture, PageSites, and FormSites.
func PackTrackers() ([]byte, error) { return packSites(time.Time{}, trackerDefinitions()) }

// PackNewForm is PackTrackers with the definition of formhidden for its new login form.
func PackNewForm() ([]byte, error) {
	files := trackerDefinitions()
	files["formhidden"] = bytes.Replace(files["formhidden"], []byte("form#login"), []byte("form#enter"), 1)
	return packSites(time.Time{}, files)
}

func trackerDefinitions() map[string][]byte {
	files := map[string][]byte{TrackerID: []byte(trackerDefinition), PublicTrackerID: []byte(publicTrackerDefinition), CookieSiteID: []byte(cookieSiteDefinition), PasswordSiteID: []byte(passwordSiteDefinition), PictureSiteID: []byte(pictureSiteDefinition)}
	for id, site := range PageSites {
		files[id] = []byte(site.definition(id))
	}
	for id, site := range FormSites {
		files[id] = []byte(site.definition(id))
	}
	return files
}

// PackTrackerVersion returns an archive with another version of the tracker: each pair is a text
// of its definition and what stands there now. Without a pair, the set does not have it.
func PackTrackerVersion(pairs ...string) ([]byte, error) {
	files := map[string][]byte{PublicTrackerID: []byte(publicTrackerDefinition)}
	if len(pairs) > 0 {
		files[TrackerID] = []byte(strings.NewReplacer(pairs...).Replace(trackerDefinition))
	}
	return packSites(time.Time{}, files)
}

func packSites(date time.Time, definitions map[string][]byte) ([]byte, error) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for _, name := range slices.Sorted(maps.Keys(definitions)) {
		entry, err := writer.CreateHeader(&zip.FileHeader{
			Name: "Sets/definitions/v11/" + name + ".yml", Method: zip.Store, Modified: date,
		})
		if err != nil {
			return nil, err
		}
		if _, err := entry.Write(definitions[name]); err != nil {
			return nil, err
		}
	}
	err := errors.Join(writer.SetComment(SetVersion), writer.Close())
	return archive.Bytes(), err
}
