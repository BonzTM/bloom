-- History deletion queries shared by SQLite and PostgreSQL.

-- name: GetWatchForDeletion :one
SELECT media_server_id, media_user_id, item_id, state, source, ended_at
FROM watches
WHERE id = sqlc.arg(id);

-- name: RecordDeletedWatch :exec
INSERT INTO deleted_watches (
    watch_id, media_server_id, media_user_id, item_id, started_at,
    import_source, import_record_id, import_origin_record_id, deleted_at
)
SELECT w.id, w.media_server_id, w.media_user_id, w.item_id, w.started_at,
       COALESCE(w.import_source, ''), COALESCE(w.import_record_id, ''),
       COALESCE(w.import_origin_record_id, ''), sqlc.arg(deleted_at)
FROM watches w
WHERE w.id = sqlc.arg(id)
ON CONFLICT (watch_id) DO NOTHING;

-- name: DeleteWatch :execrows
DELETE FROM watches WHERE id = sqlc.arg(id);

-- name: ListDeletedPlays :many
-- What an operator deleted of one person and item, as ListStoredPlays.
SELECT watch_id, started_at, import_source, import_record_id, import_origin_record_id
FROM deleted_watches
WHERE media_server_id = sqlc.arg(media_server_id)
  AND media_user_id IN (sqlc.arg(media_user_id), sqlc.arg(user_compact), sqlc.arg(user_hyphenated),
      sqlc.arg(user_upper_compact), sqlc.arg(user_upper_hyphenated))
  AND item_id IN (sqlc.arg(item_id), sqlc.arg(item_compact), sqlc.arg(item_hyphenated),
      sqlc.arg(item_upper_compact), sqlc.arg(item_upper_hyphenated));

-- name: FindDeletedRecord :one
-- The same upstream record. A record ID names one person's item in user data, so
-- the person is part of the match there.
SELECT EXISTS (
    SELECT 1 FROM deleted_watches
    WHERE media_server_id = sqlc.arg(media_server_id)
      AND import_source = sqlc.arg(import_source)
      AND import_record_id = sqlc.arg(import_record_id)
      AND import_record_id <> ''
      AND (import_source <> 'jellyfin_userdata' OR media_user_id = sqlc.arg(media_user_id))
);

-- name: FindDeletedOrigin :one
SELECT EXISTS (
    SELECT 1 FROM deleted_watches
    WHERE media_server_id = sqlc.arg(media_server_id)
      AND import_source = sqlc.arg(import_source)
      AND import_origin_record_id = sqlc.arg(import_origin_record_id)
      AND import_origin_record_id <> ''
);

-- name: DeletedWatchExists :one
SELECT EXISTS (
    SELECT 1 FROM deleted_watches
    WHERE watch_id = sqlc.arg(watch_id) AND media_server_id = sqlc.arg(media_server_id)
);
