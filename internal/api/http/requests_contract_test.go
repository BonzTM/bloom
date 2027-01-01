package http

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/httputil"
)

func TestPermissionRoutesRejectMissingAndInsufficientSessions(t *testing.T) {
	h := newAuthHarness(t, nil)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	h.authorization.mu.Lock()
	h.authorization.permissions["11111111-1111-4111-8111-111111111111"] = nil
	h.authorization.mu.Unlock()
	for _, route := range apiRouteInventory {
		if route.access != routePermission {
			continue
		}
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			handler, err := h.server.routeHandler(route)
			if err != nil {
				t.Fatalf("routeHandler: %v", err)
			}
			path := concreteRequestPath(route.path)
			missing := httptest.NewRecorder()
			handler.ServeHTTP(missing, httptest.NewRequest(route.method, path, nil))
			if missing.Code != http.StatusUnauthorized {
				t.Fatalf("missing session status = %d, want 401", missing.Code)
			}
			request := httptest.NewRequest(route.method, path, nil)
			request.AddCookie(cookie)
			forbidden := httptest.NewRecorder()
			handler.ServeHTTP(forbidden, request)
			if forbidden.Code != http.StatusForbidden {
				t.Fatalf("insufficient permission status = %d, want 403", forbidden.Code)
			}
		})
	}
}

func concreteRequestPath(pattern string) string {
	path := strings.ReplaceAll(pattern, "{id}", "33333333-3333-4333-8333-333333333333")
	return "https://bloom.test" + path
}

func TestRequestSliceOpenAPIDocumentsRequiredFailures(t *testing.T) {
	document := loadOpenAPI(t)
	expected := map[string]map[string][]string{
		"/api/v1/download-managers":                      {"get": {"401", "403", "422"}, "post": {"401", "403", "409", "415", "422", "502", "503"}},
		"/api/v1/download-managers/{id}":                 {"delete": {"401", "403", "404", "409", "422"}},
		"/api/v1/download-managers/{id}/options":         {"get": {"401", "403", "404", "422", "502", "503"}},
		"/api/v1/metadata/search":                        {"get": {"401", "403", "422", "502", "503"}},
		"/api/v1/metadata/discover/trending":             {"get": {"401", "403", "422", "502", "503"}},
		"/api/v1/metadata/discover/movies/popular":       {"get": {"401", "403", "422", "502", "503"}},
		"/api/v1/metadata/discover/series/popular":       {"get": {"401", "403", "422", "502", "503"}},
		"/api/v1/metadata/discover/movies/upcoming":      {"get": {"401", "403", "422", "502", "503"}},
		"/api/v1/metadata/discover/series/upcoming":      {"get": {"401", "403", "422", "502", "503"}},
		"/api/v1/metadata/discover/movies/genres/{id}":   {"get": {"401", "403", "422", "502", "503"}},
		"/api/v1/metadata/discover/series/genres/{id}":   {"get": {"401", "403", "422", "502", "503"}},
		"/api/v1/metadata/discover/movies/studios/{id}":  {"get": {"401", "403", "422", "502", "503"}},
		"/api/v1/metadata/discover/series/networks/{id}": {"get": {"401", "403", "422", "502", "503"}},
		"/api/v1/metadata/genres":                        {"get": {"401", "403", "422", "502", "503"}},
		"/api/v1/metadata/discover/movies":               {"get": {"401", "403", "422", "502", "503"}},
		"/api/v1/metadata/discover/series":               {"get": {"401", "403", "422", "502", "503"}},
		"/api/v1/metadata/watch-regions":                 {"get": {"401", "403", "502", "503"}},
		"/api/v1/metadata/watch-providers":               {"get": {"401", "403", "422", "502", "503"}},
		"/api/v1/metadata/studios/{id}":                  {"get": {"401", "403", "404", "422", "502", "503"}},
		"/api/v1/metadata/networks/{id}":                 {"get": {"401", "403", "404", "422", "502", "503"}},
		"/api/v1/metadata/keywords/{id}":                 {"get": {"401", "403", "404", "422", "502", "503"}},
		"/api/v1/metadata/people/{id}":                   {"get": {"401", "403", "404", "422", "502", "503"}},
		"/api/v1/metadata/collections/{id}":              {"get": {"401", "403", "404", "422", "502", "503"}},
		"/api/v1/metadata/movies/{id}":                   {"get": {"401", "403", "404", "422", "502", "503"}},
		"/api/v1/metadata/series/{id}":                   {"get": {"401", "403", "404", "422", "502", "503"}},
		"/api/v1/metadata/providers/tmdb/key":            {"get": {"401", "403"}, "put": {"401", "403", "415", "422", "502", "503"}, "delete": {"401", "403", "404"}},
		"/api/v1/metadata/providers/omdb/key":            {"get": {"401", "403"}, "put": {"401", "403", "415", "422", "502", "503"}, "delete": {"401", "403", "404"}},
		"/api/v1/metadata/movies/{id}/ratings":           {"get": {"401", "403", "404", "422", "502", "503"}},
		"/api/v1/metadata/series/{id}/ratings":           {"get": {"401", "403", "404", "422", "502", "503"}},
		"/api/v1/request-profiles":                       {"get": {"401", "403"}, "post": {"401", "403", "409", "415", "422"}},
		"/api/v1/request-profiles/{id}":                  {"put": {"401", "403", "404", "409", "415", "422"}, "delete": {"401", "403", "404", "409"}},
		"/api/v1/requests":                               {"get": {"401", "403", "422"}, "post": {"401", "403", "404", "409", "415", "422", "502", "503"}},
		"/api/v1/requests/{id}":                          {"get": {"401", "403", "404"}, "delete": {"401", "403", "404", "409"}},
		"/api/v1/requests/{id}/cancel":                   {"post": {"401", "403", "404", "409"}},
		"/api/v1/requests/{id}/close":                    {"post": {"401", "403", "404", "409", "415", "422"}},
		"/api/v1/requests/requesters":                    {"get": {"401", "403"}},
		"/api/v1/requests/quota":                         {"get": {"401", "403"}},
		"/api/v1/requests/{id}/progress":                 {"get": {"401", "403", "404", "502", "503"}},
		"/api/v1/requests/{id}/approve":                  {"post": {"401", "403", "404", "409", "415", "422"}},
		"/api/v1/requests/{id}/decline":                  {"post": {"401", "403", "404", "409", "415", "422"}},
		"/api/v1/roles/{id}/request-quota":               quotaContractStatuses(),
		"/api/v1/accounts/{id}/request-quota":            quotaContractStatuses(),
	}
	for path, methods := range expected {
		for method, statuses := range methods {
			operation, ok := document.Paths[path][method]
			if !ok {
				t.Errorf("%s %s is missing", method, path)
				continue
			}
			for _, status := range append(statuses, "500", "405") {
				if _, ok := operation.Responses[status]; !ok {
					t.Errorf("%s %s does not document %s", method, path, status)
				}
			}
		}
	}
}

