-- Playback queries are portable across SQLite and PostgreSQL.

-- name: PlaybackWatchExists :one
SELECT EXISTS (SELECT 1 FROM watches WHERE id = sqlc.arg(id));

-- name: UpsertPlaybackWatch :exec
INSERT INTO watches (
    id, media_server_id, media_user_id, username, device_id, device_name, client,
    server_session_id, item_id, item_name, item_type, series_id, series_name, library_id,
    library_name, season_number,
    episode_number, play_method, stream_container, stream_video_codec,
    stream_audio_codec, stream_bitrate, stream_width, stream_height,
    stream_framerate_hundredths, stream_audio_channels, stream_is_video_direct,
    stream_is_audio_direct, stream_transcode_reasons, state, started_at, last_seen_at, ended_at,
    active_seconds, last_position_ms, runtime_ms, source, created_at, updated_at
) VALUES (
    sqlc.arg(id), sqlc.arg(media_server_id), sqlc.arg(media_user_id), sqlc.arg(username),
    sqlc.arg(device_id), sqlc.arg(device_name), sqlc.arg(client), sqlc.arg(server_session_id),
    sqlc.arg(item_id), sqlc.arg(item_name), sqlc.arg(item_type), sqlc.narg(series_id), sqlc.arg(series_name),
    sqlc.arg(library_id), sqlc.arg(library_name),
    sqlc.narg(season_number), sqlc.narg(episode_number), sqlc.arg(play_method),
    sqlc.narg(stream_container), sqlc.narg(stream_video_codec), sqlc.narg(stream_audio_codec),
    sqlc.narg(stream_bitrate), sqlc.narg(stream_width), sqlc.narg(stream_height),
    sqlc.narg(stream_framerate_hundredths), sqlc.narg(stream_audio_channels),
    sqlc.narg(stream_is_video_direct), sqlc.narg(stream_is_audio_direct),
    sqlc.narg(stream_transcode_reasons), sqlc.arg(state),
    sqlc.arg(started_at), sqlc.arg(last_seen_at), sqlc.narg(ended_at), sqlc.arg(active_seconds),
    sqlc.arg(last_position_ms), sqlc.narg(runtime_ms), sqlc.arg(source), sqlc.arg(created_at), sqlc.arg(updated_at)
)
ON CONFLICT (id) DO UPDATE SET
    username = excluded.username,
    device_name = excluded.device_name,
    client = excluded.client,
    server_session_id = excluded.server_session_id,
    item_name = excluded.item_name,
    item_type = excluded.item_type,
    series_id = COALESCE(watches.series_id, excluded.series_id),
    series_name = excluded.series_name,
    library_id = CASE WHEN watches.library_id = '' THEN excluded.library_id ELSE watches.library_id END,
    library_name = CASE WHEN watches.library_id = '' THEN excluded.library_name ELSE watches.library_name END,
    season_number = excluded.season_number,
    episode_number = excluded.episode_number,
    play_method = excluded.play_method,
    stream_container = excluded.stream_container,
    stream_video_codec = excluded.stream_video_codec,
    stream_audio_codec = excluded.stream_audio_codec,
    stream_bitrate = excluded.stream_bitrate,
    stream_width = excluded.stream_width,
    stream_height = excluded.stream_height,
    stream_framerate_hundredths = excluded.stream_framerate_hundredths,
    stream_audio_channels = excluded.stream_audio_channels,
    stream_is_video_direct = excluded.stream_is_video_direct,
    stream_is_audio_direct = excluded.stream_is_audio_direct,
    stream_transcode_reasons = excluded.stream_transcode_reasons,
    state = excluded.state,
    last_seen_at = excluded.last_seen_at,
    ended_at = excluded.ended_at,
    active_seconds = excluded.active_seconds,
    last_position_ms = excluded.last_position_ms,
    runtime_ms = excluded.runtime_ms,
    updated_at = excluded.updated_at;

-- name: DeleteOverlappingImportedWatches :exec
DELETE FROM watches
WHERE media_server_id = sqlc.arg(media_server_id)
  AND media_user_id = sqlc.arg(media_user_id)
  AND item_id = sqlc.arg(item_id)
  AND source = 'import'
  AND started_at >= sqlc.arg(start_after)
  AND started_at <= sqlc.arg(start_before);

