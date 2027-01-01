-- SQLite migration 00041: approval of a person's own requests without waiting.
-- - roles.auto_approve_requests holds the grant of requests.auto_approve. It is off
--   for every role except owner, which has every permission.
-- - role_grants_v2 is the complete set of grants for binaries that know the new
--   permission. role_grants stays as it is, because binaries from before this
--   migration read it, and they refuse to sign in everybody with a permission that
--   they do not know.
-- The next permission repeats this: a column on roles, and a new view on top of the
-- newest one. Never add a permission to an existing view or to role_permissions.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE roles ADD COLUMN auto_approve_requests INTEGER NOT NULL DEFAULT 0 CHECK (auto_approve_requests IN (0, 1));
UPDATE roles SET auto_approve_requests = 1 WHERE id = '00000000-0000-4000-8000-000000000001';
CREATE VIEW role_grants_v2 AS
SELECT role_id, permission FROM role_grants
UNION
SELECT id AS role_id, 'requests.auto_approve' AS permission FROM roles WHERE auto_approve_requests = 1;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP VIEW role_grants_v2;
ALTER TABLE roles DROP COLUMN auto_approve_requests;
-- +goose StatementEnd