func quotaContractStatuses() map[string][]string {
	return map[string][]string{
		"get": {"401", "403", "404"}, "put": {"401", "403", "415", "422"}, "delete": {"401", "403", "404"},
	}
}

func TestRequestSliceErrorCodes(t *testing.T) {
	tests := []struct {
		err    error
		status int
		code   string
		reason string
	}{
		{err: core.ErrNotFound, status: http.StatusNotFound, code: codeNotFound},
		{err: core.ErrAlreadyExists, status: http.StatusConflict, code: codeAlreadyExists},
		{err: core.ErrProfileInUse, status: http.StatusConflict, code: codeProfileInUse},
		{err: core.ErrMediaServerHasInvites, status: http.StatusConflict, code: codeMediaServerHasInvites},
		{err: core.ErrInvalidTransition, status: http.StatusConflict, code: codeInvalidTransition},
		{err: core.ErrQuotaExceeded, status: http.StatusUnprocessableEntity, code: codeQuotaExceeded},
		{err: core.ErrMetadataNotConfigured, status: http.StatusServiceUnavailable, code: codeMetadataNotConfigured},
		{err: core.ErrMetadataUnreachable, status: http.StatusBadGateway, code: codeMetadataProviderFailure, reason: reasonUnreachable},
		{err: core.ErrMetadataUnauthorized, status: http.StatusBadGateway, code: codeMetadataProviderFailure, reason: reasonUnauthorized},
		{err: core.ErrMetadataMalformed, status: http.StatusBadGateway, code: codeMetadataProviderFailure, reason: reasonMalformed},
		{err: core.ErrDownloadItemMissing, status: http.StatusNotFound, code: codeDownloadManagerNotFound},
		{err: core.ErrDownloadManagerInUse, status: http.StatusConflict, code: codeDownloadManagerInUse},
		{err: &core.DownloadManagerError{Kind: core.DownloadManagerUnauthorized}, status: http.StatusBadGateway, code: codeDownloadManagerFailure, reason: reasonUnauthorized},
		{err: &core.DownloadManagerError{Kind: core.DownloadManagerUnavailable}, status: http.StatusServiceUnavailable, code: codeDownloadManagerFailure, reason: reasonUnreachable},
		{err: core.ErrMetadataUnavailable, status: http.StatusServiceUnavailable, code: codeMetadataProviderFailure, reason: reasonUnavailable},
	}
	for _, testCase := range tests {
		t.Run(testCase.code, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "https://bloom.test/api/v1/requests", nil)
			request = request.WithContext(context.WithValue(request.Context(), requestIDKey, "request-1"))
			writeError(recorder, request, slog.New(slog.DiscardHandler), errors.Join(errors.New("boundary"), testCase.err))
			var response httputil.ErrorResponse
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatalf("decode error response: %v", err)
			}
			if recorder.Code != testCase.status || response.Code != testCase.code || response.Reason != testCase.reason {
				t.Fatalf("response = %d %+v, want %d %s reason %q", recorder.Code, response, testCase.status, testCase.code, testCase.reason)
			}
			assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/ErrorResponse")
		})
	}
}