-- name: DeleteJellyfinUserDataDuplicate :exec
-- Played marks, also those that a Bloom export brought. One with a playing time is a
-- real watch, whatever its origin says. ListStoredPlays explains the || ''.
DELETE FROM watches
WHERE media_server_id = sqlc.arg(media_server_id)
  AND item_id IN (sqlc.arg(item_id), sqlc.arg(item_compact), sqlc.arg(item_hyphenated),
      sqlc.arg(item_upper_compact), sqlc.arg(item_upper_hyphenated))
  AND (media_user_id || '' = sqlc.arg(media_user_id)
       OR media_user_id || '' = sqlc.arg(user_compact)
       OR media_user_id || '' = sqlc.arg(user_hyphenated)
       OR media_user_id || '' = sqlc.arg(user_upper_compact)
       OR media_user_id || '' = sqlc.arg(user_upper_hyphenated))
  AND source = 'import'
  AND (import_source = 'jellyfin_userdata'
       OR (import_source = 'bloom_export' AND active_seconds = 0
           AND import_origin_record_id = sqlc.arg(mark_origin)));

-- name: ListOpenPlaybackWatches :many
SELECT w.id, w.media_server_id, w.media_user_id, w.username, w.device_id, w.device_name,
       w.client, w.server_session_id, w.item_id, w.item_name, w.item_type, w.series_name,
       w.season_number, w.episode_number, w.play_method, w.state, w.started_at, w.last_seen_at,
       w.ended_at, w.active_seconds, w.last_position_ms, w.source, w.created_at, w.updated_at,
       w.library_id, w.library_name, w.stream_container, w.stream_video_codec,
       w.stream_audio_codec, w.stream_bitrate, w.stream_width, w.stream_height,
       w.stream_framerate_hundredths, w.stream_audio_channels, w.stream_is_video_direct,
       w.stream_is_audio_direct, w.stream_transcode_reasons, w.runtime_ms, w.import_record_id,
       w.series_id, w.import_source, w.import_provenance_guard, w.import_origin_record_id,
       ms.name AS media_server_name
FROM watches w
JOIN media_servers ms ON ms.id = w.media_server_id
WHERE w.media_server_id = sqlc.arg(media_server_id) AND w.state <> 'stopped'
ORDER BY w.started_at, w.id
LIMIT 102400;

-- name: ListNowPlaying :many
SELECT w.id, w.media_server_id, w.media_user_id, w.username, w.device_id, w.device_name,
       w.client, w.server_session_id, w.item_id, w.item_name, w.item_type, w.series_name,
       w.season_number, w.episode_number, w.play_method, w.state, w.started_at, w.last_seen_at,
       w.ended_at, w.active_seconds, w.last_position_ms, w.source, w.created_at, w.updated_at,
       w.library_id, w.library_name, w.stream_container, w.stream_video_codec,
       w.stream_audio_codec, w.stream_bitrate, w.stream_width, w.stream_height,
       w.stream_framerate_hundredths, w.stream_audio_channels, w.stream_is_video_direct,
       w.stream_is_audio_direct, w.stream_transcode_reasons, w.runtime_ms, w.import_record_id,
       w.series_id, w.import_source, w.import_provenance_guard, w.import_origin_record_id,
       ms.name AS media_server_name
FROM watches w
JOIN media_servers ms ON ms.id = w.media_server_id
WHERE w.state <> 'stopped'
  AND NOT EXISTS (
      SELECT 1 FROM media_server_exclusions e
      WHERE e.media_server_id = w.media_server_id
        AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
          OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
              SELECT 1 FROM library_items li WHERE li.media_server_id = w.media_server_id
                AND li.item_id = w.item_id AND li.library_id = e.external_id))))
  )
  AND (w.started_at < sqlc.arg(before_started_at)
       OR (w.started_at = sqlc.arg(before_started_at) AND w.id < sqlc.arg(before_id)))
ORDER BY w.started_at DESC, w.id DESC
LIMIT sqlc.arg(page_size);

-- name: ListUnresolvedWatchItemIDs :many
SELECT DISTINCT w.item_id
FROM watches w
WHERE w.media_server_id = sqlc.arg(media_server_id)
  AND w.library_id = ''
  AND w.item_id > sqlc.arg(after_item_id)
ORDER BY w.item_id
LIMIT sqlc.arg(row_limit);

-- name: BackfillWatchLibrary :execrows
UPDATE watches
SET library_id = sqlc.arg(library_id), library_name = sqlc.arg(library_name)
WHERE media_server_id = sqlc.arg(media_server_id)
  AND item_id = sqlc.arg(item_id)
  AND library_id = '';

-- name: ListPlaybackHistory :many
SELECT w.id, w.media_server_id, w.media_user_id, w.username, w.device_id, w.device_name,
       w.client, w.server_session_id, w.item_id, w.item_name, w.item_type, w.series_name,
       w.season_number, w.episode_number, w.play_method, w.state, w.started_at, w.last_seen_at,
       w.ended_at, w.active_seconds, w.last_position_ms, w.source, w.created_at, w.updated_at,
       w.library_id, w.library_name, w.stream_container, w.stream_video_codec,
       w.stream_audio_codec, w.stream_bitrate, w.stream_width, w.stream_height,
       w.stream_framerate_hundredths, w.stream_audio_channels, w.stream_is_video_direct,
       w.stream_is_audio_direct, w.stream_transcode_reasons, w.runtime_ms, w.import_record_id,
       w.series_id, w.import_source, w.import_provenance_guard, w.import_origin_record_id,
       ms.name AS media_server_name
