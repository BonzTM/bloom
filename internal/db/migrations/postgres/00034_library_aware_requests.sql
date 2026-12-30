-- PostgreSQL migration 00034: library-aware requests.
--
-- media_servers.public_url: the address people open in a browser, when it differs from base_url.
-- requests.cancelled_at: set when a pending request is taken back. The row keeps the stored status
-- 'declined', so a binary that predates this column still reads it as closed and outside the quota.
-- request_profiles.separate_copy: the profile fills its own copy (for example 4K), so a copy already
-- in the library does not satisfy it.
-- library_syncs.completed_walk_started_at: when the last completed walk began. A title fulfilled
-- after that moment is newer than the catalog.
-- library_episode_files: the episodes a library really holds, one narrow row per episode file, so a
-- page of series can be counted from one index.

-- +goose Up
ALTER TABLE media_servers ADD COLUMN public_url TEXT NOT NULL DEFAULT ''
    CHECK (octet_length(public_url) <= 2048);

ALTER TABLE requests ADD COLUMN cancelled_at TIMESTAMPTZ;
CREATE INDEX requests_title_state_idx ON requests(provider, kind, provider_id, status, updated_at);

-- Profiles named for a second quality start with the flag when another profile covers the same kind.
ALTER TABLE request_profiles ADD COLUMN separate_copy BOOLEAN NOT NULL DEFAULT FALSE;
UPDATE request_profiles SET separate_copy = TRUE
WHERE (LOWER(name || ' ' || quality_profile) LIKE '%4k%' OR LOWER(name || ' ' || quality_profile) LIKE '%uhd%' OR LOWER(name || ' ' || quality_profile) LIKE '%2160%' OR LOWER(name || ' ' || quality_profile) LIKE '%ultra%hd%')
  AND EXISTS (
      SELECT 1 FROM request_profiles AS other
      WHERE other.id <> request_profiles.id
        AND ((other.accepts_movies = TRUE AND request_profiles.accepts_movies = TRUE)
          OR (other.accepts_series = TRUE AND request_profiles.accepts_series = TRUE))
        AND LOWER(other.name || ' ' || other.quality_profile) NOT LIKE '%4k%' AND LOWER(other.name || ' ' || other.quality_profile) NOT LIKE '%uhd%'
        AND LOWER(other.name || ' ' || other.quality_profile) NOT LIKE '%2160%' AND LOWER(other.name || ' ' || other.quality_profile) NOT LIKE '%ultra%hd%'
  );

ALTER TABLE library_syncs ADD COLUMN completed_walk_started_at TIMESTAMPTZ;
UPDATE library_syncs SET completed_walk_started_at = started_at WHERE state = 'completed';
-- The backfill below cannot tell a placeholder from a file, or know the range of a file that spans
-- episodes: the older catalog kept neither. A walk queued now corrects both as soon as Bloom starts.
UPDATE library_syncs SET
    state = 'pending', cursor = '', seen_count = 0, upserted_count = 0, archived_count = 0,
    last_error = '', lease_token = '', lease_expires_at = NULL, started_at = NULL, finished_at = NULL;

CREATE TABLE library_episode_files (
    media_server_id TEXT NOT NULL REFERENCES media_servers(id) ON DELETE CASCADE,
    item_id         TEXT COLLATE "C" NOT NULL,
    series_id       TEXT COLLATE "C" NOT NULL,
    season_number   INTEGER NOT NULL CHECK (season_number >= 0),
    first_episode   INTEGER NOT NULL CHECK (first_episode >= 0),
    last_episode    INTEGER NOT NULL,
    PRIMARY KEY (media_server_id, item_id),
    CHECK (last_episode >= first_episode)
);
CREATE INDEX library_episode_files_series_idx
    ON library_episode_files (media_server_id, series_id, season_number, first_episode, last_episode);
INSERT INTO library_episode_files (media_server_id, item_id, series_id, season_number, first_episode, last_episode)
SELECT media_server_id, item_id, series_id, season_number, index_number, index_number
FROM library_items
WHERE item_type = 'Episode' AND archived = FALSE AND series_id <> '' AND season_number >= 0 AND index_number >= 0;

-- +goose Down
DROP TABLE library_episode_files;
ALTER TABLE library_syncs DROP COLUMN completed_walk_started_at;
ALTER TABLE request_profiles DROP COLUMN separate_copy;
DROP INDEX requests_title_state_idx;
ALTER TABLE requests DROP COLUMN cancelled_at;
ALTER TABLE media_servers DROP COLUMN public_url;
