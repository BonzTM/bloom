-- Releases that nobody may send again. A hash counts only when Bloom knows it.

-- name: BlockRelease :exec
INSERT INTO blocked_releases (id, fingerprint, hash_one, hash_two, release_name, site_name, protocol, account_id, blocked_at)
VALUES (
    sqlc.arg(id), sqlc.arg(fingerprint), sqlc.arg(hash_one), sqlc.arg(hash_two), sqlc.arg(release_name), sqlc.arg(site_name),
    sqlc.arg(protocol), sqlc.narg(account_id), sqlc.arg(blocked_at)
)
ON CONFLICT (fingerprint) DO UPDATE SET
    hash_one = CASE WHEN blocked_releases.hash_one = '' THEN excluded.hash_one ELSE blocked_releases.hash_one END,
    hash_two = CASE WHEN blocked_releases.hash_two = '' THEN excluded.hash_two ELSE blocked_releases.hash_two END;

-- The file of a release that was blocked before tells its block the hashes.
-- name: LearnBlockedHashes :exec
UPDATE blocked_releases
SET hash_one = CASE WHEN hash_one = '' THEN CAST(sqlc.arg(hash_one) AS TEXT) ELSE hash_one END,
    hash_two = CASE WHEN hash_two = '' THEN CAST(sqlc.arg(hash_two) AS TEXT) ELSE hash_two END
WHERE fingerprint = (SELECT d.fingerprint FROM downloads AS d WHERE d.id = sqlc.arg(download_id));

-- What Bloom sent of a release before, for a block that knows no file.
-- name: HashesOfRelease :many
SELECT d.hash_one, d.hash_two FROM downloads AS d
WHERE d.fingerprint = sqlc.arg(fingerprint) AND (d.hash_one <> '' OR d.hash_two <> '')
ORDER BY d.created_at DESC, d.id DESC
LIMIT 1;

-- name: GetBlockedRelease :one
SELECT b.id, b.fingerprint, b.hash_one, b.hash_two, b.release_name, b.site_name, b.protocol, b.account_id, COALESCE(a.username, '') AS account_name, b.blocked_at
FROM blocked_releases AS b LEFT JOIN accounts AS a ON a.id = b.account_id
WHERE b.fingerprint = sqlc.arg(fingerprint);

-- name: ListBlockedReleases :many
SELECT b.id, b.fingerprint, b.hash_one, b.hash_two, b.release_name, b.site_name, b.protocol, b.account_id, COALESCE(a.username, '') AS account_name, b.blocked_at
FROM blocked_releases AS b LEFT JOIN accounts AS a ON a.id = b.account_id
WHERE b.blocked_at < sqlc.arg(after_blocked_at) OR (b.blocked_at = sqlc.arg(after_blocked_at) AND b.id < sqlc.arg(after_id))
ORDER BY b.blocked_at DESC, b.id DESC
LIMIT sqlc.arg(page_size);

-- name: UnblockRelease :execrows
DELETE FROM blocked_releases WHERE id = sqlc.arg(id);

-- name: BlocksOfRelease :many
SELECT b.id FROM blocked_releases AS b
WHERE b.fingerprint = sqlc.arg(fingerprint)
   OR (b.hash_one <> '' AND b.hash_one = sqlc.arg(hash_one)) OR (b.hash_two <> '' AND b.hash_two = sqlc.arg(hash_two))
LIMIT 1;
