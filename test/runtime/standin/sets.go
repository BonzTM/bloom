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
	archive, err := packSet(definition)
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

func packSet(definition []byte) ([]byte, error) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	entry, err := writer.CreateHeader(&zip.FileHeader{
		Name: "Sets/definitions/v11/api.yml", Method: zip.Deflate, Modified: time.Date(2026, 12, 29, 11, 12, 40, 0, time.UTC),
	})
	if err != nil {
		return nil, err
	}
	_, err = entry.Write(definition)
	err = errors.Join(err, writer.SetComment(SetVersion), writer.Close())
	return archive.Bytes(), err
}
