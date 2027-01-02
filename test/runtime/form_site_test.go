//go:build runtime

package runtime_test

import (
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/test/runtime/standin"
)

// formPosts are how often a login went to one of the sites with a form.
func (s *site) formPosts(id string) int {
	return len(s.indexer.Calls(http.MethodPost, standin.FormSitesPath+"/"+id+"/"))
}

// checkFormSites: SD-3, SD-4 and SD-5 for a login form. Each kind of form gets the right login,
// and again after the end of the session. A code of an app is used once. A form that leads to
// another host gets nothing, also when the operator has allowed that host.
func checkFormSites(ctx context.Context, t *testing.T, s *site) {
	t.Helper()
	s.uploadTrackers(ctx, t)
	elsewhere, err := standin.NewIndexer(ctx, *address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { closeIt(t, elsewhere.Close) }()
	s.indexer.LeadFormTo(strings.Replace(elsewhere.URL, *address, "elsewhere.example.com", 1))

	saved := map[string]definedSite{}
	for _, id := range slices.Sorted(maps.Keys(standin.FormSites)) {
		site := standin.FormSites[id]
		body := s.newDefinedSite(ctx, t, id, id, standin.FormSitesPath+"/"+id)
		settings := object{"username": site.Name, "password": site.Password}
		if id == "formcode" {
			settings["2facode"] = standin.FormCode
		}
		body["settings"], body["allowed_hosts"] = settings, []string{"elsewhere.example.com"}
		if id == "formelsewhere" {
			status, refused := s.answer(ctx, t, s.api, http.MethodPost, "/indexers/sites", body)
			if status != http.StatusUnprocessableEntity || refused.Reason != "login_elsewhere" || refused.Host != "elsewhere.example.com" {
				t.Errorf("a form that leads elsewhere gets %d %+v", status, refused)
			}
			continue
		}
		var one definedSite
		s.do(ctx, t, http.StatusCreated, "form-"+id, http.MethodPost, "/indexers/sites", body, &one)
		if !slices.Equal(one.Definition.StoredSettings, []string{"password"}) || one.Definition.Settings["2facode"] != "" {
			t.Errorf("%s is stored as %+v", id, one)
		}
		saved[id] = one
	}
	if calls := len(elsewhere.Calls("", "")); calls != 0 {
		t.Errorf("the other host got %d calls", calls)
	}
	for _, id := range slices.Sorted(maps.Keys(saved)) {
		s.checkFormSite(ctx, t, id, saved[id])
	}
	s.loginStaysInside(ctx, t, "formhidden")
	for _, one := range saved {
		s.do(ctx, t, http.StatusNoContent, "form-removed", http.MethodDelete, "/indexers/sites/"+one.ID, nil, nil)
	}
}

// checkFormSite searches a saved site, ends its session, and searches again.
func (s *site) checkFormSite(ctx context.Context, t *testing.T, id string, saved definedSite) {
	t.Helper()
	if state := s.searchAtOnce(ctx, t, id, s.api)[0]; state != "site done" {
		t.Errorf("%s: the first search ended with %q", id, state)
	}
	s.indexer.EndFormLogin(id, "234200")
	before, want, posts := s.formPosts(id), "site done", 1
	if id == "formcode" {
		want, posts = "site failed needs_code", 0
	}
	if state := s.searchAtOnce(ctx, t, id, s.api)[0]; state != want {
		t.Errorf("%s: after the end of the session, a search ended with %q, want %q", id, state, want)
	}
	if got := s.formPosts(id) - before; got != posts {
		t.Errorf("%s got the login %d times, want %d", id, got, posts)
	}
	if id != "formcode" {
		return
	}
	now := s.indexerNamed(ctx, t, id)
	change := object{"name": id, "address": saved.Address, "settings": object{"2facode": "234200"}, "revision": now.Revision, "definition_checksum": s.checksumOf(ctx, t, saved.ID)}
	s.do(ctx, t, http.StatusOK, "form-code", http.MethodPut, "/indexers/sites/"+saved.ID, change, nil)
	if state := s.searchAtOnce(ctx, t, id, s.api)[0]; state != "site done" {
		t.Errorf("%s: with a new code, a search ended with %q", id, state)
	}
}

// checksumOf is the one of the form of a saved site.
func (s *site) checksumOf(ctx context.Context, t *testing.T, id string) string {
	t.Helper()
	var form struct {
		DefinitionChecksum string `json:"definition_checksum"`
	}
	s.do(ctx, t, http.StatusOK, "form-fields", http.MethodGet, "/indexers/sites/"+id+"/form", nil, &form)
	return form.DefinitionChecksum
}
