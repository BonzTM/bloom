package tmdb

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

func TestDecodeSearchPageRejectsMoreThanTheContractAllows(t *testing.T) {
	t.Parallel()
	items := make([]string, 0, maxSearchResults+1)
	for index := range maxSearchResults + 1 {
		items = append(items, fmt.Sprintf(`{"id":%d,"media_type":"movie","title":"T","release_date":"2020-01-01"}`, index+1))
	}
	body := []byte(`{"page":1,"results":[` + strings.Join(items, ",") + `],"total_pages":1,"total_results":101}`)
	if _, _, err := decodeSearchPage(body, core.MetadataSearch{Page: 1}); !errors.Is(err, core.ErrMetadataMalformed) {
		t.Fatalf("decodeSearchPage(101 results) = %v, want ErrMetadataMalformed", err)
	}
	body = []byte(`{"page":1,"results":[` + strings.Join(items[:maxSearchResults], ",") + `],"total_pages":1,"total_results":100}`)
	page, skipped, err := decodeSearchPage(body, core.MetadataSearch{Page: 1})
	if err != nil || len(page.Titles) != maxSearchResults || skipped != 0 {
		t.Fatalf("decodeSearchPage(100 results) = %d titles, %d skipped, %v", len(page.Titles), skipped, err)
	}
}

func TestDecodeSearchPageCountsMissingMediaTypeAsSkipped(t *testing.T) {
	t.Parallel()
	body := []byte(`{"page":1,"results":[` +
		`{"id":1,"title":"No type","release_date":"2020-01-01"},` +
		`{"id":2,"media_type":"person","name":"Someone"},` +
		`{"id":3,"media_type":"movie","title":"Heat","release_date":"1995-12-15"}` +
		`],"total_pages":1,"total_results":3}`)
	page, skipped, err := decodeSearchPage(body, core.MetadataSearch{Page: 1})
	if err != nil {
		t.Fatalf("decodeSearchPage: %v", err)
	}
	if len(page.Titles) != 1 || page.Titles[0].Title != "Heat" {
		t.Fatalf("titles = %+v, want only Heat", page.Titles)
	}
	if skipped != 1 {
		t.Fatalf("skipped = %d, want 1 (the item without a media type; a person is not malformed)", skipped)
	}
}
