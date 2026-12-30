-- The episodes a library really holds, kept beside the catalog for title availability.

-- name: UpsertLibraryEpisodeFile :exec
INSERT INTO library_episode_files (
    media_server_id, item_id, series_id, season_number, first_episode, last_episode
) VALUES (
    sqlc.arg(media_server_id), sqlc.arg(item_id), sqlc.arg(series_id),
    sqlc.arg(season_number), sqlc.arg(first_episode), sqlc.arg(last_episode)
)
ON CONFLICT (media_server_id, item_id) DO UPDATE SET
    series_id = excluded.series_id, season_number = excluded.season_number,
    first_episode = excluded.first_episode, last_episode = excluded.last_episode
WHERE library_episode_files.series_id <> excluded.series_id
   OR library_episode_files.season_number <> excluded.season_number
   OR library_episode_files.first_episode <> excluded.first_episode
   OR library_episode_files.last_episode <> excluded.last_episode;

-- name: DeleteLibraryEpisodeFile :exec
DELETE FROM library_episode_files
WHERE media_server_id = sqlc.arg(media_server_id) AND item_id = sqlc.arg(item_id);

-- Active copies of one movie or series on every server, with the addresses a viewer may open.
-- name: ListTitleCopies :many
SELECT item.media_server_id, item.item_id, server.kind, server.name, server.base_url, server.public_url
FROM media_servers AS server
JOIN library_items AS item
  ON item.media_server_id = server.id AND item.item_type = sqlc.arg(item_type)
 AND item.tmdb_id = sqlc.arg(tmdb_id) AND item.archived = FALSE
ORDER BY server.name_key, item.item_id
LIMIT CAST(sqlc.arg(row_limit) AS BIGINT);