FROM watches w
JOIN media_servers ms ON ms.id = w.media_server_id
WHERE w.state = 'stopped'
  AND NOT EXISTS (
      SELECT 1 FROM media_server_exclusions e
      WHERE e.media_server_id = w.media_server_id
        AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
          OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
              SELECT 1 FROM library_items li WHERE li.media_server_id = w.media_server_id
                AND li.item_id = w.item_id AND li.library_id = e.external_id))))
  )
  AND (CAST(sqlc.arg(media_server_filter) AS TEXT) = ''
       OR w.media_server_id = CAST(sqlc.arg(media_server_filter) AS TEXT))
  AND (w.started_at < sqlc.arg(before_started_at)
       OR (w.started_at = sqlc.arg(before_started_at) AND w.id < sqlc.arg(before_id)))
ORDER BY w.started_at DESC, w.id DESC
LIMIT sqlc.arg(page_size);

-- name: FindRecentPlaybackWatch :one
SELECT w.id, w.media_server_id, w.media_user_id, w.username, w.device_id, w.device_name,
       w.client, w.server_session_id, w.item_id, w.item_name, w.item_type, w.series_name,
       w.season_number, w.episode_number, w.play_method, w.state, w.started_at, w.last_seen_at,
       w.ended_at, w.active_seconds, w.last_position_ms, w.source, w.created_at, w.updated_at,
       w.library_id, w.library_name, w.stream_container, w.stream_video_codec,
       w.stream_audio_codec, w.stream_bitrate, w.stream_width, w.stream_height,
       w.stream_framerate_hundredths, w.stream_audio_channels, w.stream_is_video_direct,
       w.stream_is_audio_direct, w.stream_transcode_reasons, w.runtime_ms, w.import_record_id,
       w.series_id, w.import_source, w.import_provenance_guard, w.import_origin_record_id,
       ms.name AS media_server_name
FROM watches w
JOIN media_servers ms ON ms.id = w.media_server_id
WHERE w.state = 'stopped'
  AND w.media_server_id = sqlc.arg(media_server_id)
  AND w.media_user_id = sqlc.arg(media_user_id)
  AND w.device_id = sqlc.arg(device_id)
  AND w.item_id = sqlc.arg(item_id)
  AND (w.server_session_id = sqlc.arg(server_session_id)
       OR w.server_session_id = '' OR sqlc.arg(server_session_id) = '')
  AND w.ended_at >= sqlc.arg(ended_after)
ORDER BY w.ended_at DESC, w.id DESC
LIMIT 1;

-- name: ListRecentPlaybackWatches :many
SELECT w.id, w.media_server_id, w.media_user_id, w.username, w.device_id, w.device_name,
       w.client, w.server_session_id, w.item_id, w.item_name, w.item_type, w.series_name,
       w.season_number, w.episode_number, w.play_method, w.state, w.started_at, w.last_seen_at,
       w.ended_at, w.active_seconds, w.last_position_ms, w.source, w.created_at, w.updated_at,
       w.library_id, w.library_name, w.stream_container, w.stream_video_codec,
       w.stream_audio_codec, w.stream_bitrate, w.stream_width, w.stream_height,
       w.stream_framerate_hundredths, w.stream_audio_channels, w.stream_is_video_direct,
       w.stream_is_audio_direct, w.stream_transcode_reasons, w.runtime_ms, w.import_record_id,
       w.series_id, w.import_source, w.import_provenance_guard, w.import_origin_record_id,
       ms.name AS media_server_name
FROM watches w
JOIN media_servers ms ON ms.id = w.media_server_id
WHERE w.state = 'stopped'
  AND w.media_server_id = sqlc.arg(media_server_id)
  AND w.ended_at >= sqlc.arg(ended_after)
ORDER BY w.ended_at DESC, w.id DESC
LIMIT sqlc.arg(page_size);

-- name: CreateWatchSegment :exec
INSERT INTO watch_segments (watch_id, started_at, ended_at, source)
VALUES (sqlc.arg(watch_id), sqlc.arg(started_at), NULL, sqlc.arg(source))
ON CONFLICT (watch_id, started_at) DO NOTHING;

-- name: CloseOpenWatchSegment :execrows
UPDATE watch_segments
SET ended_at = sqlc.arg(ended_at)
WHERE watch_id = sqlc.arg(watch_id) AND ended_at IS NULL;

