package jellyfin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/BonzTM/bloom/internal/core"
	jellyfinapi "github.com/BonzTM/bloom/internal/mediaserver/jellyfin/api"
)

const (
	operationVerifyPassword = "verify_password"
	operationReleaseToken   = "release_user_token"
	releaseTokenTimeout     = time.Second
)

// VerifyUserPassword checks one Jellyfin password and returns the user it
// belongs to. It makes one attempt, because Jellyfin counts failed attempts
// toward its lockout. The access token that Jellyfin issues is released at once
// and never leaves this method.
func (c *Client) VerifyUserPassword(ctx context.Context, username, password string) (core.MediaUser, error) {
	if !core.ValidMediaUsername(username) || password == "" {
		return core.MediaUser{}, core.ErrInvalidArgument
	}
	body, err := json.Marshal(jellyfinapi.AuthenticateUserByName{Username: &username, Pw: &password})
	if err != nil {
		return core.MediaUser{}, mediaError(operationVerifyPassword, core.MediaServerMalformed, errors.New("encode credentials"))
	}
	defer clear(body)
	callCtx, cancel := context.WithTimeout(ctx, c.callTimeout)
	defer cancel()
	started := c.now()
	response, _, err := c.requestAttemptAs(
		callCtx, c.signInAuthorization, operationVerifyPassword, http.MethodPost, "/Users/AuthenticateByName", body, started,
	)
	if err != nil {
		return core.MediaUser{}, err
	}
	var result jellyfinapi.AuthenticationResult
	if json.Unmarshal(response, &result) != nil {
		c.observe(operationVerifyPassword, "malformed", started)
		return core.MediaUser{}, detailedMediaError(operationVerifyPassword, core.MediaServerMalformed, "response is not the expected JSON", nil)
	}
	c.releaseUserToken(ctx, stringValue(result.AccessToken))
	return c.authenticatedUser(result.User, started)
}

func (c *Client) authenticatedUser(dto *jellyfinapi.UserDto, started time.Time) (core.MediaUser, error) {
	if dto == nil {
		c.observe(operationVerifyPassword, "malformed", started)
		return core.MediaUser{}, detailedMediaError(operationVerifyPassword, core.MediaServerMalformed, "response has no user", nil)
	}
	user := core.MediaUser{ID: uuidString(dto.Id), Name: stringValue(dto.Name)}
	if !core.ValidAccountMediaUserID(user.ID) || !core.ValidMediaUsername(user.Name) {
		c.observe(operationVerifyPassword, "malformed", started)
		return core.MediaUser{}, detailedMediaError(operationVerifyPassword, core.MediaServerMalformed, "invalid user identity", nil)
	}
	if dto.Policy != nil && boolValue(dto.Policy.IsDisabled) {
		c.observe(operationVerifyPassword, "rejected", started)
		return core.MediaUser{}, &core.CredentialFailure{Reason: core.CredentialDisabled}
	}
	c.observe(operationVerifyPassword, "success", started)
	return user, nil
}

// releaseUserToken ends the session that the password check opened. It is best
// effort: a failure is counted and does not fail the sign-in.
func (c *Client) releaseUserToken(ctx context.Context, token string) {
	if token == "" || !validHeaderValue(token) {
		return
	}
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTokenTimeout)
	defer cancel()
	authorization := c.signInAuthorization + `, Token="` + encodeHeaderValue(token) + `"`
	started := c.now()
	_, _, err := c.requestAttemptAs(
		releaseCtx, authorization, operationReleaseToken, http.MethodPost, "/Sessions/Logout", nil, started,
	)
	if err == nil {
		c.observe(operationReleaseToken, "success", started)
	}
}

// passwordRejection maps Jellyfin's answer to a credential failure. Jellyfin
// answers 401 to a wrong password and 403 to a disabled or restricted user.
func passwordRejection(status int) error {
	if status == http.StatusForbidden {
		return &core.CredentialFailure{Reason: core.CredentialDisabled}
	}
	return &core.CredentialFailure{Reason: core.CredentialBadPassword}
}

// MediaUserStatuses returns every user with whether Jellyfin has disabled it.
// It fails when one record cannot be read: the caller treats an absent user as
// deleted, so a skipped record would end that person's sessions.
func (c *Client) MediaUserStatuses(ctx context.Context) (map[string]bool, error) {
	const operation = "user_statuses"
	var users []jellyfinapi.UserDto
	started, err := c.getJSON(ctx, operation, "/Users", &users)
	if err != nil {
		return nil, err
	}
	statuses := make(map[string]bool, len(users))
	for _, user := range users {
		id := uuidString(user.Id)
		if id == "" || user.Policy == nil {
			c.observe(operation, "malformed", started)
			return nil, detailedMediaError(operation, core.MediaServerMalformed, "a user has no id or policy", nil)
		}
		statuses[id] = boolValue(user.Policy.IsDisabled)
	}
	c.observe(operation, "success", started)
	return statuses, nil
}