func TestOtherErrorCodesNeverCarryAReason(t *testing.T) {
	tests := []error{
		core.ErrNotFound,
		core.ErrAlreadyExists,
		core.ErrDownloadItemMissing,
		&core.MediaServerError{Kind: core.MediaServerSaturated, Operation: "probe"},
		errors.New("internal failure"),
	}
	for _, testErr := range tests {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, "https://bloom.test/api/v1/requests", nil)
		writeError(recorder, request, slog.New(slog.DiscardHandler), testErr)
		envelope := decodeEnvelope(t, recorder)
		if envelope.Reason != "" || strings.Contains(recorder.Body.String(), `"reason"`) {
			t.Errorf("error %T produced reason: %s", testErr, recorder.Body.String())
		}
	}
}

func TestRequestStateChangingRoutesHaveCSRFAuditResources(t *testing.T) {
	patterns := []string{
		"/api/v1/download-managers", "/api/v1/download-managers/{id}",
		"/api/v1/metadata/providers/tmdb/key", "/api/v1/metadata/providers/omdb/key",
		"/api/v1/request-profiles", "/api/v1/request-profiles/{id}",
		"/api/v1/requests", "/api/v1/requests/{id}/approve", "/api/v1/requests/{id}/decline",
		"/api/v1/roles/{id}/request-quota", "/api/v1/accounts/{id}/request-quota",
	}
	for _, pattern := range patterns {
		path := strings.TrimPrefix(concreteRequestPath(pattern), "https://bloom.test")
		if got := csrfAuditResource(apiRouteInventory, path); got == auditResourceRouteUnmatched {
			t.Errorf("csrfAuditResource(%q) = %q", path, got)
		}
	}
}

const emptyDetailsWire = `{"tagline":"","status":"","certification":"","runtime_minutes":0,"vote_average":0,` +
	`"vote_count":0,"original_language":"","imdb_id":"","trailer_youtube_key":"","budget":0,"revenue":0,"genres":[],` +
	`"keywords":[],"production_countries":[],"studios":[],"release_dates":[],"watch_providers":[],"cast":[],"crew":[],` +
	`"recommendations":[],"similar":[]}`

