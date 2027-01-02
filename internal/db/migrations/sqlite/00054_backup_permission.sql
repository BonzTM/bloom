-- SQLite migration 00054: the permission to download a backup.
-- roles.make_backups holds the grant of admin.backup, for the owner role only.
-- role_grants_v5 is the complete set of grants for binaries that know it. Migration
-- 00041 says why.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE roles ADD COLUMN make_backups INTEGER NOT NULL DEFAULT 0 CHECK (make_backups IN (0, 1));
UPDATE roles SET make_backups = 1 WHERE id = '00000000-0000-4000-8000-000000000001';
CREATE VIEW role_grants_v5 AS
SELECT role_id, permission FROM role_grants_v4
UNION
SELECT id AS role_id, 'admin.backup' AS permission FROM roles WHERE make_backups = 1;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP VIEW role_grants_v5;
ALTER TABLE roles DROP COLUMN make_backups;
-- +goose StatementEnd
