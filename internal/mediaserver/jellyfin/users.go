package jellyfin

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/BonzTM/bloom/internal/core"
	jellyfinapi "github.com/BonzTM/bloom/internal/mediaserver/jellyfin/api"
)

// userPolicy keeps every policy field as raw JSON. Jellyfin replaces the whole
// policy on write, so a field Bloom does not know must survive the round trip.
type userPolicy map[string]json.RawMessage

// ListManagedUsers returns at most 1000 users with their policy facts. A record
// Bloom cannot use is counted and skipped, so it does not hide the others.
func (c *Client) ListManagedUsers(ctx context.Context) (core.ManagedMediaUsers, error) {
	var dto []jellyfinapi.UserDto
	started, err := c.getJSON(ctx, "list_users", "/Users", &dto)
	if err != nil {
		return core.ManagedMediaUsers{}, err
	}
	if len(dto) > core.MaxMediaServerUsers {
		c.observe("list_users", "malformed", started)
		return core.ManagedMediaUsers{}, detailedMediaError("list_users", core.MediaServerMalformed, "user count exceeds limit", nil)
	}
	result := core.ManagedMediaUsers{Users: make([]core.ManagedMediaUser, 0, len(dto))}
	for _, value := range dto {
		user, ok := mapManagedUser(value)
		if !ok {
			result.Skipped++
			continue
		}
		result.Users = append(result.Users, user)
	}
	c.observe("list_users", "success", started)
	return result, nil
}

// FindManagedUser reads one user with its policy facts.
func (c *Client) FindManagedUser(ctx context.Context, userID string) (core.ManagedMediaUser, bool, error) {
	if !core.ValidMediaItemID(userID) {
		return core.ManagedMediaUser{}, false, core.ErrInvalidArgument
	}
	var dto jellyfinapi.UserDto
	started, err := c.getJSON(ctx, "get_user", userPath(userID), &dto)
	if isMediaNotFound(err) {
		return core.ManagedMediaUser{}, false, nil
	}
	if err != nil {
		return core.ManagedMediaUser{}, false, err
	}
	user, ok := mapManagedUser(dto)
	if !ok {
		c.observe("get_user", "malformed", started)
		return core.ManagedMediaUser{}, false, detailedMediaError("get_user", core.MediaServerMalformed, "missing user identity or policy", nil)
	}
	c.observe("get_user", "success", started)
	return user, true, nil
}

// mapManagedUser rejects a user without a policy: Bloom could not tell whether
// that user is an administrator.
func mapManagedUser(value jellyfinapi.UserDto) (core.ManagedMediaUser, bool) {
	id, name := uuidString(value.Id), stringValue(value.Name)
	policy := value.Policy
	if policy == nil || policy.IsAdministrator == nil || !core.ValidAccountMediaUserID(id) || !core.ValidMediaUsername(name) {
		return core.ManagedMediaUser{}, false
	}
	return core.ManagedMediaUser{
		ID: id, Name: name, Administrator: *policy.IsAdministrator, Disabled: boolValue(policy.IsDisabled),
		LastSeenAt:     latestTime(value.LastLoginDate, value.LastActivityDate),
		Libraries:      policyLibraries(policy),
		AllowDownloads: boolValue(policy.EnableContentDownloading), AllowLiveTV: boolValue(policy.EnableLiveTvAccess),
		MaxActiveSessions:  int(max(0, int32Value(policy.MaxActiveSessions))),
		RemoteBitrateLimit: max(0, int64Value(policy.RemoteClientBitrateLimit)),
	}, true
}

func policyLibraries(policy *jellyfinapi.UserPolicy) core.MediaUserLibraryAccess {
	if boolValue(policy.EnableAllFolders) {
		return core.MediaUserLibraryAccess{All: true}
	}
	access := core.MediaUserLibraryAccess{}
	if policy.EnabledFolders == nil {
		return access
	}
	for index, folder := range *policy.EnabledFolders {
		if index == core.MaxMediaServerLibraries {
			break
		}
		access.IDs = append(access.IDs, core.CompactMediaID(folder.String()))
	}
	return access
}

func latestTime(values ...*time.Time) *time.Time {
	var latest *time.Time
	for _, value := range values {
		if value == nil || value.IsZero() {
			continue
		}
		normalized := core.NormalizeTime(*value)
		if latest == nil || normalized.After(*latest) {
			latest = &normalized
		}
	}
	return latest
}

// UpdateUserPolicy reads the current whole policy, changes only the requested
// fields, and posts the complete policy because Jellyfin treats policy updates
// as replace. It refuses to write an administrator's policy.
func (c *Client) UpdateUserPolicy(ctx context.Context, userID string, change core.MediaUserPolicyChange) error {
	if !core.ValidMediaItemID(userID) || change.Empty() {
		return core.ErrInvalidArgument
	}
	if err := change.Validate(); err != nil {
		return err
	}
	policy, err := c.changeablePolicy(ctx, userID)
	if err != nil {
		return err
	}
	if applyErr := policy.apply(change); applyErr != nil {
		return applyErr
	}
	body, err := json.Marshal(policy)
	if err != nil {
		return mediaError("set_user_policy", core.MediaServerMalformed, err)
	}
	_, started, err := c.doWithRetry(ctx, "set_user_policy", http.MethodPost, userPath(userID)+"/Policy", body)
	if err == nil {
		c.observe("set_user_policy", "success", started)
	}
	return err
}

