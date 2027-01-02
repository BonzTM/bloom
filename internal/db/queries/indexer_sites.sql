-- name: ListIndexerSites :many
SELECT id, protocol, name, address, allowed_hosts, searches_per_day, fetches_per_day,
       capabilities, credential_ciphertext, key_id, revision, created_at, updated_at
FROM indexer_sites
WHERE name_key > sqlc.arg(after_name_key)
ORDER BY name_key
LIMIT sqlc.arg(page_size);

-- name: GetIndexerSite :one
SELECT id, protocol, name, address, allowed_hosts, searches_per_day, fetches_per_day,
       capabilities, credential_ciphertext, key_id, revision, created_at, updated_at
FROM indexer_sites
WHERE id = sqlc.arg(id);

-- name: CreateIndexerSite :exec
INSERT INTO indexer_sites (
    id, protocol, name, name_key, address, allowed_hosts, searches_per_day, fetches_per_day,
    capabilities, credential_ciphertext, key_id, revision, called_at, free_at, created_at, updated_at
) VALUES (
    sqlc.arg(id), sqlc.arg(protocol), sqlc.arg(name), sqlc.arg(name_key), sqlc.arg(address),
    sqlc.arg(allowed_hosts), sqlc.narg(searches_per_day), sqlc.narg(fetches_per_day),
    sqlc.arg(capabilities), sqlc.narg(credential_ciphertext), sqlc.arg(key_id),
    sqlc.arg(revision), sqlc.arg(called_at), sqlc.arg(free_at), sqlc.arg(created_at), sqlc.arg(updated_at)
);

-- The revision keeps two people from overwriting each other, and a deleted site from coming back.
-- name: UpdateIndexerSite :execrows
UPDATE indexer_sites
SET protocol = sqlc.arg(protocol), name = sqlc.arg(name), name_key = sqlc.arg(name_key),
    address = sqlc.arg(address), allowed_hosts = sqlc.arg(allowed_hosts),
    searches_per_day = sqlc.narg(searches_per_day), fetches_per_day = sqlc.narg(fetches_per_day),
    capabilities = sqlc.arg(capabilities), credential_ciphertext = sqlc.narg(credential_ciphertext),
    key_id = sqlc.arg(key_id), revision = revision + 1, updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id) AND revision = sqlc.arg(previous_revision);

-- name: DeleteIndexerSite :execrows
DELETE FROM indexer_sites WHERE id = sqlc.arg(id);

-- name: DueIndexerSites :many
SELECT id FROM indexer_sites WHERE called_at <= sqlc.arg(since) ORDER BY called_at, id;

-- Only one caller gets the row, because the first one moves the time. A claim ends at
-- free_at when its process dies.
-- name: ClaimIndexerCall :execrows
UPDATE indexer_sites SET called_at = sqlc.arg(called_at), free_at = sqlc.arg(until_at)
WHERE id = sqlc.arg(id) AND revision = sqlc.arg(revision)
  AND free_at <= sqlc.arg(called_at) AND called_at <= sqlc.arg(quiet_since);

-- The end of a claim names it, so a late one never ends the claim of somebody else.
-- name: ReleaseIndexerCall :exec
UPDATE indexer_sites SET free_at = sqlc.arg(next_at)
WHERE id = sqlc.arg(id) AND free_at = sqlc.arg(until_at);

-- name: RecordIndexerAnswer :execrows
UPDATE indexer_sites SET capabilities = sqlc.arg(capabilities)
WHERE id = sqlc.arg(id) AND revision = sqlc.arg(revision);
