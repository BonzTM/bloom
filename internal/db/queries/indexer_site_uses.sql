-- The use that has to grow old before one more fits under the limit. skipped is the limit less one.
-- name: BlockingIndexerUse :one
SELECT used_at FROM indexer_site_uses
WHERE site_id = sqlc.arg(site_id) AND kind = sqlc.arg(kind) AND used_at > sqlc.arg(since)
ORDER BY used_at DESC, id
LIMIT 1 OFFSET sqlc.arg(skipped);

-- name: AddIndexerUse :exec
INSERT INTO indexer_site_uses (id, site_id, kind, used_at)
VALUES (sqlc.arg(id), sqlc.arg(site_id), sqlc.arg(kind), sqlc.arg(used_at));

-- name: RemoveIndexerUse :exec
DELETE FROM indexer_site_uses WHERE id = sqlc.arg(id);

-- name: ForgetIndexerUses :exec
DELETE FROM indexer_site_uses WHERE site_id = sqlc.arg(site_id) AND used_at <= sqlc.arg(since);
