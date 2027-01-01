-- The sets of definitions of spec 0007, and the source that they come from.

-- name: GetDefinitionSource :one
SELECT address, hosts, load_wanted, current_set_id, failures, failure, retry_at FROM definition_source WHERE id = 1;

-- One process loads at a time. A lease that ends after latest_expiry comes from a wrong clock.
-- name: ClaimDefinitionSource :execrows
INSERT INTO definition_source (id, lease_token, lease_expires_at)
VALUES (1, sqlc.arg(lease_token), sqlc.arg(lease_expires_at))
ON CONFLICT (id) DO UPDATE SET lease_token = excluded.lease_token, lease_expires_at = excluded.lease_expires_at
WHERE definition_source.lease_expires_at IS NULL OR definition_source.lease_expires_at <= sqlc.arg(now)
   OR definition_source.lease_expires_at > sqlc.arg(latest_expiry);

-- name: ReleaseDefinitionSource :execrows
UPDATE definition_source
SET lease_token = '', lease_expires_at = NULL, failures = sqlc.arg(failures), failure = sqlc.arg(failure),
    retry_at = sqlc.arg(retry_at)
WHERE id = 1 AND lease_token = sqlc.arg(lease_token);

-- name: CreateDefinitionSet :exec
INSERT INTO definition_sets (id, address, version, sha256, published_at, license, added_at)
VALUES (
    sqlc.arg(id), sqlc.arg(address), sqlc.arg(version), sqlc.arg(sha256), sqlc.arg(published_at),
    sqlc.arg(license), sqlc.arg(added_at)
);

-- name: CreateDefinition :exec
INSERT INTO definitions (set_id, site_id, name, site_type, format, content, problem)
VALUES (
    sqlc.arg(set_id), sqlc.arg(site_id), sqlc.arg(name), sqlc.arg(site_type), sqlc.arg(format),
    sqlc.arg(content), sqlc.arg(problem)
);

-- It ends the lease, so a process without it changes nothing.
-- name: UseDefinitionSet :execrows
UPDATE definition_source
SET previous_set_id = current_set_id, current_set_id = sqlc.arg(set_id), load_wanted = FALSE, failures = 0, failure = '', retry_at = NULL,
    lease_token = '', lease_expires_at = NULL
WHERE id = 1 AND lease_token = sqlc.arg(lease_token);

-- name: DeleteUnusedDefinitionSets :exec
DELETE FROM definition_sets
WHERE NOT EXISTS (
    SELECT 1 FROM definition_source AS source
    WHERE source.current_set_id = definition_sets.id OR source.previous_set_id = definition_sets.id
);
