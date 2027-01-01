package http

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

func TestRequestProfileKeepsAnimeSetting(t *testing.T) {
	for name, test := range map[string]struct {
		kinds, anime string
		status       int
		stored       bool
		wire         string
	}{
		"on":            {kinds: `["series"]`, anime: `,"anime":true`, status: http.StatusCreated, stored: true, wire: `"anime":true`},
		"left out":      {kinds: `["series"]`, status: http.StatusCreated, wire: `"anime":false`},
		"for movies":    {kinds: `["movie"]`, anime: `,"anime":true`, status: http.StatusUnprocessableEntity, wire: `"code":"validation_failed"`},
		"not a boolean": {kinds: `["series"]`, anime: `,"anime":"yes"`, status: http.StatusUnprocessableEntity, wire: `"code":"validation_failed"`},
	} {
		t.Run(name, func(t *testing.T) {
			store := &requestHandlerStore{}
			server := newRequestHandlerServer(newHandlerRequestServiceWithStore(t, store), &recordingAudit{})
			body := `{"name":"Anime","kinds":` + test.kinds + `,"download_manager_kind":"sonarr","download_manager_instance":"main",` +
				`"quality_profile":"Any","root_folder":"/anime","tags":[]` + test.anime + `}`
			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/request-profiles", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request = request.WithContext(context.WithValue(request.Context(), accountKey, core.Account{ID: testRequestAccountID}))
			recorder := httptest.NewRecorder()
			server.handleCreateRequestProfile(recorder, request)
			if recorder.Code != test.status || store.profile.Anime != test.stored {
				t.Fatalf("status = %d, stored = %+v: %s", recorder.Code, store.profile, recorder.Body.String())
			}
			if !bytes.Contains(recorder.Body.Bytes(), []byte(test.wire)) {
				t.Fatalf("body = %s, want %s", recorder.Body.String(), test.wire)
			}
		})
	}
}
