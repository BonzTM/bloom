-- Media-server queries are portable across SQLite and PostgreSQL.

-- name: CreateMediaServer :exec
INSERT INTO media_servers (id, kind, name, name_key, base_url, allow_insecure, credential_ciphertext, created_at, updated_at, public_url)
VALUES (sqlc.arg(id), sqlc.arg(kind), sqlc.arg(name), sqlc.arg(name_key), sqlc.arg(base_url), sqlc.arg(allow_insecure), sqlc.arg(credential_ciphertext), sqlc.arg(created_at), sqlc.arg(updated_at), sqlc.arg(public_url));

-- name: GetMediaServer :one
SELECT id, kind, name, base_url, allow_insecure, credential_ciphertext, created_at, updated_at, public_url, match_usernames
FROM media_servers
WHERE id = sqlc.arg(id);

-- name: ListMediaServers :many
SELECT id, kind, name, base_url, allow_insecure, created_at, updated_at, public_url, match_usernames
FROM media_servers
WHERE name_key > sqlc.arg(after_name_key)
ORDER BY name_key, id
LIMIT sqlc.arg(page_size);

-- name: DeleteMediaServer :execrows
DELETE FROM media_servers
WHERE id = sqlc.arg(id);

-- name: MediaServerHasInvites :one
SELECT EXISTS (
    SELECT 1 FROM invites WHERE invites.media_server_id = sqlc.arg(id)
    UNION ALL
    SELECT 1 FROM invite_redemptions WHERE invite_redemptions.media_server_id = sqlc.arg(id)
    UNION ALL
    SELECT 1 FROM invite_provisioning_failures WHERE invite_provisioning_failures.media_server_id = sqlc.arg(id)
);

-- name: UpdateMediaServerPublicURL :execrows
UPDATE media_servers SET public_url = sqlc.arg(public_url), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);

-- name: GetSignupHelp :one
SELECT name, public_url, signup_help
FROM media_servers
WHERE id = sqlc.arg(id);

-- name: SetSignupHelp :execrows
UPDATE media_servers SET signup_help = sqlc.arg(signup_help), updated_at = sqlc.arg(updated_at)
WHERE id = sqlc.arg(id);
