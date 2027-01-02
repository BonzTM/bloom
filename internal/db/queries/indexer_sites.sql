-- name: ListIndexerSites :many
SELECT site.id, site.protocol, site.name, site.address, site.allowed_hosts, site.searches_per_day, site.fetches_per_day,
       site.capabilities, site.credential_ciphertext, site.key_id, site.revision, site.created_at, site.updated_at,
       site.connection, site.failures, site.needs_search, site.failed_since, site.failure_reason, site.failure_host,
       site.wait_until, site.turned_off_at, used.definition_id, used.format, used.version, used.request_delay_ms, used.settings, used.secret_names,
       used.turned_off_at AS definition_off_at
FROM indexer_sites AS site
LEFT JOIN indexer_site_definitions AS used ON used.site_id = site.id
WHERE site.name_key > sqlc.arg(after_name_key)
ORDER BY site.name_key
LIMIT sqlc.arg(page_size);

-- name: GetIndexerSite :one
SELECT site.id, site.protocol, site.name, site.address, site.allowed_hosts, site.searches_per_day, site.fetches_per_day,
       site.capabilities, site.credential_ciphertext, site.key_id, site.revision, site.created_at, site.updated_at,
       site.connection, site.failures, site.needs_search, site.failed_since, site.failure_reason, site.failure_host,
       site.wait_until, site.turned_off_at, used.definition_id, used.format, used.version, used.request_delay_ms, used.settings, used.secret_names,
       used.turned_off_at AS definition_off_at
FROM indexer_sites AS site
LEFT JOIN indexer_site_definitions AS used ON used.site_id = site.id
WHERE site.id = sqlc.arg(id);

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
-- connection_step is 1 for a new connection, which ends the failure of the old one, and 0 otherwise.
-- name: UpdateIndexerSite :execrows
UPDATE indexer_sites
SET protocol = sqlc.arg(protocol), name = sqlc.arg(name), name_key = sqlc.arg(name_key),
    address = sqlc.arg(address), allowed_hosts = sqlc.arg(allowed_hosts),
    searches_per_day = sqlc.narg(searches_per_day), fetches_per_day = sqlc.narg(fetches_per_day),
    capabilities = sqlc.arg(capabilities), credential_ciphertext = sqlc.narg(credential_ciphertext),
    key_id = sqlc.arg(key_id), revision = revision + 1, updated_at = sqlc.arg(updated_at),
    connection = connection + sqlc.arg(connection_step),
    failures = CASE WHEN sqlc.arg(connection_step) = 0 THEN failures ELSE 0 END,
    needs_search = CASE WHEN sqlc.arg(connection_step) = 0 THEN needs_search ELSE FALSE END,
    failed_since = CASE WHEN sqlc.arg(connection_step) = 0 THEN failed_since ELSE NULL END,
    failure_reason = CASE WHEN sqlc.arg(connection_step) = 0 THEN failure_reason ELSE '' END,
    failure_host = CASE WHEN sqlc.arg(connection_step) = 0 THEN failure_host ELSE '' END,
    wait_until = CASE WHEN sqlc.arg(connection_step) = 0 THEN wait_until ELSE NULL END
WHERE id = sqlc.arg(id) AND revision = sqlc.arg(previous_revision);

-- name: DeleteIndexerSite :execrows
DELETE FROM indexer_sites WHERE id = sqlc.arg(id);

-- name: DueIndexerSites :many
SELECT site.id FROM indexer_sites AS site
LEFT JOIN indexer_site_definitions AS used ON used.site_id = site.id
WHERE (site.wait_until IS NULL OR site.wait_until <= sqlc.arg(now_at))
  AND (used.site_id IS NULL AND site.called_at <= sqlc.arg(since) AND site.turned_off_at IS NULL
       OR used.called_at <= sqlc.arg(since) AND used.turned_off_at IS NULL)
ORDER BY COALESCE(used.called_at, site.called_at), site.id;

-- Only one caller gets the row, because the first one moves the time. A claim ends at
-- free_at when its process dies.
-- name: ClaimIndexerCall :execrows
UPDATE indexer_sites SET called_at = sqlc.arg(called_at), free_at = sqlc.arg(until_at)
WHERE id = sqlc.arg(id) AND connection = sqlc.arg(connection)
  AND indexer_sites.free_at <= sqlc.arg(called_at) AND indexer_sites.called_at <= sqlc.arg(quiet_since)
  AND turned_off_at IS NULL AND (wait_until IS NULL OR wait_until <= sqlc.arg(waits_until))
  AND id NOT IN (SELECT site_id FROM indexer_site_definitions);

-- The end of a claim names it, so a late one never ends the claim of somebody else.
-- name: ReleaseIndexerCall :exec
UPDATE indexer_sites SET free_at = sqlc.arg(next_at)
WHERE id = sqlc.arg(id) AND free_at = sqlc.arg(until_at);

