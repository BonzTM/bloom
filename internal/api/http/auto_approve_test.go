package http

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/config"
	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
	requestapp "github.com/BonzTM/bloom/internal/request"
)

// anyMovie knows a movie for every provider ID.
type anyMovie struct{ core.MetadataProvider }

func (anyMovie) Movie(_ context.Context, id string) (core.MetadataTitle, error) {
	movie := validRequestMovie()
	movie.ProviderID = id
	return movie, nil
}

// requestHarness adds the real request service and stores to the authority harness.
type requestHarness struct{ *authorityHarness }

func newRequestHarness(t *testing.T) requestHarness {
	t.Helper()
	h := requestHarness{newAuthorityHarness(t)}
	deps := h.deps()
	deps.RequestService = h.requestService()
	h.handler = New(config.HTTPConfig{WriteTimeout: 10 * time.Second, MaxBodyBytes: 1 << 16}, deps).Handler()
	return h
}

func (h requestHarness) requestService() *requestapp.Service {
	h.t.Helper()
	profiles, profileWriter, err := db.NewRequestProfileStores(h.pool, config.DriverSQLite)
	h.must(err)
	reader, writer, quotas, quotaWriter, quotaDeleter, err := db.NewRequestStores(h.pool, config.DriverSQLite)
	h.must(err)
	now := h.clock.Now()
	h.must(profileWriter.CreateRequestProfile(h.t.Context(), core.RequestProfile{
		ID: testRequestProfileID, Name: "Movies", Kinds: []core.MediaKind{core.MediaKindMovie},
		DownloadManagerKind: "radarr", DownloadManagerInstance: "main", QualityProfile: "1", RootFolder: "/movies",
		CreatedAt: now, UpdatedAt: now,
	}))
	closing, ok := writer.(interface {
		core.RequestCloser
		core.RequesterReader
		core.RequestAllowanceReader
	})
	usernames, named := h.accounts.(requestapp.RequesterUsernameReader)
	if !ok || !named {
		h.t.Fatal("the stores do not serve the request service")
	}
	service, err := requestapp.NewService(requestapp.Dependencies{
		Profiles: profiles, ProfileWriter: profileWriter, Requests: reader, Usernames: usernames, RequestWriter: writer,
		QuotaReader: quotas, QuotaWriter: quotaWriter, QuotaDeleter: quotaDeleter,
		Closer: closing, Requesters: closing, Allowances: closing, Metadata: anyMovie{}, Clock: h.clock,
	})
	h.must(err)
	return service
}

// person creates an account with a new role that allows one movie a week.
func (h requestHarness) person(owner *http.Cookie, name string, permissions ...core.Permission) *http.Cookie {
	h.t.Helper()
	role := h.createRole(owner, name+" role", permissions...)
	h.want(h.call(http.MethodPut, "/api/v1/roles/"+role.ID+"/request-quota", map[string]any{
		"movie_limit": 1, "movie_period_days": 7, "season_limit": 0, "season_period_days": 0,
	}, owner), http.StatusOK, "")
	h.addAccount(name, role.Name)
	return h.login(name)
}

func (h requestHarness) ask(cookie *http.Cookie, movie string, status int, code string) requestResponse {
	h.t.Helper()
	recorder := h.want(h.call(http.MethodPost, "/api/v1/requests", createRequestBody{
		Kind: core.MediaKindMovie, ProviderID: movie, ProfileID: testRequestProfileID, Seasons: []int{},
	}, cookie), status, code)
	if status != http.StatusCreated {
		return requestResponse{}
	}
	return decodeBody[requestResponse](h.t, recorder)
}

// AC-8: the new permission approves at once and keeps the quota. A member and an
// approver are the controls.
func TestAutoApproveKeepsTheQuota(t *testing.T) {
	h := newRequestHarness(t)
	h.addAccount("owner", "owner")
	owner := h.login("owner")
	trusted := h.person(owner, "trusted", core.PermissionRequestsCreate, core.PermissionRequestsReadOwn, core.PermissionRequestsAutoApprove)
	member := h.person(owner, "member1", core.PermissionRequestsCreate, core.PermissionRequestsReadOwn)
	approver := h.person(owner, "approver", core.PermissionRequestsCreate, core.PermissionRequestsApprove)

	approved := h.ask(trusted, "1", http.StatusCreated, "")
	if approved.Status != core.RequestApproved || approved.DecidedBy != approved.RequesterID {
		t.Fatalf("auto-approved request = %+v", approved)
	}
	h.ask(trusted, "2", http.StatusUnprocessableEntity, codeQuotaExceeded)
	if pending := h.ask(member, "3", http.StatusCreated, ""); pending.Status != core.RequestPending {
		t.Fatalf("member request = %+v", pending)
	}
	h.ask(member, "4", http.StatusUnprocessableEntity, codeQuotaExceeded)
	for _, movie := range []string{"5", "6"} {
		if got := h.ask(approver, movie, http.StatusCreated, ""); got.Status != core.RequestApproved {
			t.Fatalf("approver request = %+v", got)
		}
	}
	for cookie, want := range map[*http.Cookie]bool{trusted: true, member: true, approver: false} {
		allowance := decodeBody[requestAllowanceResponse](t, h.want(
			h.call(http.MethodGet, "/api/v1/requests/quota", nil, cookie), http.StatusOK, ""))
		if (allowance.Movies != nil) != want || want && allowance.Movies.Remaining != 0 {
			t.Fatalf("allowance = %+v, want a limit %v", allowance.Movies, want)
		}
	}
}

