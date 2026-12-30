package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	notifyapp "github.com/BonzTM/bloom/internal/notify"
)

const historyTestAccount = "11111111-1111-4111-8111-111111111111"

func (h authHarness) grantOnly(permissions ...core.Permission) {
	h.authorization.mu.Lock()
	defer h.authorization.mu.Unlock()
	h.authorization.permissions[historyTestAccount] = permissions
}

func TestExportWatchesNeedsSettingsAndEveryonesStatistics(t *testing.T) {
	const path = "/api/v1/exports/watches"
	for name, permissions := range map[string][]core.Permission{
		"settings only":   {core.PermissionAdminSettings},
		"statistics only": {core.PermissionStatsReadAll},
	} {
		t.Run(name, func(t *testing.T) {
			h := newAuthHarness(t, nil)
			h.grantOnly(permissions...)
			recorder := h.request(t, http.MethodGet, path, "", sessionCookie(t, h.login(t, "alice", "secret-password")))
			if recorder.Code != http.StatusForbidden {
				t.Fatalf("export = %d %s", recorder.Code, recorder.Body)
			}
		})
	}
	index := slices.IndexFunc(apiRouteInventory, func(route apiRoute) bool { return route.path == path })
	if route := apiRouteInventory[index]; route.permission != core.PermissionAdminSettings || route.alsoPermission != core.PermissionStatsReadAll {
		t.Fatalf("export route = %+v", route)
	}
}

func TestPlaybackChannelNeedsEveryonesStatistics(t *testing.T) {
	const plain = `{"kind":"webhook","name":"Webhook","enabled":true,"subscriptions":["created"],"subject_template":"","body_template":"","webhook":{"url":"https://example.test/hook","shared_secret":"secret","allow_insecure":false,"allow_private":false}}`
	input := strings.Replace(plain, `"created"`, `"`+string(core.NotificationEventPlaybackSessionStarted)+`"`, 1)
	h := newAuthHarness(t, nil)
	h.server.notificationManager = registeringNotificationManager{&notificationContractManager{}}
	h.grantOnly(core.PermissionAdminSettings)
	cookie := sessionCookie(t, h.login(t, "alice", "secret-password"))
	send := func(method, path, body string) int {
		index := slices.IndexFunc(notificationRoutes(), func(route apiRoute) bool {
			return route.method == method && strings.HasPrefix(path, strings.TrimSuffix(route.path, "/{id}"))
		})
		handler, err := h.server.routeHandler(notificationRoutes()[index])
		if err != nil {
			t.Fatal(err)
		}
		request := notificationHandlerRequest(method, path, body)
		request.SetPathValue("id", "33333333-3333-4333-8333-333333333333")
		request.AddCookie(cookie)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code == http.StatusForbidden && decodeEnvelope(t, recorder).Code != codePermissionNotHeld {
			t.Fatalf("%s %s = %s", method, path, recorder.Body)
		}
		return recorder.Code
	}
	const list = "/api/v1/notification-channels"
	item := list + "/33333333-3333-4333-8333-333333333333"
	if got := send(http.MethodPost, list, input); got != http.StatusForbidden {
		t.Fatalf("create playback channel = %d", got)
	}
	if got := send(http.MethodPut, item, input); got != http.StatusForbidden {
		t.Fatalf("update playback channel = %d", got)
	}
	if got := send(http.MethodPost, list, plain); got != http.StatusCreated {
		t.Fatalf("create request channel = %d", got)
	}
	h.grantOnly(core.PermissionAdminSettings, core.PermissionStatsReadAll)
	if got := send(http.MethodPost, list, input); got != http.StatusCreated {
		t.Fatalf("create playback channel with stats.read.all = %d", got)
	}
}

type registeringNotificationManager struct{ *notificationContractManager }

func (m registeringNotificationManager) Register(ctx context.Context, input notifyapp.RegistrationInput) (core.NotificationRegistration, error) {
	return m.Update(ctx, historyTestAccount, input)
}
