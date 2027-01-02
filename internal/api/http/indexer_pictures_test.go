package http

import (
	"net/http"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/indexer"
	"github.com/BonzTM/bloom/internal/telemetry"
)

// SD-4: a site wants a person to read a picture. They get it in place of the check, and the same
// request goes out again with what they have read. It is theirs, by their session.
func TestPictureOfAnIndexerSite(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	alice := h.store.accounts["alice"].ID
	change := strings.TrimSuffix(strings.Replace(indexerSiteBody, `"api_key":"`+indexerSiteKey+`",`, "", 1), "}") + `,"revision":4}`
	for name, call := range map[string][3]string{
		"add":    {http.MethodPost, indexerSitesPath, indexerSiteBody},
		"change": {http.MethodPut, indexerSitePath, change},
		"test":   {http.MethodPost, indexerSitePath + "/test", ""},
	} {
		h.audit.reset()
		h.indexerSites.err = &indexer.PictureError{
			Type: "image/png", Data: []byte("\x89PNG\xff"), Form: []byte("never shown"), Ticket: "sealed-ticket", SendingsLeft: 2,
		}
		response := h.sendJSON(t, call[0], call[1], call[2], cookie)
		want := `"picture":{"type":"image/png","data":"iVBOR/8=","ticket":"sealed-ticket","sendings_left":2}`
		if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"code":"indexer_picture_needed"`) || !strings.Contains(response.Body.String(), want) {
			t.Errorf("%s: %d %s, want %s", name, response.Code, response.Body, want)
		}
		assertJSONMatchesSchema(t, loadOpenAPI(t), response.Body.Bytes(), "#/components/schemas/ErrorResponse")
		if got := h.indexerSites.picture; got != (indexer.PictureWish{AccountID: alice}) {
			t.Errorf("%s: the service got %+v", name, got)
		}
		events := h.audit.snapshot()
		if len(events) != 1 || events[0].Result != telemetry.AuditFailure || events[0].Reason != "needs_picture" {
			t.Errorf("%s: the security log has %+v", name, events)
		}

		h.indexerSites.err = nil
		body := `{"picture":{"ticket":"sealed-ticket","answer":"aB3x"}}`
		if call[2] != "" {
			body = strings.TrimSuffix(call[2], "}") + "," + strings.TrimPrefix(body, "{")
		}
		if response = h.sendJSON(t, call[0], call[1], body, cookie); response.Code >= 300 {
			t.Errorf("%s: with the answer %d %s", name, response.Code, response.Body)
		}
		if got := h.indexerSites.picture; got != (indexer.PictureWish{AccountID: alice, Ticket: "sealed-ticket", Answer: "aB3x"}) {
			t.Errorf("%s: with the answer, the service got %+v", name, got)
		}
	}
	// A test without a picture needs no body, and refuses one that is something else.
	h.indexerSites.calls = nil
	for body, status := range map[string]int{"{}": http.StatusOK, `{"picture":null}`: http.StatusOK, `{"account_id":"x"}`: http.StatusUnprocessableEntity, "[": http.StatusUnprocessableEntity} {
		if response := h.sendJSON(t, http.MethodPost, indexerSitePath+"/test", body, cookie); response.Code != status {
			t.Errorf("the body %s: %d %s, want %d", body, response.Code, response.Body, status)
		}
	}
	if len(h.indexerSites.calls) != 2 {
		t.Errorf("the service got %q", h.indexerSites.calls)
	}
}
