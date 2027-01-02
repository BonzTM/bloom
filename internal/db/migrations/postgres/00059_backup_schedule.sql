-- PostgreSQL migration 00059: the scheduled backups.
-- - backup_schedule has one row. Its lease lets one process make a backup at a time.
--   series is a random ID in the name of each file. handled_restores is how many restores
--   this database had when the series began. Each restore adds one record to restores, so
--   another number means that the files of the series can belong to somebody else too.
--   started_at is there from the start of a run to its end. After a kill it stays.
--   leftovers counts the files that could not be removed after the last run.
-- - backup_files has each file of the series. Bloom deletes no other file. number is the
--   order of writing, because the clock can go back. state says what a run was about to do
--   with the file, so that the next run can finish it after a kill.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE backup_schedule (
    id               INTEGER PRIMARY KEY CHECK (id = 1),
    series           TEXT NOT NULL DEFAULT '' CHECK (length(series) IN (0, 32)),
    handled_restores BIGINT NOT NULL DEFAULT 0 CHECK (handled_restores >= 0),
    lease_token      TEXT NOT NULL DEFAULT '',
    lease_expires_at TIMESTAMPTZ,
    started_at       TIMESTAMPTZ,
    last_good_at     TIMESTAMPTZ,
    last_good_size   BIGINT NOT NULL DEFAULT 0 CHECK (last_good_size >= 0),
    failure          TEXT NOT NULL DEFAULT '',
    failed_at        TIMESTAMPTZ,
    retry_at         TIMESTAMPTZ,
    leftovers        BIGINT NOT NULL DEFAULT 0 CHECK (leftovers >= 0),
    leftover_reason  TEXT NOT NULL DEFAULT '',
    confirmed        BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE TABLE backup_files (
    name       TEXT PRIMARY KEY CHECK (length(name) BETWEEN 1 AND 200),
    number     BIGINT NOT NULL UNIQUE CHECK (number > 0),
    state      TEXT NOT NULL CHECK (state IN ('writing', 'publishing', 'complete', 'deleting')),
    size       BIGINT NOT NULL DEFAULT 0 CHECK (size >= 0),
    checksum   TEXT NOT NULL DEFAULT '' CHECK (length(checksum) IN (0, 64)),
    created_at TIMESTAMPTZ NOT NULL
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE backup_files;
DROP TABLE backup_schedule;
-- +goose StatementEnd
