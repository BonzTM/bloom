-- SQLite migration 00070: downloads that stall, and jobs that their client has no more.
-- idle_ms adds up the time in which a job downloads and no byte comes. byte_at is the last look
-- with fewer missing bytes than the one before. absent_since is the first look without the job,
-- and is_missing says that a look some minutes later did not have it either.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE downloads ADD COLUMN idle_ms INTEGER NOT NULL DEFAULT 0 CHECK (idle_ms >= 0);
ALTER TABLE downloads ADD COLUMN byte_at TEXT;
ALTER TABLE downloads ADD COLUMN absent_since TEXT;
ALTER TABLE downloads ADD COLUMN is_missing INTEGER NOT NULL DEFAULT 0 CHECK (is_missing IN (0, 1));
ALTER TABLE download_clients ADD COLUMN stalled_after_minutes INTEGER NOT NULL DEFAULT 60 CHECK (stalled_after_minutes BETWEEN 15 AND 10080);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE download_clients DROP COLUMN stalled_after_minutes;
ALTER TABLE downloads DROP COLUMN is_missing;
ALTER TABLE downloads DROP COLUMN absent_since;
ALTER TABLE downloads DROP COLUMN byte_at;
ALTER TABLE downloads DROP COLUMN idle_ms;
-- +goose StatementEnd
