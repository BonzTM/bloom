-- Role and account management queries are shared by SQLite and PostgreSQL.
-- internal/db/authority.go runs them inside one serialized transaction.

-- name: CountRoleAdministrators :one
SELECT COUNT(DISTINCT a.id)
FROM accounts AS a
JOIN account_roles AS ar ON ar.account_id = a.id
JOIN role_permissions AS rp ON rp.role_id = ar.role_id
WHERE rp.permission = 'admin.roles' AND a.disabled = sqlc.arg(disabled)
  AND (a.password_hash IS NOT NULL
       OR EXISTS (SELECT 1 FROM account_identities AS ai WHERE ai.account_id = a.id AND ai.issuer = CAST(sqlc.arg(issuer) AS TEXT))
       OR EXISTS (
           SELECT 1 FROM account_media_users AS amu
           JOIN media_servers AS ms ON ms.id = amu.media_server_id
           WHERE amu.account_id = a.id AND ms.sign_in_enabled = sqlc.arg(enabled)
             AND amu.suppressed_at IS NULL AND amu.sign_in_authorized_at = amu.updated_at
             AND (amu.sign_in_refused_at IS NULL OR CAST(sqlc.arg(include_refused) AS INTEGER) = 1)
             AND amu.sign_in_confirmed_at >= sqlc.arg(confirmed_since)
       ));

-- name: ListAdministratorSignInServers :many
-- The servers whose answer decides whether a role administrator can sign in.
SELECT DISTINCT amu.media_server_id
FROM account_media_users AS amu
JOIN media_servers AS ms ON ms.id = amu.media_server_id
JOIN accounts AS a ON a.id = amu.account_id
JOIN account_roles AS ar ON ar.account_id = a.id
JOIN role_permissions AS rp ON rp.role_id = ar.role_id
WHERE rp.permission = 'admin.roles' AND a.disabled = sqlc.arg(disabled)
  AND ms.sign_in_enabled = sqlc.arg(enabled)
  AND amu.suppressed_at IS NULL AND amu.sign_in_authorized_at = amu.updated_at
ORDER BY amu.media_server_id
LIMIT sqlc.arg(page_size);

-- name: AccountSessionExists :one
SELECT EXISTS (
    SELECT 1 FROM sessions WHERE token = sqlc.arg(token) AND account_id = sqlc.arg(account_id)
);

-- name: CountUsableSignIns :one
-- One when the account has a credential that can sign it in now, else zero.
SELECT COUNT(*)
FROM accounts AS a
WHERE a.id = sqlc.arg(account_id)
  AND (a.password_hash IS NOT NULL
       OR EXISTS (SELECT 1 FROM account_identities AS ai WHERE ai.account_id = a.id AND ai.issuer = CAST(sqlc.arg(issuer) AS TEXT))
       OR EXISTS (
           SELECT 1 FROM account_media_users AS amu
           JOIN media_servers AS ms ON ms.id = amu.media_server_id
           WHERE amu.account_id = a.id AND ms.sign_in_enabled = sqlc.arg(enabled)
             AND amu.suppressed_at IS NULL AND amu.sign_in_authorized_at = amu.updated_at
             AND amu.sign_in_refused_at IS NULL
       ));

-- name: GetRole :one
SELECT id, name, description, built_in, created_at
FROM roles
WHERE id = sqlc.arg(id);

-- name: ListRolePermissions :many
SELECT permission
FROM role_grants_v7
WHERE role_id = sqlc.arg(role_id)
ORDER BY permission;

-- name: ListRoleNames :many
SELECT id, name
FROM roles
ORDER BY name
LIMIT sqlc.arg(page_size);

-- name: CreateRole :exec
INSERT INTO roles (id, name, description, built_in, created_at)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.arg(description), sqlc.arg(built_in), sqlc.arg(created_at));

-- name: UpdateRole :execrows
UPDATE roles
SET name = sqlc.arg(name), description = sqlc.arg(description)
WHERE id = sqlc.arg(id);

