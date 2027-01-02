package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MaxRoleNameBytes is the role-name domain byte limit.
const MaxRoleNameBytes = 64

// Permission is a stable authorization capability identifier. Published
// identifiers are part of the API contract and may only be added, never
// renamed or removed.
type Permission string

const (
	// PermissionUsersRead allows reading user summaries.
	PermissionUsersRead Permission = "users.read"
	// PermissionUsersInvite allows inviting users.
	PermissionUsersInvite Permission = "users.invite"
	// PermissionUsersManage allows managing user accounts.
	PermissionUsersManage Permission = "users.manage"
	// PermissionRequestsReadOwn allows reading requests owned by the account.
	PermissionRequestsReadOwn Permission = "requests.read.own"
	// PermissionRequestsCreate allows creating requests.
	PermissionRequestsCreate Permission = "requests.create"
	// PermissionRequestsApprove allows approving requests.
	PermissionRequestsApprove Permission = "requests.approve"
	// PermissionRequestsAutoApprove approves the account's own requests at once.
	// It needs PermissionRequestsCreate to be useful, and the quota still applies.
	PermissionRequestsAutoApprove Permission = "requests.auto_approve"
	// PermissionReportsManage allows reading and handling every problem report.
	PermissionReportsManage Permission = "reports.manage"
	// PermissionStatsReadOwn allows reading statistics owned by the account.
	PermissionStatsReadOwn Permission = "stats.read.own"
	// PermissionStatsReadAll allows reading all statistics.
	PermissionStatsReadAll Permission = "stats.read.all"
	// PermissionAdminSettings allows managing application settings.
	PermissionAdminSettings Permission = "admin.settings"
	// PermissionAdminRoles allows reading and managing roles.
	PermissionAdminRoles Permission = "admin.roles"
	// PermissionAdminBackup allows downloading every record of Bloom.
	PermissionAdminBackup Permission = "admin.backup"
	// PermissionReleasesSearch allows searching the indexer sites and using the results.
	PermissionReleasesSearch Permission = "releases.search"
	// PermissionDownloadsManage allows seeing and ending every download. Sending one also needs
	// PermissionReleasesSearch.
	PermissionDownloadsManage Permission = "downloads.manage"
	// PermissionNotificationsManageOwn allows managing the account's notification routing.
	PermissionNotificationsManageOwn Permission = "notifications.manage.own"
	// PermissionAccountManageOwn allows managing the account's own password,
	// sessions, and linked media users.
	PermissionAccountManageOwn Permission = "account.manage.own"
	// PermissionAPIKeysManageOwn allows creating, seeing, and revoking the account's own API keys.
	PermissionAPIKeysManageOwn Permission = "api_keys.manage.own"
)

// PermissionDefinition describes one entry in the public permission catalog.
type PermissionDefinition struct {
	ID     Permission
	Module string
	// Description says in plain language what the permission lets a person do.
	Description string
}

// CatalogPermission is a permission proven to belong to the published finite
// catalog. Its value can be created only through NewCatalogPermission.
type CatalogPermission struct {
	permission Permission
}

// NewCatalogPermission validates p against the published permission catalog.
func NewCatalogPermission(p Permission) (CatalogPermission, error) {
	if !p.Valid() {
		return CatalogPermission{}, fmt.Errorf("permission %q: %w", p, ErrInvalidArgument)
	}
	return CatalogPermission{permission: p}, nil
}

// Permission returns the validated catalog identifier.
func (p CatalogPermission) Permission() Permission { return p.permission }

