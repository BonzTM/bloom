-- The sets of definitions of spec 0007, and the source that they come from.

-- name: GetDefinitionSource :one
SELECT source.address, source.hosts, source.load_wanted, source.current_set_id, source.failures, source.failure, source.retry_at,
       source.next_look_at, source.skipped_sha256, used.address AS set_address, used.sha256 AS set_sha256
FROM definition_source AS source
LEFT JOIN definition_sets AS used ON used.id = source.current_set_id
WHERE source.id = 1;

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

-- The source has nothing new. The set in use stays, and the lease ends.
-- name: KeepDefinitionSet :execrows
UPDATE definition_source
SET load_wanted = FALSE, failures = 0, failure = '', retry_at = NULL, next_look_at = sqlc.narg(next_look_at),
    lease_token = '', lease_expires_at = NULL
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
    lease_token = '', lease_expires_at = NULL, next_look_at = sqlc.narg(next_look_at), skipped_sha256 = ''
WHERE id = 1 AND lease_token = sqlc.arg(lease_token);

-- name: DeleteUnusedDefinitionSets :exec
DELETE FROM definition_sets
WHERE NOT EXISTS (
    SELECT 1 FROM definition_source AS source
    WHERE source.current_set_id = definition_sets.id OR source.previous_set_id = definition_sets.id
);

-- The source, the set in use, and the first files with a problem, one in each row, so that all
-- of it is from one moment. Without a set or a problem there is one row with NULL.
-- name: GetDefinitionState :many
SELECT source.address AS source_address, source.hosts, source.load_wanted, source.current_set_id, source.failures, source.failure,
       source.retry_at, source.next_look_at, used.address, used.version, used.sha256, used.published_at, used.license, used.added_at,
       (SELECT COUNT(*) FROM definitions AS counted WHERE counted.set_id = source.current_set_id) AS definitions,
       (SELECT COUNT(*) FROM definitions AS counted WHERE counted.set_id = source.current_set_id AND counted.problem <> '') AS unreadable,
       broken.site_id, broken.problem
FROM definition_source AS source
LEFT JOIN definition_sets AS used ON used.id = source.current_set_id
LEFT JOIN definitions AS broken ON broken.set_id = used.id AND broken.problem <> ''
WHERE source.id = 1
ORDER BY broken.site_id
LIMIT CAST(sqlc.arg(row_limit) AS BIGINT);

-- The next two are changes of an operator. They end the lease of a process that loads a set.
-- name: SetDefinitionSource :exec
INSERT INTO definition_source (id, address, hosts) VALUES (1, sqlc.arg(address), sqlc.arg(hosts))
ON CONFLICT (id) DO UPDATE SET
    address = excluded.address, hosts = excluded.hosts, load_wanted = TRUE, failures = 0, failure = '', retry_at = NULL,
    lease_token = '', lease_expires_at = NULL, skipped_sha256 = '';

-- An operator does not want to wait any longer. Everything else stays, also a source that
-- somebody else entered in the meantime, and the lease of a process that loads right now.
-- name: RetryDefinitionSource :exec
UPDATE definition_source SET failures = 0, failure = '', retry_at = NULL WHERE id = 1 AND failures > 0;

-- name: UseUploadedDefinitionSet :exec
INSERT INTO definition_source (id, current_set_id, load_wanted) VALUES (1, sqlc.arg(set_id), FALSE)
ON CONFLICT (id) DO UPDATE SET
    previous_set_id = definition_source.current_set_id, current_set_id = excluded.current_set_id, load_wanted = FALSE,
    failures = 0, failure = '', retry_at = NULL, lease_token = '', lease_expires_at = NULL, next_look_at = NULL, skipped_sha256 = '';

-- name: GetDefinitionSetBefore :one
SELECT before.id, before.address, before.version, before.sha256, before.published_at, before.license, before.added_at,
       (SELECT COUNT(*) FROM indexer_site_definitions) AS sites
FROM definition_source AS source
JOIN definition_sets AS before ON before.id = source.previous_set_id
WHERE source.id = 1;

-- Both sets change places. The one that was in use is skipped from now on. It ends the lease
-- of a process that loads, and the wish for a set of another source, because both are a step
-- forward again. The daily look goes on for a set of a source.
-- name: UseDefinitionSetBefore :execrows
UPDATE definition_source
SET current_set_id = previous_set_id, previous_set_id = current_set_id,
    skipped_sha256 = COALESCE((SELECT sha256 FROM definition_sets WHERE definition_sets.id = definition_source.current_set_id), ''),
    load_wanted = FALSE, failures = 0, failure = '', retry_at = NULL, lease_token = '', lease_expires_at = NULL
WHERE id = 1 AND previous_set_id = sqlc.arg(set_id);

-- name: ListDefinitions :many
SELECT site_id, name, site_type, format, content, problem FROM definitions
WHERE set_id = sqlc.arg(set_id) AND site_id > sqlc.arg(after_site_id)
ORDER BY site_id
LIMIT sqlc.arg(page_size);

-- name: GetDefinition :one
SELECT site_id, name, site_type, format, content, problem FROM definitions
WHERE set_id = sqlc.arg(set_id) AND site_id = sqlc.arg(site_id);