-- name: DeleteRole :execrows
DELETE FROM roles
WHERE id = sqlc.arg(id);

-- name: DeleteRolePermissions :exec
DELETE FROM role_permissions
WHERE role_id = sqlc.arg(role_id);

-- name: AddRolePermission :exec
INSERT INTO role_permissions (role_id, permission)
VALUES (sqlc.arg(role_id), sqlc.arg(permission));

-- name: SetRoleColumnGrants :exec
UPDATE roles
SET manage_own_account = sqlc.arg(manage_own_account), auto_approve_requests = sqlc.arg(auto_approve_requests),
    handle_problem_reports = sqlc.arg(handle_problem_reports), manage_own_api_keys = sqlc.arg(manage_own_api_keys),
    make_backups = sqlc.arg(make_backups), search_releases = sqlc.arg(search_releases),
    manage_downloads = sqlc.arg(manage_downloads)
WHERE id = sqlc.arg(id);

-- name: CountRoleSignInDefaults :one
SELECT COUNT(*)
FROM media_servers
WHERE sign_in_default_role_id = CAST(sqlc.arg(role_id) AS TEXT);

-- name: CountRoleOIDCAssignments :one
SELECT COUNT(*)
FROM account_roles
WHERE role_id = sqlc.arg(role_id) AND source = 'oidc';

-- name: CountManualAccountRoles :one
SELECT COUNT(*)
FROM account_roles
WHERE account_id = sqlc.arg(account_id) AND source = 'manual';

-- name: RemoveManualRoleFromAccount :execrows
DELETE FROM account_roles
WHERE account_id = sqlc.arg(account_id) AND role_id = sqlc.arg(role_id) AND source = 'manual';

-- name: ListAccountMappedRoles :many
SELECT mapped_roles
FROM account_identities
WHERE account_id = sqlc.arg(account_id) AND issuer = sqlc.arg(issuer)
ORDER BY subject;

-- name: SetAccountDisabled :execrows
UPDATE accounts
SET disabled = sqlc.arg(disabled), session_generation = session_generation + 1
WHERE id = sqlc.arg(id);

-- name: DeleteAccount :execrows
DELETE FROM accounts
WHERE id = sqlc.arg(id);

-- name: ChangeAccountPassword :execrows
UPDATE accounts
SET password_hash = sqlc.arg(new_password_hash), session_generation = session_generation + 1
WHERE id = sqlc.arg(id)
  AND password_hash = sqlc.arg(old_password_hash)
  AND session_generation = sqlc.arg(session_generation);

-- name: AdvanceSessionGeneration :execrows
UPDATE accounts
SET session_generation = session_generation + 1
WHERE id = sqlc.arg(id) AND session_generation = sqlc.arg(session_generation);

-- name: DeleteAccountSessions :exec
DELETE FROM sessions
WHERE account_id = sqlc.arg(account_id);

-- name: DeleteMediaSessions :exec
DELETE FROM sessions
WHERE account_id = sqlc.arg(account_id) AND media_server_id = sqlc.arg(media_server_id);

-- name: DeleteMediaServerSessions :exec
DELETE FROM sessions WHERE media_server_id = sqlc.arg(media_server_id);

-- name: DeleteMediaUserSessions :exec
-- An identifier may be stored with or without hyphens.
DELETE FROM sessions
WHERE media_server_id = sqlc.arg(media_server_id)
  AND media_user_id IN (sqlc.arg(compact_id), sqlc.arg(hyphenated_id));

-- name: ForbidUsernameMatch :exec
UPDATE accounts SET never_match_username = sqlc.arg(never_match_username)
WHERE id = sqlc.arg(id);

-- name: SetAccountOrigin :exec
UPDATE accounts
SET created_by_media_sign_in = sqlc.arg(created_by_media_sign_in),
    never_match_username = sqlc.arg(never_match_username)
WHERE id = sqlc.arg(id);