var permissionCatalog = [...]PermissionDefinition{
	{ID: PermissionUsersRead, Module: "users", Description: "See who has an account."},
	{ID: PermissionUsersInvite, Module: "users", Description: "Create and revoke invites."},
	{ID: PermissionUsersManage, Module: "users", Description: "Create, disable and delete accounts."},
	{ID: PermissionRequestsReadOwn, Module: "requests", Description: "See their own requests."},
	{ID: PermissionRequestsCreate, Module: "requests", Description: "Browse titles and request them."},
	{ID: PermissionRequestsApprove, Module: "requests", Description: "See everyone's requests and approve or decline them."},
	{ID: PermissionRequestsAutoApprove, Module: "requests", Description: "Get their own requests approved at once. Their quota still applies."},
	{ID: PermissionReportsManage, Module: "reports", Description: "See everyone's problem reports, answer them, and resolve them."},
	{ID: PermissionStatsReadOwn, Module: "stats", Description: "See their own watch statistics."},
	{ID: PermissionStatsReadAll, Module: "stats", Description: "See everyone's playback, history and statistics."},
	{ID: PermissionAdminSettings, Module: "admin", Description: "Change servers, download managers, notifications and other settings."},
	{ID: PermissionAdminRoles, Module: "admin", Description: "Create roles and decide who holds them."},
	{ID: PermissionAdminBackup, Module: "admin", Description: "Download a backup of everything. It has names, email addresses, watch history, and password hashes."},
	{ID: PermissionReleasesSearch, Module: "releases", Description: "Search the indexers for releases. Each search counts for the limits of the sites."},
	{ID: PermissionDownloadsManage, Module: "downloads", Description: "See every download that Bloom sent, and give one up. With releases.search, send releases to the download clients."},
	{ID: PermissionNotificationsManageOwn, Module: "notifications", Description: "Choose their own notifications and follow titles."},
	{ID: PermissionAccountManageOwn, Module: "account", Description: "Manage their own account: password, sessions, and linked media users."},
	{ID: PermissionAPIKeysManageOwn, Module: "account", Description: "Create and revoke API keys that act as their own account."},
}

// PermissionCatalog returns a copy of the stable catalog in contract order.
func PermissionCatalog() []PermissionDefinition {
	return slices.Clone(permissionCatalog[:])
}

// DerivedPermissions returns the sorted effective permission set for stored
// role grants. Until the contract migration persists the new grant,
// requests.read.own also confers notifications.manage.own.
func DerivedPermissions(stored []Permission) []Permission {
	effective := slices.Clone(stored)
	if slices.Contains(effective, PermissionRequestsReadOwn) {
		effective = append(effective, PermissionNotificationsManageOwn)
	}
	slices.Sort(effective)
	return slices.Compact(effective)
}

// Valid reports whether p is a published permission identifier.
func (p Permission) Valid() bool {
	return slices.ContainsFunc(permissionCatalog[:], func(entry PermissionDefinition) bool {
		return entry.ID == p
	})
}

// Module returns the catalog module for p, or an empty string when p is not
// published.
func (p Permission) Module() string {
	for _, entry := range permissionCatalog {
		if entry.ID == p {
			return entry.Module
		}
	}
	return ""
}

// Role is a named set of permissions assigned to accounts.
type Role struct {
	ID          string
	Name        string
	Description string
	BuiltIn     bool
	CreatedAt   time.Time
	Permissions []Permission
}

// AuthorizationSnapshot is one account's role names and effective permissions
// read from one coherent database state.
type AuthorizationSnapshot struct {
	RoleNames   []string
	Permissions []Permission
}

// ValidRoleName reports whether name belongs to the role-name domain.
func ValidRoleName(name string) bool {
	return name != "" && len(name) <= MaxRoleNameBytes && utf8.ValidString(name) &&
		name == strings.TrimSpace(name) && strings.IndexFunc(name, unicode.IsControl) == -1
}

// Authorizer is the per-request authorization decision seam.
type Authorizer interface {
	Permissions(ctx context.Context, accountID string) ([]Permission, error)
	Snapshot(ctx context.Context, accountID string) (AuthorizationSnapshot, error)
}

// RoleReader supplies role data to administrative API responses.
type RoleReader interface {
	ListRoles(ctx context.Context, afterName string, pageSize int) ([]Role, error)
	RoleExists(ctx context.Context, name string) (bool, error)
}

// AdminAccountStore applies operator-driven account-role changes atomically.
type AdminAccountStore interface {
	CreateAccountWithRole(ctx context.Context, account Account, roleName string) error
	GrantRole(ctx context.Context, accountID, roleName string) (bool, error)
}

// BootstrapAccountStore creates the first account and role assignment in one
// serialized transaction, or reports that an account already exists.
type BootstrapAccountStore interface {
	CreateFirstAccountWithRole(ctx context.Context, account Account, roleName string) (bool, error)
}

// ErrForbidden reports a denied authorization decision.
var ErrForbidden = errors.New("forbidden")

// OwnsResource reports whether account owns an independently loaded resource.
// Transport code must not use it until a real owned resource exists; core
// operations call it only after loading that resource's owner identifier.
func OwnsResource(account Account, ownerID string) bool {
	return account.ID != "" && ownerID != "" && account.ID == ownerID
}
