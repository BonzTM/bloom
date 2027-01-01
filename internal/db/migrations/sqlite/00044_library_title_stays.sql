-- SQLite migration 00044: when each movie and series came to a library and left it.
-- A stay begins and ends when a completed catalog walk finds the change, so a day
-- that was shown never changes. An older version that changes the catalog writes
-- nothing here, and the next completed walk catches up.
-- The record of a library starts with the first walk that completes after this
-- migration. For the days before, the catalog has only the first sighting of each
-- title, and the titles of the first sighting of a library are its starting stock.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE library_title_stays (
    media_server_id TEXT NOT NULL REFERENCES media_servers(id) ON DELETE CASCADE,
    item_id         TEXT NOT NULL CHECK (length(CAST(item_id AS BLOB)) BETWEEN 1 AND 128),
    library_id      TEXT NOT NULL CHECK (length(CAST(library_id AS BLOB)) BETWEEN 1 AND 128),
    began_at        TEXT NOT NULL,
    ended_at        TEXT CHECK (ended_at IS NULL OR ended_at >= began_at),
    stock           INTEGER NOT NULL CHECK (stock IN (0, 1)),
    PRIMARY KEY (media_server_id, item_id, library_id, began_at)
);
-- A title can be open in two libraries: an excluded one keeps its record as it is.
CREATE UNIQUE INDEX library_title_stays_open_idx ON library_title_stays (media_server_id, item_id, library_id)
    WHERE ended_at IS NULL;
CREATE INDEX library_title_stays_library_idx
    ON library_title_stays (media_server_id, library_id, began_at, ended_at);

-- walked_at names the last walk that read the library: when that walk started.
-- recorded_from is when the first completed one did. Until then, no total is known.
CREATE TABLE library_title_records (
    media_server_id TEXT NOT NULL REFERENCES media_servers(id) ON DELETE CASCADE,
    library_id      TEXT NOT NULL CHECK (length(CAST(library_id AS BLOB)) BETWEEN 1 AND 128),
    walked_at       TEXT NOT NULL,
    recorded_from   TEXT,
    PRIMARY KEY (media_server_id, library_id)
);

INSERT INTO library_title_stays (media_server_id, item_id, library_id, began_at, ended_at, stock)
SELECT li.media_server_id, li.item_id, li.library_id, li.first_seen_at,
       CASE WHEN li.archived = FALSE THEN NULL
            WHEN li.updated_at > li.first_seen_at THEN li.updated_at
            ELSE li.first_seen_at END,
       li.first_seen_at = first_walk.seen_at
FROM library_items li
JOIN (SELECT media_server_id, library_id, MIN(first_seen_at) AS seen_at
      FROM library_items GROUP BY media_server_id, library_id) first_walk
  ON first_walk.media_server_id = li.media_server_id AND first_walk.library_id = li.library_id
WHERE li.item_type IN ('Movie', 'Series');
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE library_title_records;
DROP TABLE library_title_stays;
-- +goose StatementEnd