// changeablePolicy returns the raw policy of a user that is provably not an administrator.
func (c *Client) changeablePolicy(ctx context.Context, userID string) (userPolicy, error) {
	var dto struct {
		Policy userPolicy `json:"Policy"`
	}
	started, err := c.getJSON(ctx, "get_user_policy", userPath(userID), &dto)
	if err != nil {
		return nil, err
	}
	var administrator *bool
	if raw, ok := dto.Policy["IsAdministrator"]; ok {
		err = json.Unmarshal(raw, &administrator)
	}
	if err != nil || administrator == nil {
		c.observe("get_user_policy", "malformed", started)
		return nil, detailedMediaError("get_user_policy", core.MediaServerMalformed, "missing user policy", err)
	}
	c.observe("get_user_policy", "success", started)
	if guardErr := core.GuardMediaUserChange(*administrator); guardErr != nil {
		return nil, guardErr
	}
	return dto.Policy, nil
}

func (p userPolicy) apply(change core.MediaUserPolicyChange) error {
	fields := make(map[string]any, 6)
	if change.Disabled != nil {
		fields["IsDisabled"] = *change.Disabled
	}
	if change.Libraries != nil {
		folders, err := jellyfinUUIDs(change.Libraries.IDs)
		if err != nil {
			return err
		}
		fields["EnableAllFolders"], fields["EnabledFolders"] = change.Libraries.All, folders
	}
	if change.Limits.AllowDownloads != nil {
		fields["EnableContentDownloading"] = *change.Limits.AllowDownloads
	}
	if change.Limits.AllowLiveTV != nil {
		fields["EnableLiveTvAccess"] = *change.Limits.AllowLiveTV
	}
	if change.Limits.MaxActiveSessions != nil {
		fields["MaxActiveSessions"] = *change.Limits.MaxActiveSessions
	}
	if change.Limits.RemoteBitrateLimit != nil {
		fields["RemoteClientBitrateLimit"] = *change.Limits.RemoteBitrateLimit
	}
	for name, value := range fields {
		raw, err := json.Marshal(value)
		if err != nil {
			return mediaError("set_user_policy", core.MediaServerMalformed, err)
		}
		p[name] = raw
	}
	return nil
}

// DeleteUser removes a user that is not an administrator. A user that no longer
// exists counts as deleted, so the call may be retried.
func (c *Client) DeleteUser(ctx context.Context, userID string) error {
	if !core.ValidMediaItemID(userID) {
		return core.ErrInvalidArgument
	}
	if _, err := c.changeablePolicy(ctx, userID); err != nil {
		if isMediaNotFound(err) {
			return nil
		}
		return err
	}
	_, started, err := c.doWithRetry(ctx, "delete_user", http.MethodDelete, userPath(userID), nil)
	if isMediaNotFound(err) {
		return nil
	}
	if err == nil {
		c.observe("delete_user", "success", started)
	}
	return err
}

// SetUserPassword replaces the password of a user that is not an administrator.
// Jellyfin then signs the user's other sessions out. ResetPassword stays false:
// true would blank the password instead of setting it.
func (c *Client) SetUserPassword(ctx context.Context, userID, password string) error {
	if !core.ValidMediaItemID(userID) || password == "" {
		return core.ErrInvalidArgument
	}
	if _, err := c.changeablePolicy(ctx, userID); err != nil {
		return err
	}
	reset := false
	body, err := json.Marshal(jellyfinapi.UpdateUserPassword{NewPw: &password, ResetPassword: &reset}) //nolint:gosec // Required one-use upstream credential body; cleared below.
	if err != nil {
		return detailedMediaError("set_user_password", core.MediaServerMalformed, "encode request", nil)
	}
	defer clear(body)
	_, started, err := c.doWithRetry(ctx, "set_user_password", http.MethodPost,
		"/Users/Password?userId="+url.QueryEscape(userID), body)
	if err == nil {
		c.observe("set_user_password", "success", started)
	}
	return err
}

func userPath(userID string) string { return "/Users/" + url.PathEscape(userID) }

func isMediaNotFound(err error) bool {
	var mediaErr *core.MediaServerError
	return errors.As(err, &mediaErr) && mediaErr.Kind == core.MediaServerNotFound
}

func jellyfinUUIDs(values []string) ([]openapi_types.UUID, error) {
	result := make([]openapi_types.UUID, 0, len(values))
	for _, value := range values {
		parsed, err := jellyfinUUID(value)
		if err != nil {
			return nil, mediaError("set_user_policy", core.MediaServerMalformed, err)
		}
		result = append(result, parsed)
	}
	return result, nil
}

// jellyfinUUID accepts both GUID spellings. Jellyfin lists library identifiers
// without hyphens and derives them from a hash, so they carry no UUID version.
func jellyfinUUID(value string) (openapi_types.UUID, error) {
	if !core.ValidMediaItemID(value) {
		return openapi_types.UUID{}, core.ErrInvalidArgument
	}
	var parsed openapi_types.UUID
	if _, err := hex.Decode(parsed[:], []byte(core.CompactMediaID(value))); err != nil {
		return openapi_types.UUID{}, fmt.Errorf("decode Jellyfin UUID: %w", err)
	}
	return parsed, nil
}
