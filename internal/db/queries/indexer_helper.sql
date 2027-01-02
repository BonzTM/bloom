-- The one helper for bot checks of spec 0007.

-- name: GetIndexerHelper :one
SELECT id, address, changed_at FROM indexer_helper WHERE singleton = 1;

-- name: SaveIndexerHelper :exec
INSERT INTO indexer_helper (singleton, id, address, changed_at)
VALUES (1, sqlc.arg(id), sqlc.arg(address), sqlc.arg(changed_at))
ON CONFLICT (singleton) DO UPDATE SET id = excluded.id, address = excluded.address, changed_at = excluded.changed_at;

-- name: DeleteIndexerHelper :exec
DELETE FROM indexer_helper WHERE singleton = 1;
