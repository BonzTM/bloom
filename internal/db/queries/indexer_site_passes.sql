-- name: GetIndexerPass :one
SELECT sealed, passed_at, ends_at FROM indexer_site_passes WHERE site_id = sqlc.arg(site_id);

-- It stores nothing for a site that is gone.
-- name: SaveIndexerPass :execrows
INSERT INTO indexer_site_passes (site_id, sealed, passed_at, ends_at)
SELECT site.id, sqlc.arg(sealed), sqlc.arg(passed_at), sqlc.arg(ends_at)
FROM indexer_sites AS site WHERE site.id = sqlc.arg(site_id)
ON CONFLICT (site_id) DO UPDATE SET sealed = excluded.sealed, passed_at = excluded.passed_at, ends_at = excluded.ends_at;

-- name: ChangeIndexerPass :exec
UPDATE indexer_site_passes SET sealed = sqlc.arg(sealed)
WHERE site_id = sqlc.arg(site_id) AND passed_at = sqlc.arg(passed_at);

-- name: DeleteIndexerPass :exec
DELETE FROM indexer_site_passes WHERE site_id = sqlc.arg(site_id) AND passed_at = sqlc.arg(passed_at);

-- name: DeletePassesWithoutHelper :exec
DELETE FROM indexer_site_passes
WHERE site_id IN (SELECT used.site_id FROM indexer_site_definitions AS used WHERE used.use_helper = FALSE);

-- name: DeleteIndexerPasses :exec
DELETE FROM indexer_site_passes;
