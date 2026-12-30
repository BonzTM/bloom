package jellyfin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

const (
	testUserID       = "44444444-4444-4444-8444-444444444444"
	passwordCanary   = "canary-password-91b7"
	userTokenCanary  = "canary-token-0c55"
	authenticatedDTO = `{"User":{"Id":"` + testUserID + `","Name":"mia","Policy":{"IsDisabled":%t,"IsAdministrator":true,"AuthenticationProviderId":"x","PasswordResetProviderId":"x"}},"AccessToken":"` + userTokenCanary + `"}`
)

type passwordServer struct {
	mu            sync.Mutex
	status        int
	body          string
	releaseStatus int
	attempts      int
	releases      []string
	authorization string
	credentials   map[string]string
}

func (s *passwordServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.Method + " " + r.URL.Path {
	case "POST /Users/AuthenticateByName":
		s.attempts++
		s.authorization = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&s.credentials); err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		w.WriteHeader(s.status)
		if _, err := io.WriteString(w, s.body); err != nil {
			return
		}
	case "POST /Sessions/Logout":
		s.releases = append(s.releases, r.Header.Get("Authorization"))
		w.WriteHeader(s.releaseStatus)
	default:
		http.NotFound(w, r)
	}
}

func verifyAgainst(t *testing.T, handler *passwordServer) (core.MediaUser, error) {
	t.Helper()
	server := httptest.NewServer(handler)
	defer server.Close()
	return newTestClient(t, server, nil).VerifyUserPassword(t.Context(), "Mia Wong", passwordCanary)
}

func TestVerifyUserPasswordReturnsIdentityAndReleasesToken(t *testing.T) {
	handler := &passwordServer{status: http.StatusOK, body: fmt.Sprintf(authenticatedDTO, false), releaseStatus: http.StatusNoContent}
	user, err := verifyAgainst(t, handler)
	if err != nil || user.ID != testUserID || user.Name != "mia" {
		t.Fatalf("VerifyUserPassword = %+v, %v", user, err)
	}
	if handler.credentials["Username"] != "Mia Wong" || handler.credentials["Pw"] != passwordCanary {
		t.Fatalf("credentials sent = %v", handler.credentials)
	}
	if strings.Contains(handler.authorization, "Token=") || strings.Contains(handler.authorization, testAPIKey) {
		t.Fatalf("password check carried Bloom's API key: %q", handler.authorization)
	}
	if !strings.Contains(handler.authorization, `DeviceId="`+testDeviceID+`-sign-in"`) {
		t.Fatalf("password check authorization = %q", handler.authorization)
	}
	if len(handler.releases) != 1 || !strings.Contains(handler.releases[0], `Token="`+userTokenCanary+`"`) {
		t.Fatalf("token releases = %q", handler.releases)
	}
}

func TestVerifyUserPasswordRefusals(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
		reason core.CredentialFailureReason
	}{
		{"wrong password", http.StatusUnauthorized, "", core.CredentialBadPassword},
		{"restricted user", http.StatusForbidden, "", core.CredentialDisabled},
		{"disabled user in answer", http.StatusOK, fmt.Sprintf(authenticatedDTO, true), core.CredentialDisabled},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := &passwordServer{status: test.status, body: test.body, releaseStatus: http.StatusNoContent}
			_, err := verifyAgainst(t, handler)
			var failure *core.CredentialFailure
			if !errors.As(err, &failure) || failure.Reason != test.reason {
				t.Fatalf("error = %v, want reason %s", err, test.reason)
			}
			if test.status == http.StatusOK && len(handler.releases) != 1 {
				t.Fatal("token of a disabled user was not released")
			}
		})
	}
}

func TestVerifyUserPasswordServerFailuresAreNotWrongPasswords(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
		kind   core.MediaServerErrorKind
	}{
		{"overloaded", http.StatusServiceUnavailable, "", core.MediaServerUnavailable},
		{"broken", http.StatusInternalServerError, "", core.MediaServerUnavailable},
		{"not a media server", http.StatusOK, "<html>", core.MediaServerMalformed},
		{"no user", http.StatusOK, `{"AccessToken":"` + userTokenCanary + `"}`, core.MediaServerMalformed},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := &passwordServer{status: test.status, body: test.body, releaseStatus: http.StatusNoContent}
			_, err := verifyAgainst(t, handler)
			var mediaErr *core.MediaServerError
			if !errors.As(err, &mediaErr) || mediaErr.Kind != test.kind || errors.Is(err, core.ErrInvalidCredentials) {
				t.Fatalf("error = %v, want kind %s", err, test.kind)
			}
			if handler.attempts != 1 {
				t.Fatalf("attempts = %d, want 1", handler.attempts)
			}
			for _, secret := range []string{passwordCanary, userTokenCanary} {
				if strings.Contains(fmt.Sprintf("%+v", err), secret) {
					t.Fatalf("error contains a secret: %v", err)
				}
			}
		})
	}
}

func TestVerifyUserPasswordIgnoresFailedTokenRelease(t *testing.T) {
	handler := &passwordServer{status: http.StatusOK, body: fmt.Sprintf(authenticatedDTO, false), releaseStatus: http.StatusInternalServerError}
	if _, err := verifyAgainst(t, handler); err != nil {
		t.Fatalf("a failed token release failed the sign-in: %v", err)
	}
}

func TestVerifyUserPasswordRejectsInvalidInputWithoutACall(t *testing.T) {
	handler := &passwordServer{status: http.StatusOK}
	server := httptest.NewServer(handler)
	defer server.Close()
	client := newTestClient(t, server, nil)
	for _, credentials := range [][2]string{{"", "x"}, {"mia", ""}, {strings.Repeat("a", 65), "x"}, {"a\nb", "x"}} {
		if _, err := client.VerifyUserPassword(t.Context(), credentials[0], credentials[1]); !errors.Is(err, core.ErrInvalidArgument) {
			t.Fatalf("VerifyUserPassword(%q) = %v", credentials[0], err)
		}
	}
	if handler.attempts != 0 {
		t.Fatalf("attempts = %d, want none", handler.attempts)
	}
}

func TestMediaUserStatusesReportsEveryUserOrFails(t *testing.T) {
	const other = "55555555-5555-4555-8555-555555555555"
	policy := `"Policy":{"IsDisabled":%t,"AuthenticationProviderId":"x","PasswordResetProviderId":"x"}`
	for name, test := range map[string]struct {
		status int
		body   string
		want   map[string]bool
	}{
		"users":          {http.StatusOK, `[{"Id":"` + testUserID + `",` + fmt.Sprintf(policy, true) + `},{"Id":"` + other + `",` + fmt.Sprintf(policy, false) + `}]`, map[string]bool{testUserID: true, other: false}},
		"missing policy": {http.StatusOK, `[{"Id":"` + testUserID + `"}]`, nil},
		"missing id":     {http.StatusOK, `[{` + fmt.Sprintf(policy, false) + `}]`, nil},
		"unavailable":    {http.StatusInternalServerError, ``, nil},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.status)
				if _, err := io.WriteString(w, test.body); err != nil {
					return
				}
			}))
			defer server.Close()
			got, err := newTestClient(t, server, nil).MediaUserStatuses(t.Context())
			if (err != nil) != (test.want == nil) || !maps.Equal(got, test.want) {
				t.Fatalf("MediaUserStatuses = %v, %v, want %v", got, err, test.want)
			}
		})
	}
}
