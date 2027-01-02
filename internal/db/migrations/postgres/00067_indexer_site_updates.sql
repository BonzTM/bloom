-- PostgreSQL migration 00067: how the site with a definition stands to the set in use (SD-7 in spec 0007).
-- source is where the copy of the site is from, and empty for an upload or when nobody knows.
-- judged_set_id is the last set whose file Bloom compared with the copy. The update columns say
-- what came of it: the state, the file by its checksum, its set, the reason with a host, and for
-- a try that said nothing about the file, the number of tries and the next one.
-- An older version ignores them. The site goes on with its copy.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE indexer_site_definitions ADD COLUMN source TEXT COLLATE "C" NOT NULL DEFAULT '';
ALTER TABLE indexer_site_definitions ADD COLUMN judged_set_id TEXT COLLATE "C" NOT NULL DEFAULT '';
ALTER TABLE indexer_site_definitions ADD COLUMN update_state TEXT COLLATE "C" NOT NULL DEFAULT '';
ALTER TABLE indexer_site_definitions ADD COLUMN update_checksum TEXT COLLATE "C" NOT NULL DEFAULT '';
ALTER TABLE indexer_site_definitions ADD COLUMN update_version TEXT COLLATE "C" NOT NULL DEFAULT '';
ALTER TABLE indexer_site_definitions ADD COLUMN update_source TEXT COLLATE "C" NOT NULL DEFAULT '';
ALTER TABLE indexer_site_definitions ADD COLUMN update_reason TEXT COLLATE "C" NOT NULL DEFAULT '';
ALTER TABLE indexer_site_definitions ADD COLUMN update_host TEXT COLLATE "C" NOT NULL DEFAULT '';
ALTER TABLE indexer_site_definitions ADD COLUMN update_tries BIGINT NOT NULL DEFAULT 0 CHECK (update_tries >= 0);
ALTER TABLE indexer_site_definitions ADD COLUMN update_at TIMESTAMPTZ;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE indexer_site_definitions DROP COLUMN update_at;
ALTER TABLE indexer_site_definitions DROP COLUMN update_tries;
ALTER TABLE indexer_site_definitions DROP COLUMN update_host;
ALTER TABLE indexer_site_definitions DROP COLUMN update_reason;
ALTER TABLE indexer_site_definitions DROP COLUMN update_source;
ALTER TABLE indexer_site_definitions DROP COLUMN update_version;
ALTER TABLE indexer_site_definitions DROP COLUMN update_checksum;
ALTER TABLE indexer_site_definitions DROP COLUMN update_state;
ALTER TABLE indexer_site_definitions DROP COLUMN judged_set_id;
ALTER TABLE indexer_site_definitions DROP COLUMN source;
-- +goose StatementEnd
