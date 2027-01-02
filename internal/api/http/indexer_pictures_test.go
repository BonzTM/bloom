package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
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
}

// Whoever sends a picture sends both parts of it. Nothing of the site happens otherwise, because
// the person would only get another picture, and never know why.
func TestPictureWithoutItsParts(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	long := strings.Repeat("x", 101)
	for picture, field := range map[string]string{
		`null`: "picture", `{}`: "picture.ticket", `"x"`: "body", `{"ticket":"t"}`: "picture.answer", `{"ticket":"t","answer":"  "}`: "picture.answer",
		`{"answer":"x"}`: "picture.ticket", `{"ticket":"t","answer":"` + long + `"}`: "picture.answer",
		`{"ticket":"t","answer":"x","more":1}`: "body",
	} {
		for path, body := range map[string]string{
			indexerSitePath + "/test": `{"picture":` + picture + `}`,
			indexerSitesPath:          strings.TrimSuffix(indexerSiteBody, "}") + `,"picture":` + picture + `}`,
		} {
			response := h.sendJSON(t, http.MethodPost, path, body, cookie)
			if response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), `"field":"`+field+`"`) {
				t.Errorf("%.40s at %s: %d %s, want 422 for %s", picture, path, response.Code, response.Body, field)
			}
		}
	}
	for body, field := range map[string]string{`{"picture":null}`: "picture", "[": "body", `{"account_id":"x"}`: "body"} {
		if response := h.sendJSON(t, http.MethodPost, indexerSitePath+"/test", body, cookie); response.Code != http.StatusUnprocessableEntity || !strings.Contains(response.Body.String(), `"field":"`+field+`"`) {
			t.Errorf("the body %s: %d %s, want 422 for %s", body, response.Code, response.Body, field)
		}
	}
	if len(h.indexerSites.calls) != 0 {
		t.Errorf("the service got %q", h.indexerSites.calls)
	}
	// The harness takes no body of this size.
	longest := strings.Repeat("t", core.MaxIndexerPictureTicket)
	if wrong := (pictureAnswer{ticket: longest + "t", answer: "x", isSent: true}).wrong(); len(wrong) != 1 || wrong[0].Field != "picture.ticket" {
		t.Errorf("a long ticket: %+v", wrong)
	}
	if wrong := (pictureAnswer{ticket: longest, answer: "x", isSent: true}).wrong(); wrong != nil {
		t.Errorf("the longest ticket: %+v", wrong)
	}
	if limit := loadOpenAPI(t).validator.Components.Schemas["PictureAnswer"].Value.Properties["ticket"].Value.MaxLength; limit == nil || *limit != core.MaxIndexerPictureTicket {
		t.Errorf("the contract has the limit %v, want %d", limit, core.MaxIndexerPictureTicket)
	}
	// The longest answer, in letters and not in bytes.
	most := `{"picture":{"ticket":"t","answer":" ` + strings.Repeat("ж", 100) + ` "}}`
	if response := h.sendJSON(t, http.MethodPost, indexerSitePath+"/test", most, cookie); response.Code != http.StatusOK || h.indexerSites.picture.Answer != strings.Repeat("ж", 100) {
		t.Errorf("100 letters: %d %s, and the service got %q", response.Code, response.Body, h.indexerSites.picture.Answer)
	}
}

// A script can send an empty object with a test, as some clients do by themselves. That is no
// picture, and no mistake. A test without a body needs no content type, also when the client does
// not say how long its body is. One with a body needs it.
func TestBodyOfATest(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	const good = `{"picture":{"ticket":"t","answer":"x"}}`
	for name, test := range map[string]struct {
		body, kind string
		chunked    bool
		status     int
		answer     string
	}{
		"none":                            {status: http.StatusOK},
		"none, of an unknown length":      {chunked: true, status: http.StatusOK},
		"none, with a type":               {kind: "application/json", chunked: true, status: http.StatusOK},
		"an empty object":                 {body: "{}", kind: "application/json", status: http.StatusOK},
		"nothing in it":                   {body: "null", kind: "application/json", status: http.StatusOK},
		"a picture":                       {body: good, kind: "application/json", status: http.StatusOK, answer: "x"},
		"a picture, of an unknown length": {body: good, kind: "application/json", chunked: true, status: http.StatusOK, answer: "x"},
		"a picture without a type":        {body: good, status: http.StatusUnsupportedMediaType},
		"a form, of an unknown length":    {body: "picture=1", kind: "application/x-www-form-urlencoded", chunked: true, status: http.StatusUnsupportedMediaType},
	} {
		h.indexerSites.picture = indexer.PictureWish{}
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "https://bloom.test"+indexerSitePath+"/test", strings.NewReader(test.body))
		if test.chunked {
			request.ContentLength, request.TransferEncoding = -1, []string{"chunked"}
		}
		if test.kind != "" {
			request.Header.Set("Content-Type", test.kind)
		}
		request.Header.Set("Sec-Fetch-Site", "same-origin")
		request.AddCookie(cookie)
		response := httptest.NewRecorder()
		h.h.ServeHTTP(response, request)
		if response.Code != test.status || h.indexerSites.picture.Answer != test.answer {
			t.Errorf("%s: %d %s, and the service got %+v", name, response.Code, response.Body, h.indexerSites.picture)
		}
	}
}

// An unknown site is not there, whatever the body says.
func TestEmptyBodyForAnUnknownSite(t *testing.T) {
	h, cookie := newIndexerHarness(t)
	h.indexerSites.err = core.ErrNotFound
	if response := h.sendJSON(t, http.MethodPost, indexerSitePath+"/test", "{}", cookie); response.Code != http.StatusNotFound {
		t.Errorf("%d %s, want 404", response.Code, response.Body)
	}
}
