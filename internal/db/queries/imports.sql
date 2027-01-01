-- History-import queries shared by SQLite and PostgreSQL.

-- name: CreateImport :exec
INSERT INTO imports (
    id, media_server_id, source, state, cursor, read_count, imported_count,
    skipped_count, duplicate_count, unresolved_library_count, last_error, lease_token, lease_expires_at,
    requested_by, created_at, started_at, finished_at, updated_at
) VALUES (
    sqlc.arg(id), sqlc.arg(media_server_id), sqlc.arg(source), sqlc.arg(state),
    sqlc.arg(cursor), sqlc.arg(read_count), sqlc.arg(imported_count),
    sqlc.arg(skipped_count), sqlc.arg(duplicate_count), sqlc.arg(unresolved_library_count), sqlc.arg(last_error),
    sqlc.arg(lease_token), sqlc.narg(lease_expires_at), sqlc.arg(requested_by),
    sqlc.arg(created_at), sqlc.narg(started_at), sqlc.narg(finished_at), sqlc.arg(updated_at)
);

-- name: InsertImportUploadChunk :exec
INSERT INTO import_uploads (id, import_id, chunk_index, bytes, created_at)
VALUES (sqlc.arg(id), NULL, sqlc.arg(chunk_index), sqlc.arg(bytes), sqlc.arg(created_at));

-- name: GetImportUploadInfo :one
SELECT id, COUNT(*) AS chunk_count,
       CAST(COALESCE(SUM(LENGTH(bytes)), 0) AS BIGINT) AS size_bytes
FROM import_uploads
WHERE id = sqlc.arg(id)
GROUP BY id;

-- name: GetImportUploadChunk :one
SELECT bytes FROM import_uploads
WHERE id = sqlc.arg(id) AND chunk_index = sqlc.arg(chunk_index);

-- name: LinkImportUpload :execrows
UPDATE import_uploads SET import_id = sqlc.arg(import_id)
WHERE id = sqlc.arg(id) AND import_id IS NULL;

-- name: DeleteImportUpload :exec
DELETE FROM import_uploads
WHERE id = sqlc.arg(id) AND import_id IS NULL;

-- name: DeleteOrphanImportUploadChunks :execrows
DELETE FROM import_uploads
WHERE import_id IS NULL
  AND (id, chunk_index) IN (
    SELECT chunks.id, chunks.chunk_index
    FROM import_uploads AS chunks
    JOIN (
        SELECT candidate.id, MAX(candidate.created_at) AS newest_at
        FROM import_uploads AS candidate
        WHERE candidate.import_id IS NULL
        GROUP BY candidate.id
        HAVING MAX(candidate.created_at) < sqlc.arg(before)
    ) AS orphans ON orphans.id = chunks.id
    WHERE chunks.import_id IS NULL
    ORDER BY orphans.newest_at, chunks.id, chunks.chunk_index
    LIMIT sqlc.arg(page_size)
  );

-- name: DeleteImportUploadForJob :exec
DELETE FROM import_uploads WHERE import_id = sqlc.arg(import_id);

-- name: CancelImport :execrows
UPDATE imports
SET state = 'cancelled', finished_at = sqlc.arg(now), updated_at = sqlc.arg(now),
    lease_token = '', lease_expires_at = NULL
WHERE id = sqlc.arg(id) AND state IN ('pending', 'running');

-- name: RenewImportLease :execrows
UPDATE imports
SET lease_expires_at = sqlc.arg(expires_at), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND state = 'running' AND lease_token = sqlc.arg(token);

-- name: FinishImport :execrows
UPDATE imports
SET state = sqlc.arg(state), last_error = sqlc.arg(last_error),
    finished_at = sqlc.arg(now), updated_at = sqlc.arg(now),
    lease_token = '', lease_expires_at = NULL
WHERE id = sqlc.arg(id) AND state = 'running' AND lease_token = sqlc.arg(token);

-- name: CheckpointImport :execrows
UPDATE imports
SET cursor = sqlc.arg(cursor), read_count = read_count + sqlc.arg(read_delta),
    imported_count = imported_count + sqlc.arg(imported_delta),
    skipped_count = skipped_count + sqlc.arg(skipped_delta),
    duplicate_count = duplicate_count + sqlc.arg(duplicate_delta),
    unresolved_library_count = unresolved_library_count + CASE
        WHEN cursor = sqlc.arg(cursor) THEN 0 ELSE sqlc.arg(unresolved_library_delta) END,
    lease_expires_at = sqlc.arg(expires_at), updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND state = 'running' AND lease_token = sqlc.arg(token);

-- name: FindCollectedImportDuplicate :one
SELECT EXISTS (
    SELECT 1 FROM watches
    WHERE media_server_id = sqlc.arg(media_server_id)
      AND media_user_id = sqlc.arg(media_user_id)
      AND item_id = sqlc.arg(item_id)
      AND source <> 'import'
      AND started_at >= sqlc.arg(start_after)
      AND started_at <= sqlc.arg(start_before)
);

-- name: FindAnyWatchForUserItem :one
SELECT EXISTS (
    SELECT 1 FROM watches
    WHERE media_server_id = sqlc.arg(media_server_id)
      AND media_user_id = sqlc.arg(media_user_id)
      AND item_id = sqlc.arg(item_id)
);

-- name: FindPlaybackReportingImportDuplicate :one
SELECT EXISTS (
    SELECT 1 FROM watches
    WHERE media_server_id = sqlc.arg(media_server_id)
      AND import_source = 'playback_reporting'
      AND import_record_id = sqlc.arg(import_record_id)
);

-- name: FindStatisticsBackupImportDuplicate :one
SELECT EXISTS (
    SELECT 1 FROM watches
    WHERE media_server_id = sqlc.arg(media_server_id)
      AND import_source = sqlc.arg(import_source)
      AND import_origin_record_id = sqlc.arg(import_origin_record_id)
);

