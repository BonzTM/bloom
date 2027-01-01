-- PostgreSQL migration 00048: the release calendar (spec 0006, OP-3).
-- The platform owns these tables. They are a copy of what the metadata provider says, so
-- an older binary ignores them and a newer one fills them again.
-- - calendar_titles has one row for each title that Bloom tried to read. attempted_at is the
--   newest try, and read_at the newest success. A failed try keeps the dates of the one
--   before. ended says that a series is over, so the library alone does not ask for it again.
-- - calendar_dates.day is text like 2027-03-01 and no timestamp: a release has no time, and
--   so it is the same day in every time zone. season_number and episode_number are -1 for
--   the date of a movie, so that they can be in the key.
-- - calendar_reader has one row. Its lease lets one process read at a time.
-- Who may see a title is not stored here. Each read asks the requests, and two views:
-- - calendar_follows has the kinds that each follow counts for. One without a kind counts
--   for the movie and for the series (migration 00043).
-- - calendar_library has the series of the library outside excluded libraries.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE calendar_titles (
    kind         TEXT COLLATE "C" NOT NULL CHECK (kind IN ('movie', 'series')),
    provider     TEXT COLLATE "C" NOT NULL CHECK (provider IN ('tmdb')),
    provider_id  TEXT COLLATE "C" NOT NULL CHECK (octet_length(provider_id) BETWEEN 1 AND 20),
    title        TEXT COLLATE "C" NOT NULL DEFAULT '' CHECK (octet_length(title) <= 500),
    release_year INTEGER NOT NULL DEFAULT 0 CHECK (release_year BETWEEN 0 AND 9999),
    poster_path  TEXT COLLATE "C" NOT NULL DEFAULT '' CHECK (octet_length(poster_path) <= 500),
    ended        BOOLEAN NOT NULL DEFAULT FALSE,
    failed       BOOLEAN NOT NULL DEFAULT FALSE,
    attempted_at TIMESTAMPTZ NOT NULL,
    read_at      TIMESTAMPTZ,
    PRIMARY KEY (kind, provider, provider_id)
);

CREATE TABLE calendar_dates (
    kind           TEXT COLLATE "C" NOT NULL,
    provider       TEXT COLLATE "C" NOT NULL,
    provider_id    TEXT COLLATE "C" NOT NULL,
    release_type   TEXT COLLATE "C" NOT NULL CHECK (release_type IN
        ('premiere', 'theatrical_limited', 'theatrical', 'digital', 'physical', 'tv', 'episode')),
    season_number  INTEGER NOT NULL DEFAULT -1 CHECK (season_number >= -1),
    episode_number INTEGER NOT NULL DEFAULT -1 CHECK (episode_number >= -1),
    episode_name   TEXT COLLATE "C" NOT NULL DEFAULT '' CHECK (octet_length(episode_name) <= 500),
    day            TEXT COLLATE "C" NOT NULL CHECK (length(day) = 10),
    PRIMARY KEY (kind, provider, provider_id, release_type, season_number, episode_number),
    FOREIGN KEY (kind, provider, provider_id)
        REFERENCES calendar_titles (kind, provider, provider_id) ON DELETE CASCADE
);
CREATE INDEX calendar_dates_day_idx ON calendar_dates (day);

CREATE TABLE calendar_reader (
    id               INTEGER PRIMARY KEY CHECK (id = 1),
    lease_token      TEXT COLLATE "C" NOT NULL DEFAULT '',
    lease_expires_at TIMESTAMPTZ,
    left_out         BIGINT NOT NULL DEFAULT 0 CHECK (left_out >= 0),
    failure          TEXT COLLATE "C" NOT NULL DEFAULT '',
    retry_at         TIMESTAMPTZ
);

CREATE VIEW calendar_follows AS
SELECT account_id, provider, provider_id, kind, created_at FROM title_subscription_kinds
UNION ALL
SELECT subscription.account_id, subscription.provider, subscription.provider_id, kinds.kind, subscription.created_at
FROM title_availability_subscriptions AS subscription
CROSS JOIN (SELECT 'movie' AS kind UNION ALL SELECT 'series' AS kind) AS kinds
WHERE NOT EXISTS (
    SELECT 1 FROM title_subscription_kinds AS known
    WHERE known.account_id = subscription.account_id AND known.provider = subscription.provider
      AND known.provider_id = subscription.provider_id
);

CREATE VIEW calendar_library AS
SELECT item.tmdb_id, COALESCE(item.date_created, item.first_seen_at) AS added_at
FROM media_servers AS server
JOIN library_items AS item ON item.media_server_id = server.id AND item.item_type = 'Series'
 AND item.tmdb_id IS NOT NULL AND item.archived = FALSE
WHERE NOT EXISTS (
    SELECT 1 FROM media_server_exclusions AS excluded_library
    WHERE excluded_library.media_server_id = item.media_server_id AND excluded_library.kind = 'library'
      AND excluded_library.external_id = item.library_id
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP VIEW calendar_library;
DROP VIEW calendar_follows;
DROP TABLE calendar_reader;
DROP TABLE calendar_dates;
DROP TABLE calendar_titles;
-- +goose StatementEnd
