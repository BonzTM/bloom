package db_test

import (
	"slices"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
	"github.com/BonzTM/bloom/internal/db"
)

// Every older binary reads role_permissions, role_grants, role_grants_v2, role_grants_v3, or
// role_grants_v4, and refuses to sign anybody in who has a role with a permission that it does not know. These
// lists are what the oldest reader of each one knows. Never add to them.
var (
	frozenRolePermissions = []core.Permission{
		"admin.roles", "admin.settings", "notifications.manage.own", "requests.approve", "requests.create",
		"requests.read.own", "stats.read.all", "stats.read.own", "users.invite", "users.manage", "users.read",
	}
	frozenRoleGrants   = append([]core.Permission{"account.manage.own"}, frozenRolePermissions...)
	frozenRoleGrantsV2 = append([]core.Permission{"requests.auto_approve"}, frozenRoleGrants...)
	frozenRoleGrantsV3 = append([]core.Permission{"reports.manage"}, frozenRoleGrantsV2...)
	frozenRoleGrantsV4 = append([]core.Permission{"api_keys.manage.own"}, frozenRoleGrantsV3...)
)

// AC-14: every permission can be given and taken, and a new one is never stored
// where an older binary would find it.
func testEveryPermissionStorage(t *testing.T, f authorityFixture) {
	t.Helper()
	owner := f.account(t, "owner", "owner")
	all := ownerPermissions()
	role := f.role(t, owner, "everything", all...)
	holder := f.account(t, "holder", "everything")
	assertAccountPermissions(t, f.auth, holder.ID, all)
	f.assertOlderReaders(t)
	for _, permissions := range [][]core.Permission{{core.PermissionStatsReadOwn}, all} {
		if _, err := f.store.UpdateRole(t.Context(), owner.ID, role.ID, core.RoleChange{
			Name: "everything", Permissions: permissions,
		}); err != nil {
			t.Fatalf("UpdateRole(%v): %v", permissions, err)
		}
		assertAccountPermissions(t, f.auth, holder.ID, permissions)
	}
	f.assertOlderReaders(t)
}

func (f authorityFixture) assertOlderReaders(t *testing.T) {
	t.Helper()
	for query, known := range map[string][]core.Permission{
		"SELECT DISTINCT permission FROM role_permissions": frozenRolePermissions,
		"SELECT DISTINCT permission FROM role_grants":      frozenRoleGrants,
		"SELECT DISTINCT permission FROM role_grants_v2":   frozenRoleGrantsV2,
		"SELECT DISTINCT permission FROM role_grants_v3":   frozenRoleGrantsV3,
		"SELECT DISTINCT permission FROM role_grants_v4":   frozenRoleGrantsV4,
	} {
		rows, err := f.pool.QueryContext(t.Context(), query)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		defer func() { _ = rows.Close() }()
		count := 0
		for ; rows.Next(); count++ {
			var permission core.Permission
			if err := rows.Scan(&permission); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
			if !slices.Contains(known, permission) {
				t.Errorf("%s returns %q, which an older binary does not know", query, permission)
			}
		}
		if err := rows.Err(); err != nil || count == 0 {
			t.Fatalf("%s returned %d rows, %v", query, count, err)
		}
	}
}

// AC-8 and AC-14: the upgrade gives the permission to the owner role only, and a
// role that an older binary edits keeps it.
func testAutoApproveMigration(t *testing.T, f authorityFixture) {
	t.Helper()
	if err := db.MigrateDownTo(t.Context(), f.pool, f.driver, 40); err != nil {
		t.Fatalf("roll back: %v", err)
	}
	custom := mustID(t)
	execTestSQL(t, f.pool, `INSERT INTO roles (id, name, description, built_in, created_at)
        SELECT $1, 'custom', '', FALSE, created_at FROM roles WHERE id = $2`, custom, memberRoleID)
	execTestSQL(t, f.pool, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, 'requests.approve')", custom)
	if err := db.Migrate(t.Context(), f.pool, f.driver); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	holds := func(account core.Account) bool {
		permissions, err := f.auth.Permissions(t.Context(), account.ID)
		if err != nil {
			t.Fatalf("Permissions: %v", err)
		}
		return slices.Contains(permissions, core.PermissionRequestsAutoApprove)
	}
	owner := f.account(t, "owner", "owner")
	if !holds(owner) || holds(f.account(t, "mia", "member")) || holds(f.account(t, "ann", "custom")) {
		t.Fatal("the upgrade did not give the permission to the owner role only")
	}
	trusted := f.role(t, owner, "trusted", core.PermissionRequestsAutoApprove, core.PermissionRequestsCreate)
	sam := f.account(t, "sam", "trusted")
	// What the binary before this migration does when somebody edits the role.
	execTestSQL(t, f.pool, "DELETE FROM role_permissions WHERE role_id = $1", trusted.ID)
	execTestSQL(t, f.pool, "INSERT INTO role_permissions (role_id, permission) VALUES ($1, 'stats.read.own')", trusted.ID)
	if !holds(sam) {
		t.Fatal("an edit by an older binary took the permission away")
	}
}
