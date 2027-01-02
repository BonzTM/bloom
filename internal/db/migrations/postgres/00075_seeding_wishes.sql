-- PostgreSQL migration 00075: how long, and how much, a site wants a torrent seeded. seed_percent is the
-- ratio in hundredths. 0 means that the site says nothing, or that nobody kept it before.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE release_results ADD COLUMN seed_minutes BIGINT NOT NULL DEFAULT 0;
ALTER TABLE release_results ADD COLUMN seed_percent BIGINT NOT NULL DEFAULT 0;
ALTER TABLE downloads ADD COLUMN seed_minutes BIGINT NOT NULL DEFAULT 0;
ALTER TABLE downloads ADD COLUMN seed_percent BIGINT NOT NULL DEFAULT 0;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE downloads DROP COLUMN seed_percent;
ALTER TABLE downloads DROP COLUMN seed_minutes;
ALTER TABLE release_results DROP COLUMN seed_percent;
ALTER TABLE release_results DROP COLUMN seed_minutes;
-- +goose StatementEnd