// AC-8 and AC-13: it gives no right over the requests of others, and none to ask.
func TestAutoApproveGivesNoOtherRight(t *testing.T) {
	h := newRequestHarness(t)
	h.addAccount("owner", "owner")
	owner := h.login("owner")
	trusted := h.person(owner, "trusted", core.PermissionRequestsCreate, core.PermissionRequestsReadOwn, core.PermissionRequestsAutoApprove)
	member := h.person(owner, "member1", core.PermissionRequestsCreate, core.PermissionRequestsReadOwn)
	silent := h.person(owner, "silent", core.PermissionRequestsAutoApprove)

	h.ask(silent, "1", http.StatusForbidden, codeForbidden)
	own, other := h.ask(trusted, "2", http.StatusCreated, ""), h.ask(member, "3", http.StatusCreated, "")
	path := "/api/v1/requests/" + other.ID
	h.want(h.call(http.MethodGet, path, nil, trusted), http.StatusNotFound, codeNotFound)
	h.want(h.call(http.MethodPost, path+"/cancel", nil, trusted), http.StatusNotFound, codeNotFound)
	for _, action := range []string{"/approve", "/decline", "/close"} {
		h.want(h.call(http.MethodPost, path+action, nil, trusted), http.StatusForbidden, codeForbidden)
	}
	h.want(h.call(http.MethodDelete, path, nil, trusted), http.StatusForbidden, codeForbidden)
	h.want(h.call(http.MethodGet, "/api/v1/requests/requesters", nil, trusted), http.StatusForbidden, codeForbidden)
	for cookie, want := range map[*http.Cookie][]string{trusted: {own.ID}, member: {other.ID}, owner: {own.ID, other.ID}} {
		list := decodeBody[requestsResponse](t, h.want(h.call(http.MethodGet, "/api/v1/requests", nil, cookie), http.StatusOK, ""))
		if len(list.Items) != len(want) {
			t.Fatalf("list = %+v, want %v", list.Items, want)
		}
		for _, item := range list.Items {
			if item.ID != want[0] && item.ID != want[len(want)-1] || item.ID == other.ID && item.Status != core.RequestPending {
				t.Fatalf("list = %+v, want %v", list.Items, want)
			}
		}
	}
}

// AC-13: nobody gives the permission without having it.
func TestAutoApproveIsGivenOnlyByItsHolders(t *testing.T) {
	h := newRequestHarness(t)
	h.addAccount("owner", "owner")
	target := h.addAccount("target", "member")
	owner := h.login("owner")
	h.createRole(owner, "Role admins", core.PermissionAdminRoles, core.PermissionAccountManageOwn, core.PermissionRequestsApprove,
		core.PermissionRequestsCreate, core.PermissionRequestsReadOwn, core.PermissionStatsReadOwn)
	h.addAccount("limited", "Role admins")
	limited, member := h.login("limited"), h.login("target")
	role := h.createRole(owner, "Trusted", core.PermissionRequestsAutoApprove)
	change := roleRequest{Name: "More", Permissions: []core.Permission{core.PermissionRequestsAutoApprove}}
	assignment := accountPath(target) + "/roles/" + role.ID

	h.want(h.call(http.MethodPost, "/api/v1/roles", change, member), http.StatusForbidden, codeForbidden)
	h.want(h.call(http.MethodPost, "/api/v1/roles", change, limited), http.StatusForbidden, codePermissionNotHeld)
	h.want(h.call(http.MethodPut, "/api/v1/roles/"+role.ID, roleRequest{Name: "Trusted"}, limited), http.StatusForbidden, codePermissionNotHeld)
	h.want(h.call(http.MethodPut, assignment, nil, limited), http.StatusForbidden, codePermissionNotHeld)
	holds := func() bool {
		me := decodeCurrentAccount(t, h.want(h.call(http.MethodGet, "/api/v1/auth/me", nil, member), http.StatusOK, ""))
		return core.Authority{Permissions: me.Permissions}.Holds(core.PermissionRequestsAutoApprove)
	}
	if holds() {
		t.Fatal("a refused change gave the permission")
	}
	h.want(h.call(http.MethodPut, assignment, nil, owner), http.StatusNoContent, "")
	if !holds() {
		t.Fatal("the owner could not give the permission")
	}
}