-- name: FindKnownImport :one
-- The same play under any ID that it can have here. The person and the item are part
-- of each match, because another media server can use the same record IDs. The start
-- time decides only when one side has no source record. Each part has its own index.
-- SQLite needs help for two of them: the || '' keeps it from reading every watch of
-- the person, and the index of the record IDs needs its condition repeated.
SELECT EXISTS (
    SELECT 1 FROM watches AS same
    WHERE same.id IN (sqlc.arg(watch_id), sqlc.arg(prior_watch_id), sqlc.arg(root_watch_id))
      AND same.media_server_id || '' = sqlc.arg(media_server_id)
      AND same.media_user_id || '' = sqlc.arg(media_user_id) AND same.item_id = sqlc.arg(item_id)
    UNION ALL
    SELECT 1 FROM watches AS exported
    WHERE exported.media_server_id = sqlc.arg(media_server_id)
      AND exported.import_source = 'bloom_export' AND exported.import_source <> 'jellyfin_userdata'
      AND exported.import_record_id IN (sqlc.arg(watch_id), sqlc.arg(prior_watch_id), sqlc.arg(root_watch_id))
      AND exported.media_user_id = sqlc.arg(media_user_id) AND exported.item_id = sqlc.arg(item_id)
    UNION ALL
    SELECT 1 FROM watches AS reported
    WHERE reported.media_server_id = sqlc.arg(media_server_id)
      AND reported.import_source = 'playback_reporting' AND reported.import_source <> 'jellyfin_userdata'
      AND reported.import_record_id = sqlc.arg(reporting_id)
      AND reported.media_user_id = sqlc.arg(media_user_id) AND reported.item_id = sqlc.arg(item_id)
    UNION ALL
    SELECT 1 FROM watches AS backup
    WHERE backup.media_server_id = sqlc.arg(media_server_id)
      AND backup.import_source = 'jellystat' AND backup.import_source <> 'jellyfin_userdata'
      AND backup.import_record_id = sqlc.arg(backup_id)
      AND backup.media_user_id = sqlc.arg(media_user_id) AND backup.item_id = sqlc.arg(item_id)
    UNION ALL
    SELECT 1 FROM watches AS origin
    WHERE origin.media_server_id = sqlc.arg(media_server_id)
      AND origin.import_origin_record_id IN (
          sqlc.arg(reporting_id), sqlc.arg(backup_origin), sqlc.arg(watch_origin),
          sqlc.arg(prior_watch_origin), sqlc.arg(root_watch_origin))
      AND origin.media_user_id = sqlc.arg(media_user_id) AND origin.item_id = sqlc.arg(item_id)
    UNION ALL
    SELECT 1 FROM watches AS play
    WHERE play.media_server_id = sqlc.arg(media_server_id)
      AND play.media_user_id = sqlc.arg(media_user_id) AND play.started_at = sqlc.arg(started_at)
      AND play.item_id = sqlc.arg(item_id)
      AND (
        (CAST(sqlc.arg(plays) AS TEXT) = 'unidentified' AND play.import_source = 'bloom_export'
         AND (play.import_origin_record_id IS NULL OR play.import_origin_record_id LIKE 'bloom_export:%'))
        OR (CAST(sqlc.arg(plays) AS TEXT) = 'identified' AND (
            play.import_source IN ('playback_reporting', 'jellystat')
            OR (play.import_source = 'bloom_export' AND play.import_origin_record_id NOT LIKE 'bloom_export:%')))
      )
);

-- name: InsertImportedWatch :execrows
INSERT INTO watches (
    id, media_server_id, media_user_id, username, device_id, device_name, client,
    server_session_id, item_id, item_name, item_type, series_id, series_name, library_id,
    library_name, season_number, episode_number, play_method,
    stream_container, stream_video_codec, stream_audio_codec, stream_bitrate,
    stream_width, stream_height, stream_framerate_hundredths, stream_audio_channels,
    stream_is_video_direct, stream_is_audio_direct, stream_transcode_reasons,
    state, started_at, last_seen_at, ended_at, active_seconds, last_position_ms, runtime_ms, source,
    created_at, updated_at, import_source, import_record_id, import_origin_record_id
) VALUES (
    sqlc.arg(id), sqlc.arg(media_server_id), sqlc.arg(media_user_id), sqlc.arg(username),
    sqlc.arg(device_id), sqlc.arg(device_name), sqlc.arg(client), '', sqlc.arg(item_id), sqlc.arg(item_name),
    sqlc.arg(item_type), sqlc.narg(series_id), sqlc.arg(series_name), sqlc.arg(library_id), sqlc.arg(library_name),
    sqlc.narg(season_number), sqlc.narg(episode_number), sqlc.arg(play_method),
    sqlc.narg(stream_container), sqlc.narg(stream_video_codec), sqlc.narg(stream_audio_codec),
    sqlc.narg(stream_bitrate), sqlc.narg(stream_width), sqlc.narg(stream_height),
    sqlc.narg(stream_framerate_hundredths), sqlc.narg(stream_audio_channels),
    sqlc.narg(stream_is_video_direct), sqlc.narg(stream_is_audio_direct),
    sqlc.narg(stream_transcode_reasons), 'stopped', sqlc.arg(started_at), sqlc.arg(ended_at),
    sqlc.arg(ended_at), sqlc.arg(active_seconds), sqlc.arg(last_position_ms), sqlc.narg(runtime_ms), 'import',
    sqlc.arg(now), sqlc.arg(now), sqlc.arg(import_source), sqlc.arg(import_record_id),
    sqlc.narg(import_origin_record_id)
)
ON CONFLICT DO NOTHING;