func TestRequestSliceResponseSchemasAcceptWireFixtures(t *testing.T) {
	document := loadOpenAPI(t)
	fixtures := map[string]string{
		"#/components/schemas/RequestersResponse":       `{"items":[{"account_id":"11111111-1111-4111-8111-111111111111","username":"alice"}]}`,
		"#/components/schemas/RequestAllowance":         `{"movies":{"limit":5,"used":2,"remaining":3,"period_days":7},"seasons":null}`,
		"#/components/schemas/MetadataTitleDetail":      `{"kind":"movie","provider":"tmdb","provider_id":"11","title":"Film","year":2026,"overview":"Plot","poster_path":"/film.jpg","backdrop_path":"/film-wide.jpg","request_state":"none","availability":"available","subscribed":true,"watch_links":[{"server_name":"Home","url":"https://watch.example.test/web/#/details?id=1"}],"claimed_profile_ids":["22222222-2222-4222-8222-222222222222"],"details":` + emptyDetailsWire + `}`,
		"#/components/schemas/MetadataSeries":           `{"kind":"series","provider":"tmdb","provider_id":"12","title":"Show","year":2026,"overview":"Plot","poster_path":"/show.jpg","backdrop_path":"/show-wide.jpg","request_state":"none","availability":"partial","subscribed":false,"watch_links":[],"seasons":[{"number":1,"name":"Season 1","episode_count":8,"availability":"partial","requested":"processing","episodes_available":2,"episodes_aired":4,"claimed_profile_ids":[],"air_date":"2026-01-02T00:00:00Z"}],"details":` + emptyDetailsWire[:len(emptyDetailsWire)-1] + `,"series":{"creators":[],"networks":[],"season_count":1,"episode_count":8,"in_production":false}}}`,
		"#/components/schemas/MetadataDiscoverResponse": `{"items":[{"kind":"movie","provider":"tmdb","provider_id":"11","title":"Film","year":2026,"overview":"Plot","poster_path":"/film.jpg","backdrop_path":"/film-wide.jpg","request_state":"pending","availability":"requested"}],"next_cursor":"Mg"}`,
		"#/components/schemas/MetadataGenresResponse":   `{"items":[{"id":28,"name":"Action"}]}`,
		"#/components/schemas/RequestProfile":           `{"id":"33333333-3333-4333-8333-333333333333","name":"Default","kinds":["movie"],"download_manager_kind":"radarr","download_manager_instance":"main","quality_profile":"Any","root_folder":"/media","tags":[],"separate_copy":false,"anime":false,"created_at":"2026-09-23T12:00:00Z","updated_at":"2026-09-23T12:00:00Z"}`,
		"#/components/schemas/MediaRequest":             `{"id":"33333333-3333-4333-8333-333333333333","kind":"movie","provider":"tmdb","provider_id":"11","title":"Film","year":2026,"poster_path":"/film.jpg","requester_account_id":"11111111-1111-4111-8111-111111111111","requester_username":"alice","profile_id":"22222222-2222-4222-8222-222222222222","status":"pending","seasons":[],"decision_reason":"","failure_reason":"","download_manager_id":"","download_manager_item_id":"","dispatch_quality_profile":"","dispatch_root_folder":"","dispatch_tags":[],"decided_by_account_id":"","created_at":"2026-09-23T12:00:00Z","updated_at":"2026-09-23T12:00:00Z"}`,
		"#/components/schemas/RequestQuota":             `{"scope_id":"33333333-3333-4333-8333-333333333333","movie_limit":5,"movie_period_days":30,"season_limit":10,"season_period_days":30}`,
	}
	for schema, fixture := range fixtures {
		assertJSONMatchesSchema(t, document, []byte(fixture), schema)
	}
}

func TestMediaRequestContractRequiresBoundedRequesterUsername(t *testing.T) {
	document := loadOpenAPI(t)
	schema := document.validator.Components.Schemas["MediaRequest"].Value
	required := slices.Contains(schema.Required, "requester_username")
	property := schema.Properties["requester_username"].Value
	if !required || property == nil {
		t.Fatal("MediaRequest requester_username is not required")
	}
	if got := fmt.Sprint(property.Extensions["x-max-bytes"]); got != "256" {
		t.Fatalf("requester_username x-max-bytes = %s, want 256", got)
	}
}

func TestMetadataKeyContractRequiresReadAccessToken(t *testing.T) {
	document := loadOpenAPI(t)
	schemaRef := "#/components/schemas/MetadataKeyRequest"
	property := document.validator.Components.Schemas["MetadataKeyRequest"].Value.Properties["api_key"].Value
	if property == nil {
		t.Fatal("MetadataKeyRequest api_key property is missing")
	}
	if property.MinLength != 100 || property.MaxLength == nil || *property.MaxLength != 4096 {
		t.Fatalf("api_key length = %d..%v, want 100..4096", property.MinLength, property.MaxLength)
	}
	if !strings.Contains(property.Description, "API Read Access Token") || property.Pattern == "" {
		t.Fatalf("api_key description/pattern = %q / %q", property.Description, property.Pattern)
	}
	if err := validateOpenAPIValue(document, schemaRef, map[string]any{"api_key": testMetadataReadAccessToken}); err != nil {
		t.Fatalf("contract rejected Read Access Token: %v", err)
	}
	if err := validateOpenAPIValue(document, schemaRef, map[string]any{"api_key": "0123456789abcdef0123456789abcdef"}); err == nil {
		t.Fatal("contract accepted v3 API key")
	}
}