-- name: UpsertWatchPosition :exec
INSERT INTO watch_positions (
    watch_id, observed_at, position_ms, paused, play_method, source,
    stream_container, stream_video_codec, stream_audio_codec, stream_bitrate,
    stream_width, stream_height, stream_framerate_hundredths, stream_audio_channels,
    stream_is_video_direct, stream_is_audio_direct, stream_transcode_reasons, is_transition
)
VALUES (
    sqlc.arg(watch_id), sqlc.arg(observed_at), sqlc.arg(position_ms), sqlc.arg(paused),
    sqlc.arg(play_method), sqlc.arg(source), sqlc.narg(stream_container),
    sqlc.narg(stream_video_codec), sqlc.narg(stream_audio_codec), sqlc.narg(stream_bitrate),
    sqlc.narg(stream_width), sqlc.narg(stream_height), sqlc.narg(stream_framerate_hundredths),
    sqlc.narg(stream_audio_channels), sqlc.narg(stream_is_video_direct),
    sqlc.narg(stream_is_audio_direct), sqlc.narg(stream_transcode_reasons), sqlc.arg(is_transition)
)
ON CONFLICT (watch_id, observed_at) DO UPDATE SET
    position_ms = excluded.position_ms,
    paused = excluded.paused,
    play_method = excluded.play_method,
    source = excluded.source,
    stream_container = excluded.stream_container,
    stream_video_codec = excluded.stream_video_codec,
    stream_audio_codec = excluded.stream_audio_codec,
    stream_bitrate = excluded.stream_bitrate,
    stream_width = excluded.stream_width,
    stream_height = excluded.stream_height,
    stream_framerate_hundredths = excluded.stream_framerate_hundredths,
    stream_audio_channels = excluded.stream_audio_channels,
    stream_is_video_direct = excluded.stream_is_video_direct,
    stream_is_audio_direct = excluded.stream_is_audio_direct,
    stream_transcode_reasons = excluded.stream_transcode_reasons,
    is_transition = excluded.is_transition;

-- name: GetPlaybackWatch :one
SELECT w.id, w.media_server_id, w.media_user_id, w.username, w.device_id, w.device_name,
       w.client, w.server_session_id, w.item_id, w.item_name, w.item_type, w.series_name,
       w.season_number, w.episode_number, w.play_method, w.state, w.started_at, w.last_seen_at,
       w.ended_at, w.active_seconds, w.last_position_ms, w.source, w.created_at, w.updated_at,
       w.library_id, w.library_name, w.stream_container, w.stream_video_codec,
       w.stream_audio_codec, w.stream_bitrate, w.stream_width, w.stream_height,
       w.stream_framerate_hundredths, w.stream_audio_channels, w.stream_is_video_direct,
       w.stream_is_audio_direct, w.stream_transcode_reasons, w.runtime_ms, w.import_record_id,
       w.series_id, w.import_source, w.import_provenance_guard, w.import_origin_record_id,
       ms.name AS media_server_name
FROM watches w
JOIN media_servers ms ON ms.id = w.media_server_id
WHERE w.id = sqlc.arg(id)
  AND NOT EXISTS (
      SELECT 1 FROM media_server_exclusions e
      WHERE e.media_server_id = w.media_server_id
        AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
          OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
              SELECT 1 FROM library_items li WHERE li.media_server_id = w.media_server_id
                AND li.item_id = w.item_id AND li.library_id = e.external_id))))
  );

-- name: GetPlaybackWatchID :one
SELECT w.id FROM watches w
WHERE w.id = sqlc.arg(id)
  AND NOT EXISTS (
      SELECT 1 FROM media_server_exclusions e
      WHERE e.media_server_id = w.media_server_id
        AND ((e.kind = 'media_user' AND e.external_id = w.media_user_id)
          OR (e.kind = 'library' AND (e.external_id = w.library_id OR EXISTS (
              SELECT 1 FROM library_items li WHERE li.media_server_id = w.media_server_id
                AND li.item_id = w.item_id AND li.library_id = e.external_id))))
  );

-- name: ListWatchPositions :many
SELECT watch_id, observed_at, position_ms, paused, play_method, source,
       stream_container, stream_video_codec, stream_audio_codec, stream_bitrate,
       stream_width, stream_height, stream_framerate_hundredths, stream_audio_channels,
       stream_is_video_direct, stream_is_audio_direct, stream_transcode_reasons, is_transition
FROM watch_positions
WHERE watch_id = sqlc.arg(watch_id)
ORDER BY observed_at DESC
LIMIT 512;

-- name: TrimWatchPositions :exec
DELETE FROM watch_positions
WHERE watch_positions.watch_id = sqlc.arg(watch_id)
  AND watch_positions.observed_at NOT IN (
      SELECT kept.observed_at
      FROM watch_positions AS kept
      WHERE kept.watch_id = sqlc.arg(watch_id)
      ORDER BY kept.is_transition DESC, kept.observed_at DESC
      LIMIT 512
  );
