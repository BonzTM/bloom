//go:build runtime

package runtime_test

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/BonzTM/bloom/test/runtime/standin"
)

// checkAnswerSites: SD-3 for the kinds of answer and login that no other site here has together:
// XML with a key and without a login, and JSON with a cookie and with a login form. A wrong login
// is not saved, and the same list in a new form gives nothing, which is the control.
func checkAnswerSites(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	archive, err := standin.PackAnswerSites()
	s.uploadSet(ctx, t, archive, err)
	added := map[string]string{}
	for _, id := range slices.Sorted(maps.Keys(standin.AnswerSites)) {
		added[id] = s.addAnswerSite(ctx, t, id)
	}
	began := time.Now()
	ids := slices.Collect(maps.Keys(standin.AnswerSites))
	found := s.searchPages(ctx, t, "a film", ids...)
	for id, site := range standin.AnswerSites {
		var got []string
		for _, one := range found[id] {
			got = append(got, one.text(began))
			s.savePageFile(ctx, t, id, one.ID)
		}
		slices.Sort(got)
		if !slices.Equal(got, site.Want) {
			t.Errorf("%s gives %q, want %q", id, got, site.Want)
		}
	}
	// JSON without its list is a failure, and a feed in a new form is empty.
	nothing := s.searchPages(ctx, t, standin.NewLook)
	for id, site := range added {
		if len(nothing[id]) != 0 {
			t.Errorf("control: %s in its new form gives %+v", id, nothing[id])
		}
		s.do(ctx, t, http.StatusNoContent, "answer-site-removed", http.MethodDelete, "/indexers/sites/"+site, nil, nil)
	}
}

func (s *site) addAnswerSite(ctx context.Context, t *testing.T, id string) string {
	t.Helper()
	site := standin.AnswerSites[id]
	body := s.newDefinedSite(ctx, t, id, id, standin.AnswerSitesPath+"/"+id)
	if site.Wrong != nil {
		body["settings"] = site.Wrong
		if status, refused := s.answer(ctx, t, s.api, http.MethodPost, "/indexers/sites", body); status != http.StatusUnprocessableEntity || refused.Reason != site.Reason {
			t.Errorf("%s with a wrong login gets %d %+v, want %s", id, status, refused, site.Reason)
		}
		body["settings"] = site.Right
	}
	var saved definedSite
	s.do(ctx, t, http.StatusCreated, "answer-site-"+id, http.MethodPost, "/indexers/sites", body, &saved)
	return saved.ID
}
