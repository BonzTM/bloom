-- name: ListDownloadClients :many
SELECT id, kind, name, address, username, category, credential_ciphertext, key_id, login_refused,
       revision, created_at, updated_at, stalled_after_minutes
FROM download_clients
WHERE name_key > sqlc.arg(after_name_key)
ORDER BY name_key
LIMIT sqlc.arg(page_size);

-- name: GetDownloadClient :one
SELECT id, kind, name, address, username, category, credential_ciphertext, key_id, login_refused,
       revision, created_at, updated_at, stalled_after_minutes
FROM download_clients
WHERE id = sqlc.arg(id);

-- name: CreateDownloadClient :exec
INSERT INTO download_clients (
    id, kind, name, name_key, address, username, category, credential_ciphertext, key_id,
    login_refused, login_free_at, revision, created_at, updated_at, stalled_after_minutes
) VALUES (
    sqlc.arg(id), sqlc.arg(kind), sqlc.arg(name), sqlc.arg(name_key), sqlc.arg(address),
    sqlc.arg(username), sqlc.arg(category), sqlc.narg(credential_ciphertext), sqlc.arg(key_id),
    sqlc.arg(login_refused), sqlc.arg(login_free_at), sqlc.arg(revision), sqlc.arg(created_at), sqlc.arg(updated_at),
    sqlc.arg(stalled_after_minutes)
);

-- The revision keeps two people from overwriting each other, and a deleted client from coming back.
-- name: UpdateDownloadClient :execrows
UPDATE download_clients
SET kind = sqlc.arg(kind), name = sqlc.arg(name), name_key = sqlc.arg(name_key), address = sqlc.arg(address),
    username = sqlc.arg(username), category = sqlc.arg(category),
    credential_ciphertext = sqlc.narg(credential_ciphertext), key_id = sqlc.arg(key_id),
    login_refused = sqlc.arg(login_refused), stalled_after_minutes = sqlc.arg(stalled_after_minutes),
    revision = revision + 1, updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND revision = sqlc.arg(previous_revision);

-- name: DeleteDownloadClient :execrows
DELETE FROM download_clients WHERE id = sqlc.arg(id);

-- name: RecordDownloadClientLogin :execrows
UPDATE download_clients SET login_refused = sqlc.arg(login_refused)
WHERE id = sqlc.arg(id) AND revision = sqlc.arg(revision);

-- Only one caller gets the row, because the first one moves the time. A claim ends at
-- login_free_at when its process dies. One after unreal_at is longer than any claim: the clock
-- was set back, such as by a restore on another host.
-- name: ClaimDownloadClientLogin :execrows
UPDATE download_clients SET login_free_at = sqlc.arg(until_at)
WHERE id = sqlc.arg(id) AND revision = sqlc.arg(revision) AND login_refused = sqlc.arg(login_refused)
  AND (login_free_at <= sqlc.arg(claimed_at) OR login_free_at > sqlc.arg(unreal_at));

-- The end of a claim names it, so a late one never ends the claim of somebody else.
-- name: ReleaseDownloadClientLogin :exec
UPDATE download_clients SET login_free_at = sqlc.arg(claimed_at)
WHERE id = sqlc.arg(id) AND login_free_at = sqlc.arg(until_at);
