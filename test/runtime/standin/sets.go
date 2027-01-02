package standin

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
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
}

// NewSets starts a source on a private address. Its archive has one definition.
func NewSets(ctx context.Context, host string, definition []byte) (*Sets, error) {
	archive, err := PackSet(definition, time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC))
	if err != nil {
		return nil, fmt.Errorf("pack the set: %w", err)
	}
	s := &Sets{}
	s.Server, err = serve(ctx, host, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		answer := archive
		if s.Cut.Load() {
			answer = archive[:len(archive)/2]
		}
		if _, sendErr := w.Write(answer); sendErr != nil {
			return // Bloom has stopped.
		}
	}))
	return s, err
}

// PackSet returns an archive with one definition. A zero date leaves the date out.
func PackSet(definition []byte, date time.Time) ([]byte, error) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	entry, err := writer.CreateHeader(&zip.FileHeader{
		Name: "Sets/definitions/v11/api.yml", Method: zip.Store, Modified: date,
	})
	if err != nil {
		return nil, err
	}
	_, err = entry.Write(definition)
	err = errors.Join(err, writer.SetComment(SetVersion), writer.Close())
	return archive.Bytes(), err
}