-- name: RecordIndexerAnswer :execrows
UPDATE indexer_sites
SET capabilities = sqlc.arg(capabilities), failures = 0, needs_search = FALSE, failed_since = NULL,
    failure_reason = '', failure_host = '', wait_until = NULL
WHERE id = sqlc.arg(id) AND connection = sqlc.arg(connection);

-- name: RecordIndexerFailure :execrows
UPDATE indexer_sites
SET failures = sqlc.arg(failures), needs_search = sqlc.arg(needs_search), failed_since = sqlc.narg(failed_since),
    failure_reason = sqlc.arg(failure_reason), failure_host = sqlc.arg(failure_host),
    wait_until = sqlc.narg(wait_until)
WHERE id = sqlc.arg(id) AND connection = sqlc.arg(connection);

-- called_at moves out of reach, because an older version reads only that.
-- name: TurnIndexerSiteOff :execrows
UPDATE indexer_sites SET turned_off_at = sqlc.narg(turned_off_at), called_at = sqlc.arg(never_at)
WHERE id = sqlc.arg(id) AND turned_off_at IS NULL
  AND id NOT IN (SELECT site_id FROM indexer_site_definitions);

-- name: TurnIndexerSiteOn :execrows
UPDATE indexer_sites SET turned_off_at = NULL, called_at = sqlc.arg(long_ago)
WHERE id = sqlc.arg(id) AND turned_off_at IS NOT NULL
  AND id NOT IN (SELECT site_id FROM indexer_site_definitions);

-- The next ones are for a site with a definition. They do the same as the ones above.
-- name: CreateIndexerSiteDefinition :exec
INSERT INTO indexer_site_definitions (
    site_id, definition_id, format, version, request_delay_ms, content, settings, secret_names, called_at, free_at
) VALUES (
    sqlc.arg(site_id), sqlc.arg(definition_id), sqlc.arg(format), sqlc.arg(version), sqlc.arg(request_delay_ms),
    sqlc.arg(content), sqlc.arg(settings), sqlc.arg(secret_names), sqlc.arg(called_at), sqlc.arg(free_at)
);

-- name: UpdateIndexerSiteDefinition :execrows
UPDATE indexer_site_definitions
SET format = sqlc.arg(format), version = sqlc.arg(version), request_delay_ms = sqlc.arg(request_delay_ms), content = sqlc.arg(content),
    settings = sqlc.arg(settings), secret_names = sqlc.arg(secret_names)
WHERE site_id = sqlc.arg(site_id) AND definition_id = sqlc.arg(definition_id);

-- name: GetIndexerSiteDefinition :one
SELECT content FROM indexer_site_definitions WHERE site_id = sqlc.arg(site_id);

-- name: ClaimDefinitionSiteCall :execrows
UPDATE indexer_site_definitions SET called_at = sqlc.arg(called_at), free_at = sqlc.arg(until_at)
WHERE site_id = sqlc.arg(site_id) AND indexer_site_definitions.free_at <= sqlc.arg(called_at)
  AND indexer_site_definitions.called_at <= sqlc.arg(quiet_since)
  AND turned_off_at IS NULL
  AND site_id IN (
      SELECT site.id FROM indexer_sites AS site
      WHERE site.connection = sqlc.arg(connection) AND (site.wait_until IS NULL OR site.wait_until <= sqlc.arg(waits_until))
  );

-- name: ReleaseDefinitionSiteCall :exec
UPDATE indexer_site_definitions SET free_at = sqlc.arg(next_at)
WHERE site_id = sqlc.arg(site_id) AND free_at = sqlc.arg(until_at);

-- name: TurnDefinitionSiteOff :execrows
UPDATE indexer_site_definitions SET turned_off_at = sqlc.narg(turned_off_at)
WHERE site_id = sqlc.arg(site_id) AND turned_off_at IS NULL;

-- name: TurnDefinitionSiteOn :execrows
UPDATE indexer_site_definitions SET turned_off_at = NULL, called_at = sqlc.arg(long_ago)
WHERE site_id = sqlc.arg(site_id) AND turned_off_at IS NOT NULL;

-- Whether a definition can be read depends only on the version of Bloom, so a new start tries
-- again. The reason stays until the site works.
-- name: EndUnreadableWaits :exec
UPDATE indexer_sites SET wait_until = failed_since WHERE failure_reason = sqlc.arg(reason);

-- name: MakeUnreadableSitesDue :exec
UPDATE indexer_site_definitions SET called_at = sqlc.arg(long_ago)
WHERE site_id IN (SELECT id FROM indexer_sites WHERE failure_reason = sqlc.arg(reason));

-- An older version must see all of them as off, also after somebody turned one on there. Even
-- then it makes no call: it waits for free_at, and nothing there changes that.
-- name: HideDefinitionSites :exec
UPDATE indexer_sites SET turned_off_at = COALESCE(turned_off_at, created_at), called_at = sqlc.arg(never_at), free_at = sqlc.arg(never_at)
WHERE (turned_off_at IS NULL OR free_at < sqlc.arg(never_at)) AND id IN (SELECT site_id FROM indexer_site_definitions);
