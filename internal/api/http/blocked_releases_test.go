package http

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

const blockBody = `{"release_id":"search.3"}`

var (
	blockedID   = strings.TrimPrefix(downloadPath, downloadsRoute+"/")
	blockedPath = blockedReleasesRoute + "/" + blockedID
	// blockedCursor comes from the last one of a page, and the next page begins after it.
	blockedCursor = base64.RawURLEncoding.EncodeToString([]byte("2027-01-02T12:00:00Z|" + blockedID))
)

func TestBlockedReleases(t *testing.T) {
	h, cookie := newDownloadClientHarness(t)
	h.downloads.several = 3
	for _, call := range []struct {
		method, path, body, schema, action, reason string
		before                                     bool // it was blocked before
		status                                     int
	}{
		{http.MethodPost, downloadPath + "/block", "", "BlockedRelease", "block", "", false, http.StatusCreated},
		{http.MethodPost, downloadPath + "/block", "", "BlockedRelease", "block", "already_blocked", true, http.StatusOK},
		{http.MethodPost, blockedReleasesRoute, blockBody, "BlockedRelease", "block", "", false, http.StatusCreated},
		{http.MethodPost, blockedReleasesRoute, blockBody, "BlockedRelease", "block", "already_blocked", true, http.StatusOK},
		{http.MethodDelete, blockedPath, "", "", "unblock", "", false, http.StatusNoContent},
		{http.MethodGet, blockedReleasesRoute + "?page_size=2&cursor=" + blockedCursor, "", "BlockedReleasesResponse", "", "", false, http.StatusOK},
	} {
		h.audit.reset()
		h.downloads.open = call.before
		response := h.sendJSON(t, call.method, call.path, call.body, cookie)
		if response.Code != call.status {
			t.Fatalf("%s %s = %d %s, want %d", call.method, call.path, response.Code, response.Body, call.status)
		}
		if call.schema != "" {
			assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/"+call.schema)
		}
		if strings.Contains(response.Body.String(), "print") {
			t.Errorf("%s %s shows what names the release: %s", call.method, call.path, response.Body)
		}
		events := h.audit.snapshot()
		if call.action == "" {
			if len(events) != 0 || !strings.Contains(response.Body.String(), `"next_cursor":"`+blockedCursor+`"`) {
				t.Errorf("the list: %s, the security log has %+v", response.Body, events)
			}
			continue
		}
		if len(events) != 1 || events[0].Action != "release."+call.action || events[0].Resource != "blocked_release:"+blockedID || events[0].Reason != call.reason || events[0].Result != telemetry.AuditSuccess || events[0].Actor == "" {
			t.Errorf("%s %s: the security log has %+v", call.method, call.path, events)
		}
	}
	account := h.store.accounts["alice"].ID
	if want := []string{"block " + account + " " + blockedID, "block " + account + " " + blockedID, "block found " + account + " search.3", "block found " + account + " search.3", "unblock " + blockedID, "list blocked from 2027-01-02T12:00:00Z " + blockedID}; !slices.Equal(h.downloads.calls, want) {
		t.Errorf("calls = %q", h.downloads.calls)
	}
}

func TestBlockedReleaseRefusals(t *testing.T) {
	h, cookie := newDownloadClientHarness(t)
	for name, test := range map[string]struct {
		err    error
		status int
		code   string
	}{
		"nothing there":          {core.ErrNotFound, 404, "not_found"},
		"an old result":          {core.ErrReleaseExpired, 410, "search_expired"},
		"the release is blocked": {fmt.Errorf("retry: %w", core.ErrReleaseBlocked), 409, "release_blocked"},
	} {
		h.downloads.err = test.err
		for _, call := range [][3]string{{http.MethodPost, downloadPath + "/block", ""}, {http.MethodPost, blockedReleasesRoute, blockBody}, {http.MethodDelete, blockedPath, ""}, {http.MethodPost, downloadsRoute, sendBody}, {http.MethodPost, downloadPath + "/retry", ""}, {http.MethodPost, downloadPath + "/send-again", ""}} {
			h.audit.reset()
			response := h.sendJSON(t, call[0], call[1], call[2], cookie)
			events := h.audit.snapshot()
			if response.Code != test.status || !strings.Contains(response.Body.String(), `"code":"`+test.code+`"`) || len(events) != 1 || events[0].Result != telemetry.AuditFailure || events[0].Reason != test.code {
				t.Errorf("%s: %s %s = %d %s, the security log has %+v", name, call[0], call[1], response.Code, response.Body, events)
			}
		}
	}
	h.downloads.err, h.downloads.calls = nil, nil
	for name, call := range map[string][3]string{
		"no release":     {http.MethodPost, blockedReleasesRoute, `{}`},
		"a long release": {http.MethodPost, blockedReleasesRoute, `{"release_id":"` + strings.Repeat("a", 101) + `"}`},
		"a wrong ID":     {http.MethodDelete, blockedReleasesRoute + "/5", ""},
		"a wrong cursor": {http.MethodGet, blockedReleasesRoute + "?cursor=5", ""},
		"no page":        {http.MethodGet, blockedReleasesRoute + "?page_size=0", ""},
	} {
		if response := h.sendJSON(t, call[0], call[1], call[2], cookie); response.Code != http.StatusUnprocessableEntity || len(h.downloads.calls) != 0 {
			t.Errorf("%s = %d %s, and %v ran", name, response.Code, response.Body, h.downloads.calls)
		}
	}
}

// DL-15: nobody unblocks or blocks without the permission. TestDownloadsNeedTheirPermissions has
// the routes that answer 200 and 201.
func TestUnblockNeedsItsPermission(t *testing.T) {
	h, cookie := newDownloadClientHarness(t)
	for _, call := range [][2]string{{http.MethodDelete, blockedPath}, {http.MethodPost, downloadPath + "/block"}} {
		h.downloads.calls = nil
		h.authorization.permissions[h.store.accounts["alice"].ID] = []core.Permission{core.PermissionReleasesSearch, core.PermissionAdminSettings}
		if response := h.sendJSON(t, call[0], call[1], "", cookie); response.Code != http.StatusForbidden || len(h.downloads.calls) != 0 {
			t.Errorf("%s without the permission = %d, and %v ran", call[1], response.Code, h.downloads.calls)
		}
		h.authorization.permissions[h.store.accounts["alice"].ID] = []core.Permission{core.PermissionDownloadsManage}
		if response := h.sendJSON(t, call[0], call[1], "", cookie); response.Code >= 300 {
			t.Errorf("%s with the permission = %d %s", call[1], response.Code, response.Body)
		}
	}
}

// A page of results asks once, and not once for each of them.
func TestSearchResultsShowWhatIsBlocked(t *testing.T) {
	h, cookie := newDownloadClientHarness(t)
	h.authorization.permissions[h.store.accounts["alice"].ID] = []core.Permission{core.PermissionReleasesSearch}
	response := h.sendJSON(t, http.MethodGet, releaseSearchPath+"/results", "", cookie)
	if response.Code != http.StatusOK || strings.Count(response.Body.String(), `"blocked":true`) != 2 || !slices.Equal(h.downloads.marks, []int{2}) {
		t.Errorf("results = %d %s, questions for %v results", response.Code, response.Body, h.downloads.marks)
	}
	assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/ReleasesResponse")
}
