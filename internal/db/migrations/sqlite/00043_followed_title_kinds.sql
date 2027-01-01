-- SQLite migration 00043: the kind of a followed title.
--
-- TMDB numbers movies and series separately, so a followed title needs its kind.
-- title_availability_subscriptions keeps its key, because an older binary inserts, looks up and
-- deletes by it. title_subscription_kinds holds the kinds of such a row:
-- - No row here: the kind is not known. The subscription is from before this migration, or an older
--   binary or a client that names no kind made it. It counts for the movie and for the series.
-- - One or two rows: only these kinds count.
-- An older binary ignores this table, and its deletes remove these rows too.
-- title, release_year and poster_path are a copy for the list of followed titles. details_at says
-- when it was read, and NULL means never. The list asks the metadata provider only for rows without
-- a copy or with an old one, and for subscriptions without a kind, which have no row for a copy.

-- +goose Up
CREATE TABLE title_subscription_kinds (
    account_id TEXT NOT NULL,
    provider TEXT NOT NULL,
    provider_id TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('movie', 'series')),
    created_at TEXT NOT NULL,
    title TEXT NOT NULL DEFAULT '' CHECK (length(CAST(title AS BLOB)) <= 500),
    release_year INTEGER NOT NULL DEFAULT 0 CHECK (release_year BETWEEN 0 AND 9999),
    poster_path TEXT NOT NULL DEFAULT '' CHECK (length(CAST(poster_path AS BLOB)) <= 500),
    details_at TEXT,
    PRIMARY KEY (account_id, provider, provider_id, kind),
    FOREIGN KEY (account_id, provider, provider_id)
        REFERENCES title_availability_subscriptions (account_id, provider, provider_id) ON DELETE CASCADE
) STRICT;

-- +goose Down
DROP TABLE title_subscription_kinds;
