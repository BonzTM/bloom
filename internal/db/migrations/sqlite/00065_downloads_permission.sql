-- SQLite migration 00065: the permission for the downloads.
-- roles.manage_downloads holds the grant of downloads.manage, for the owner role only.
-- role_grants_v7 is the complete set of grants for binaries that know it. Migration 00041
-- says why.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE roles ADD COLUMN manage_downloads INTEGER NOT NULL DEFAULT 0 CHECK (manage_downloads IN (0, 1));
UPDATE roles SET manage_downloads = 1 WHERE id = '00000000-0000-4000-8000-000000000001';
CREATE VIEW role_grants_v7 AS
SELECT role_id, permission FROM role_grants_v6
UNION
SELECT id AS role_id, 'downloads.manage' AS permission FROM roles WHERE manage_downloads = 1;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP VIEW role_grants_v7;
ALTER TABLE roles DROP COLUMN manage_downloads;
-- +goose StatementEnd
