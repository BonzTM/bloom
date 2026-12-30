-- PostgreSQL migration 00037: remember deleted history rows.
-- Imports are repeatable, so a deleted watch would return with the next run. A
-- tombstone keeps only what recognizes the same play again; it carries no title,
-- device, or username and goes with its media server.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE deleted_watches (
    watch_id                TEXT COLLATE "C" PRIMARY KEY,
    media_server_id         TEXT NOT NULL REFERENCES media_servers(id) ON DELETE CASCADE,
    media_user_id           TEXT COLLATE "C" NOT NULL,
    item_id                 TEXT COLLATE "C" NOT NULL,
    started_at              TIMESTAMPTZ NOT NULL,
    import_source           TEXT COLLATE "C" NOT NULL DEFAULT '',
    import_record_id        TEXT COLLATE "C" NOT NULL DEFAULT '' CHECK (octet_length(import_record_id) <= 256),
    import_origin_record_id TEXT COLLATE "C" NOT NULL DEFAULT '' CHECK (octet_length(import_origin_record_id) <= 128),
    deleted_at              TIMESTAMPTZ NOT NULL
);
CREATE INDEX deleted_watches_play_idx
    ON deleted_watches (media_server_id, media_user_id, item_id, started_at);
CREATE INDEX deleted_watches_record_idx
    ON deleted_watches (media_server_id, import_source, import_record_id)
    WHERE import_record_id <> '';
CREATE INDEX deleted_watches_origin_idx
    ON deleted_watches (media_server_id, import_source, import_origin_record_id)
    WHERE import_origin_record_id <> '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE deleted_watches;
-- +goose StatementEnd
