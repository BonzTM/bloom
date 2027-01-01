-- SQLite migration 00039: request profiles for anime.
--
-- request_profiles.anime: a new series from this profile gets anime numbering. Every existing profile
-- starts without it, so nothing changes until an operator turns it on.
-- requests.dispatch_anime: the setting that one dispatch used, frozen with its other options.
-- An older binary ignores both columns and adds series as it did before.

-- +goose Up
ALTER TABLE request_profiles ADD COLUMN anime INTEGER NOT NULL DEFAULT 0 CHECK (anime IN (0, 1));
ALTER TABLE requests ADD COLUMN dispatch_anime INTEGER NOT NULL DEFAULT 0 CHECK (dispatch_anime IN (0, 1));

-- +goose Down
ALTER TABLE requests DROP COLUMN dispatch_anime;
ALTER TABLE request_profiles DROP COLUMN anime;
