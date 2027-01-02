-- name: ListDownloadClients :many
SELECT id, kind, name, address, username, category, credential_ciphertext, key_id, login_refused,
       revision, created_at, updated_at
FROM download_clients
WHERE name_key > sqlc.arg(after_name_key)
ORDER BY name_key
LIMIT sqlc.arg(page_size);

-- name: GetDownloadClient :one
SELECT id, kind, name, address, username, category, credential_ciphertext, key_id, login_refused,
       revision, created_at, updated_at
FROM download_clients
WHERE id = sqlc.arg(id);

-- name: CreateDownloadClient :exec
INSERT INTO download_clients (
    id, kind, name, name_key, address, username, category, credential_ciphertext, key_id,
    login_refused, revision, created_at, updated_at
) VALUES (
    sqlc.arg(id), sqlc.arg(kind), sqlc.arg(name), sqlc.arg(name_key), sqlc.arg(address),
    sqlc.arg(username), sqlc.arg(category), sqlc.narg(credential_ciphertext), sqlc.arg(key_id),
    sqlc.arg(login_refused), sqlc.arg(revision), sqlc.arg(created_at), sqlc.arg(updated_at)
);

-- The revision keeps two people from overwriting each other, and a deleted client from coming back.
-- name: UpdateDownloadClient :execrows
UPDATE download_clients
SET kind = sqlc.arg(kind), name = sqlc.arg(name), name_key = sqlc.arg(name_key), address = sqlc.arg(address),
    username = sqlc.arg(username), category = sqlc.arg(category),
    credential_ciphertext = sqlc.narg(credential_ciphertext), key_id = sqlc.arg(key_id),
    login_refused = sqlc.arg(login_refused), revision = revision + 1, updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND revision = sqlc.arg(previous_revision);

-- name: DeleteDownloadClient :execrows
DELETE FROM download_clients WHERE id = sqlc.arg(id);

-- name: RecordDownloadClientLogin :execrows
UPDATE download_clients SET login_refused = sqlc.arg(login_refused)
WHERE id = sqlc.arg(id) AND revision = sqlc.arg(revision);
