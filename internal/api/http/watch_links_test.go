package http

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/telemetry"
)

func watchLinkServer(audit *recordingAudit) *Server {
	servers := newFakeMediaServerService()
	return &Server{
		logger: slog.New(slog.DiscardHandler), maxBodyBytes: 8192, mediaServerReader: servers, mediaServerManager: servers,
		audit: audit, auditFailureMetrics: telemetry.NopMetrics{},
	}
}

func TestTitleWatchLinksFollowAvailabilityAndViewer(t *testing.T) {
	server := watchLinkServer(&recordingAudit{})
	title := core.MetadataTitle{Kind: core.MediaKindMovie, ProviderID: "11"}
	operator := requestWithAccount(t, http.MethodGet, "/", "", core.PermissionAdminSettings)
	viewer := requestWithAccount(t, http.MethodGet, "/", "", core.PermissionRequestsReadOwn)
	for name, test := range map[string]struct {
		request      *http.Request
		availability core.TitleAvailability
		want         int
	}{
		"operator": {operator, core.TitleAvailable, 1}, "viewer": {viewer, core.TitlePartial, 0}, "absent": {operator, core.TitleNone, 0},
	} {
		links, err := server.titleWatchLinks(test.request, title, test.availability)
		if err != nil || links == nil || len(links) != test.want {
			t.Fatalf("%s links = %+v, %v; want %d", name, links, err, test.want)
		}
	}
}

func TestItemWatchLinksHideTheRegisteredAddress(t *testing.T) {
	server := watchLinkServer(&recordingAudit{})
	item := core.LibraryItem{MediaServerID: "33333333-3333-4333-8333-333333333333", ItemID: "44444444-4444-4444-8444-444444444444"}
	viewer := requestWithAccount(t, http.MethodGet, "/", "", core.PermissionStatsReadAll)
	if links, err := server.itemWatchLinks(viewer, item); err != nil || len(links) != 0 {
		t.Fatalf("viewer links = %+v, %v", links, err)
	}
	operator := requestWithAccount(t, http.MethodGet, "/", "", core.PermissionAdminSettings)
	links, err := server.itemWatchLinks(operator, item)
	if err != nil || len(links) != 1 || !strings.HasPrefix(links[0].URL, "https://media.example.test/web/") {
		t.Fatalf("operator links = %+v, %v", links, err)
	}
	item.Archived = true
	if links, err := server.itemWatchLinks(operator, item); err != nil || len(links) != 0 {
		t.Fatalf("archived links = %+v, %v", links, err)
	}
}

func TestSetMediaServerPublicURL(t *testing.T) {
	for name, test := range map[string]struct {
		body   string
		status int
	}{
		"set":     {`{"public_url":"https://watch.example.test"}`, http.StatusOK},
		"remove":  {`{"public_url":""}`, http.StatusOK},
		"script":  {`{"public_url":"javascript:alert(1)"}`, http.StatusUnprocessableEntity},
		"missing": {`{}`, http.StatusUnprocessableEntity},
	} {
		t.Run(name, func(t *testing.T) {
			audit := &recordingAudit{}
			server := watchLinkServer(audit)
			request := requestWithAccount(t, http.MethodPut, "/", test.body, core.PermissionAdminSettings)
			request.SetPathValue("id", "33333333-3333-4333-8333-333333333333")
			recorder := httptest.NewRecorder()
			server.handleSetMediaServerPublicURL(recorder, request)
			if recorder.Code != test.status {
				t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
			}
			if test.status == http.StatusOK {
				assertJSONMatchesSchema(t, loadOpenAPI(t), recorder.Body.Bytes(), "#/components/schemas/MediaServer")
				if events := audit.snapshot(); len(events) != 1 || events[0].Action != "media_server.public_url.set" {
					t.Fatalf("audit = %+v", events)
				}
			}
		})
	}
}
