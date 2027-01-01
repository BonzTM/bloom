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
	var dto records[jellyfinapi.UserDto]
	started, err := c.getJSON(ctx, "list_users", "/Users", &dto)
	if err != nil {
		return core.ManagedMediaUsers{}, err
	}
	if len(dto.Usable)+dto.Broken > core.MaxMediaServerUsers {
		c.observe("list_users", "malformed", started)
		return core.ManagedMediaUsers{}, detailedMediaError("list_users", core.MediaServerMalformed, "user count exceeds limit", nil)
	}
	result := core.ManagedMediaUsers{Users: make([]core.ManagedMediaUser, 0, len(dto.Usable)), Skipped: dto.Broken}
	for _, value := range dto.Usable {
		user, ok := mapManagedUser(value)
		if !ok {
			result.Skipped++
			c.logSkipped("user", skipInvalidIdentity, uuidString(value.Id), "")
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
	if !ok || !sameUser(user.ID, userID) {
		c.observe("get_user", "malformed", started)
		return core.ManagedMediaUser{}, false, detailedMediaError("get_user", core.MediaServerMalformed, "missing user policy or another user", nil)
	}
	c.observe("get_user", "success", started)
	return user, true, nil
}

// mapManagedUser rejects a user without a policy: Bloom could not tell whether
// that user is an administrator.
func mapManagedUser(value jellyfinapi.UserDto) (core.ManagedMediaUser, bool) {
	id, name := uuidString(value.Id), usableName(value)
	policy := value.Policy
	if policy == nil || policy.IsAdministrator == nil || !core.ValidAccountMediaUserID(id) || name == "" {
		return core.ManagedMediaUser{}, false
	}
	return core.ManagedMediaUser{
		ID: id, Name: name, Administrator: *policy.IsAdministrator, Disabled: boolValue(policy.IsDisabled),
		LastSeenAt: latestTime(value.LastLoginDate, value.LastActivityDate),
		Libraries:  policyLibraries(policy), BlockedLibraryIDs: folderIDs(policy.BlockedMediaFolders),
		AllowDownloads: boolValue(policy.EnableContentDownloading), AllowLiveTV: boolValue(policy.EnableLiveTvAccess),
		MaxActiveSessions:  int(max(0, int32Value(policy.MaxActiveSessions))),
		RemoteBitrateLimit: max(0, int64Value(policy.RemoteClientBitrateLimit)),
	}, true
}

func policyLibraries(policy *jellyfinapi.UserPolicy) core.MediaUserLibraryAccess {
	if boolValue(policy.EnableAllFolders) {
		return core.MediaUserLibraryAccess{All: true}
	}
	return core.MediaUserLibraryAccess{IDs: folderIDs(policy.EnabledFolders)}
}

func folderIDs(folders *[]openapi_types.UUID) []string {
	if folders == nil {
		return nil
	}
	var ids []string
	for index, folder := range *folders {
		if index == core.MaxMediaServerLibraries {
			break
		}
		ids = append(ids, core.CompactMediaID(folder.String()))
	}
	return ids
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
	return c.guardedWrite(ctx, userID, "set_user_policy", func(policy userPolicy) (userWrite, error) {
		if err := policy.apply(change); err != nil {
			return userWrite{}, err
		}
		body, err := json.Marshal(policy)
		if err != nil {
			return userWrite{}, mediaError("set_user_policy", core.MediaServerMalformed, err)
		}
		return userWrite{method: http.MethodPost, path: userPath(userID) + "/Policy", body: body}, nil
	})
}

// userWrite is one request that changes a user.
type userWrite struct {
	method, path string
	body         []byte
}

// guardedWrite reads the user, refuses an administrator, and sends the write
// once. A retry repeats all three together, so a user promoted while a retry
// waits is refused and a policy changed meanwhile is not overwritten. A missing
// user is core.ErrNotFound: only the caller can tell a deleted user from a
// proxy that answers 404 for everything.
func (c *Client) guardedWrite(
	ctx context.Context, userID, operation string, build func(userPolicy) (userWrite, error),
) error {
	err := c.withRetry(ctx, operation, func(attemptCtx context.Context) (bool, error) {
		policy, retry, readErr := c.changeablePolicy(attemptCtx, userID)
		if readErr != nil {
			return retry, readErr
		}
		write, buildErr := build(policy)
		if buildErr != nil {
			return false, buildErr
		}
		started := c.now()
		_, retry, writeErr := c.requestAttempt(attemptCtx, operation, write.method, write.path, write.body, started)
		if writeErr == nil {
			c.observe(operation, "success", started)
		}
		return retry, writeErr
	})
	if isMediaNotFound(err) {
		return fmt.Errorf("media user: %w", core.ErrNotFound)
	}
	return err
}

// changeablePolicy reads once and returns the raw policy of a user that is
// provably the requested one and not an administrator.
func (c *Client) changeablePolicy(ctx context.Context, userID string) (userPolicy, bool, error) {
	const operation = "get_user_policy"
	started := c.now()
	body, retry, err := c.requestAttempt(ctx, operation, http.MethodGet, userPath(userID), nil, started)
	if err != nil {
		return nil, retry, err
	}
	var dto struct {
		ID     *openapi_types.UUID `json:"Id"`
		Policy userPolicy          `json:"Policy"`
	}
	var administrator *bool
	err = json.Unmarshal(body, &dto)
	if raw, ok := dto.Policy["IsAdministrator"]; ok && err == nil {
		err = json.Unmarshal(raw, &administrator)
	}
	if err != nil || administrator == nil || !sameUser(uuidString(dto.ID), userID) {
		c.observe(operation, "malformed", started)
		return nil, false, detailedMediaError(operation, core.MediaServerMalformed, "missing user policy or another user", err)
	}
	c.observe(operation, "success", started)
	return dto.Policy, false, core.GuardMediaUserChange(*administrator)
}

func sameUser(returned, requested string) bool {
	return returned != "" && core.CompactMediaID(returned) == core.CompactMediaID(requested)
}

// blocksLibraries reports a legacy block list. While it is not empty Jellyfin
// ignores the allowed libraries, and its policy endpoint reads the list but
// never writes it, so a library choice sent beside it would silently do nothing.
// Source: Folder.IsVisible and UserManager.UpdatePolicyAsync at Jellyfin v12.1.
func (p userPolicy) blocksLibraries() bool {
	var blocked []json.RawMessage
	raw, ok := p["BlockedMediaFolders"]
	return ok && (json.Unmarshal(raw, &blocked) != nil || len(blocked) > 0)
}

func (p userPolicy) apply(change core.MediaUserPolicyChange) error {
	fields := make(map[string]any, 6)
	if change.Disabled != nil {
		fields["IsDisabled"] = *change.Disabled
	}
	if change.Libraries != nil {
		if p.blocksLibraries() {
			return core.ErrMediaUserLibrariesBlocked
		}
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

// DeleteUser removes a user that is not an administrator. A user the server
// does not find is core.ErrNotFound, never success.
func (c *Client) DeleteUser(ctx context.Context, userID string) error {
	if !core.ValidMediaItemID(userID) {
		return core.ErrInvalidArgument
	}
	return c.guardedWrite(ctx, userID, "delete_user", func(userPolicy) (userWrite, error) {
		return userWrite{method: http.MethodDelete, path: userPath(userID)}, nil
	})
}

// SetUserPassword replaces the password of a user that is not an administrator.
// Jellyfin then signs the user's other sessions out. ResetPassword stays false:
// true would blank the password instead of setting it.
func (c *Client) SetUserPassword(ctx context.Context, userID, password string) error {
	if !core.ValidMediaItemID(userID) || password == "" {
		return core.ErrInvalidArgument
	}
	reset := false
	body, err := json.Marshal(jellyfinapi.UpdateUserPassword{NewPw: &password, ResetPassword: &reset})
	if err != nil {
		return detailedMediaError("set_user_password", core.MediaServerMalformed, "encode request", nil)
	}
	defer clear(body)
	return c.guardedWrite(ctx, userID, "set_user_password", func(userPolicy) (userWrite, error) {
		return userWrite{method: http.MethodPost, path: "/Users/Password?userId=" + url.QueryEscape(userID), body: body}, nil
	})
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
