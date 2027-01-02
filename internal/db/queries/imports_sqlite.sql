-- name: GetImport :one
SELECT id, media_server_id, state, cursor, read_count, imported_count, skipped_count,
       duplicate_count, last_error, lease_token, lease_expires_at, requested_by,
       created_at, started_at, finished_at, updated_at, source, unresolved_library_count
FROM imports WHERE id = sqlc.arg(id);

-- name: ListImports :many
SELECT id, media_server_id, state, cursor, read_count, imported_count, skipped_count,
       duplicate_count, last_error, lease_token, lease_expires_at, requested_by,
       created_at, started_at, finished_at, updated_at, source, unresolved_library_count
FROM imports
WHERE (CAST(sqlc.arg(media_server_id) AS TEXT) = ''
       OR media_server_id = CAST(sqlc.arg(media_server_id) AS TEXT))
  AND (created_at < sqlc.arg(before_created_at)
       OR (created_at = sqlc.arg(before_created_at) AND id < sqlc.arg(before_id)))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_size);

-- SQLite claim rechecks eligibility in the guarded update inside one transaction.

-- name: SelectClaimableImport :one
SELECT id, media_server_id, state, cursor, read_count, imported_count, skipped_count,
       duplicate_count, last_error, lease_token, lease_expires_at, requested_by,
       created_at, started_at, finished_at, updated_at, source, unresolved_library_count
FROM imports
WHERE state = 'pending' OR (state = 'running' AND lease_expires_at <= sqlc.arg(now))
ORDER BY created_at, id
LIMIT 1;

-- name: ClaimImport :execrows
UPDATE imports
SET state = 'running', lease_token = sqlc.arg(token), lease_expires_at = sqlc.arg(expires_at),
    started_at = COALESCE(started_at, sqlc.arg(now)), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
  AND (state = 'pending' OR (state = 'running' AND lease_expires_at <= sqlc.arg(now)));

-- name: FenceImportBatch :execrows
UPDATE imports SET lease_token = lease_token
WHERE id = sqlc.arg(id) AND state = 'running' AND lease_token = sqlc.arg(token);

-- name: LockWatchDedup :one
SELECT CAST(1 AS INTEGER);

-- name: ListExpiredImportUploads :many
-- Uploads without an import to which nothing was added since then. This index has the time
-- of each chunk. SQLite would take the one of import_id, and then read past the content of
-- each chunk to find its time.
SELECT id FROM import_uploads INDEXED BY import_uploads_orphan_idx
WHERE import_id IS NULL
GROUP BY id
HAVING MAX(created_at) < sqlc.arg(before)
ORDER BY MAX(created_at), id
LIMIT sqlc.arg(page_size);
