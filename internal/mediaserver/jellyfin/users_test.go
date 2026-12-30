package jellyfin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/BonzTM/bloom/internal/core"
)

const managedUserID = "44444444-4444-4444-8444-444444444444"

// managedUserServer serves one user and records every write it receives.
type managedUserServer struct {
	user   string
	writes []string
	body   map[string]json.RawMessage
}

func (s *managedUserServer) start(t *testing.T) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if s.user == "" {
				http.NotFound(w, r)
				return
			}
			_, _ = fmt.Fprint(w, s.user)
			return
		}
		s.writes = append(s.writes, r.Method+" "+r.URL.RequestURI())
		if r.Method == http.MethodPost {
			s.body = nil
			if err := json.NewDecoder(r.Body).Decode(&s.body); err != nil {
				t.Errorf("decode write body: %v", err)
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	return newTestClient(t, server, nil)
}

func managedUserJSON(policy string) string {
	return `{"Id":"` + managedUserID + `","Name":"sam","Policy":{` + policy + `}}`
}

func TestListManagedUsersMapsPolicyAndSkipsUnusableRecords(t *testing.T) {
	upstream := &managedUserServer{user: `[
		{"Id":"44444444444444448444444444444444","Name":"sam","LastLoginDate":"2026-12-01T10:00:00Z","LastActivityDate":"2026-12-02T10:00:00.1234567Z",
		 "Policy":{"IsAdministrator":false,"IsDisabled":true,"EnableAllFolders":false,"EnabledFolders":["f137a2dd21bbc1b99aa5c0f6bf02a805"],
		 "EnableContentDownloading":true,"EnableLiveTvAccess":false,"MaxActiveSessions":2,"RemoteClientBitrateLimit":8000000}},
		{"Id":"55555555-5555-4555-8555-555555555555","Name":"root","Policy":{"IsAdministrator":true,"EnableAllFolders":true}},
		{"Id":"66666666-6666-4666-8666-666666666666","Name":"no-policy"},
		{"Name":"no-id","Policy":{"IsAdministrator":false}}]`}
	got, err := upstream.start(t).ListManagedUsers(t.Context())
	if err != nil {
		t.Fatalf("ListManagedUsers: %v", err)
	}
	if got.Skipped != 2 || len(got.Users) != 2 {
		t.Fatalf("users = %+v", got)
	}
	sam := got.Users[0]
	wantSeen := time.Date(2026, 12, 2, 10, 0, 0, 123456000, time.UTC)
	if sam.ID != managedUserID || sam.Administrator || !sam.Disabled || !sam.AllowDownloads || sam.AllowLiveTV ||
		sam.MaxActiveSessions != 2 || sam.RemoteBitrateLimit != 8_000_000 ||
		sam.LastSeenAt == nil || !sam.LastSeenAt.Equal(wantSeen) ||
		sam.Libraries.All || !slices.Equal(sam.Libraries.IDs, []string{"f137a2dd21bbc1b99aa5c0f6bf02a805"}) {
		t.Fatalf("mapped user = %+v", sam)
	}
	if root := got.Users[1]; !root.Administrator || !root.Libraries.All || root.LastSeenAt != nil {
		t.Fatalf("mapped administrator = %+v", root)
	}
}

func TestUpdateUserPolicyPreservesUnknownFields(t *testing.T) {
	upstream := &managedUserServer{user: managedUserJSON(`"IsAdministrator":false,"IsDisabled":false,
		"AuthenticationProviderId":"auth","FutureField":{"Nested":[1,2.50]},"BlockedTags":["x"],"MaxActiveSessions":0`)}
	client := upstream.start(t)
	err := client.UpdateUserPolicy(t.Context(), managedUserID, core.MediaUserPolicyChange{
		Disabled: new(true),
		// A library GUID is a hash without hyphens or an RFC 9562 version.
		Libraries: &core.MediaUserLibraryAccess{IDs: []string{"f137a2dd21bbc1b99aa5c0f6bf02a805"}},
		Limits: core.MediaUserLimits{
			AllowDownloads: new(false), AllowLiveTV: new(false),
			MaxActiveSessions: new(3), RemoteBitrateLimit: new(int64(4_000_000)),
		},
	})
	if err != nil {
		t.Fatalf("UpdateUserPolicy: %v", err)
	}
	want := map[string]string{
		"IsAdministrator": `false`, "IsDisabled": `true`, "AuthenticationProviderId": `"auth"`,
		"FutureField": `{"Nested":[1,2.50]}`, "BlockedTags": `["x"]`, "EnableAllFolders": `false`,
		"EnabledFolders":           `["f137a2dd-21bb-c1b9-9aa5-c0f6bf02a805"]`,
		"EnableContentDownloading": `false`, "EnableLiveTvAccess": `false`,
		"MaxActiveSessions": `3`, "RemoteClientBitrateLimit": `4000000`,
	}
	if len(upstream.body) != len(want) {
		t.Fatalf("posted policy = %s", upstream.body)
	}
	for field, value := range want {
		if string(upstream.body[field]) != value {
			t.Errorf("policy %s = %s, want %s", field, upstream.body[field], value)
		}
	}
}

func TestUserWritesRefuseAdministratorsAndUnknownPolicies(t *testing.T) {
	for _, upstream := range []struct {
		name, policy string
		refused      func(error) bool
	}{
		{"administrator", `"IsAdministrator":true`, func(err error) bool { return errors.Is(err, core.ErrMediaUserAdministrator) }},
		{"administrator flag missing", `"IsDisabled":false`, isMalformed},
		{"administrator flag null", `"IsAdministrator":null`, isMalformed},
		{"administrator flag not boolean", `"IsAdministrator":"no"`, isMalformed},
	} {
		for name, write := range map[string]func(*Client) error{
			"policy": func(c *Client) error {
				return c.UpdateUserPolicy(t.Context(), managedUserID, core.MediaUserPolicyChange{Disabled: new(true)})
			},
			"delete":   func(c *Client) error { return c.DeleteUser(t.Context(), managedUserID) },
			"password": func(c *Client) error { return c.SetUserPassword(t.Context(), managedUserID, "a-long-new-password") },
		} {
			t.Run(upstream.name+"/"+name, func(t *testing.T) {
				server := &managedUserServer{user: managedUserJSON(upstream.policy)}
				if err := write(server.start(t)); !upstream.refused(err) {
					t.Fatalf("error = %v", err)
				}
				if len(server.writes) != 0 {
					t.Fatalf("writes = %v, want none", server.writes)
				}
			})
		}
	}
}

func isMalformed(err error) bool {
	mediaErr, ok := errors.AsType[*core.MediaServerError](err)
	return ok && mediaErr.Kind == core.MediaServerMalformed
}

func TestUserWritesOnMissingUser(t *testing.T) {
	server := &managedUserServer{}
	client := server.start(t)
	if err := client.DeleteUser(t.Context(), managedUserID); err != nil {
		t.Fatalf("DeleteUser of a missing user = %v, want success", err)
	}
	if err := client.SetUserPassword(t.Context(), managedUserID, "a-long-new-password"); !isMediaNotFound(err) {
		t.Fatalf("SetUserPassword = %v, want not found", err)
	}
	if _, found, err := client.FindManagedUser(t.Context(), managedUserID); found || err != nil {
		t.Fatalf("FindManagedUser = %v, %v", found, err)
	}
	if len(server.writes) != 0 {
		t.Fatalf("writes = %v, want none", server.writes)
	}
}

func TestSetUserPasswordSetsInsteadOfBlanking(t *testing.T) {
	server := &managedUserServer{user: managedUserJSON(`"IsAdministrator":false`)}
	if err := server.start(t).SetUserPassword(t.Context(), managedUserID, "a-long-new-password"); err != nil {
		t.Fatalf("SetUserPassword: %v", err)
	}
	if !slices.Equal(server.writes, []string{"POST /Users/Password?userId=" + managedUserID}) {
		t.Fatalf("writes = %v", server.writes)
	}
	if string(server.body["NewPw"]) != `"a-long-new-password"` || string(server.body["ResetPassword"]) != "false" || len(server.body) != 2 {
		t.Fatalf("password body fields = %d", len(server.body))
	}
}

func TestUserWritesRejectInvalidInput(t *testing.T) {
	client := (&managedUserServer{user: managedUserJSON(`"IsAdministrator":false`)}).start(t)
	disabled := core.MediaUserPolicyChange{Disabled: new(true)}
	for name, err := range map[string]error{
		"path in user id": client.UpdateUserPolicy(t.Context(), "../System", disabled),
		"empty change":    client.UpdateUserPolicy(t.Context(), managedUserID, core.MediaUserPolicyChange{}),
		"sessions": client.UpdateUserPolicy(t.Context(), managedUserID, core.MediaUserPolicyChange{
			Limits: core.MediaUserLimits{MaxActiveSessions: new(-1)},
		}),
		"delete id":      client.DeleteUser(t.Context(), "x"),
		"empty password": client.SetUserPassword(t.Context(), managedUserID, ""),
	} {
		if !errors.Is(err, core.ErrInvalidArgument) {
			t.Errorf("%s error = %v, want invalid argument", name, err)
		}
	}
}
