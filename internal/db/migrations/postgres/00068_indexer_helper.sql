-- PostgreSQL migration 00068: the helper for sites with a bot check (spec 0007, SD-9).
-- The indexers module owns this table. It has one row, or none while the helper is off. id
-- changes with the address, so each address has its own row in connection_health. There is no
-- credential. An older version calls no helper and ignores the table.

-- +goose Up
-- +goose StatementBegin
CREATE TABLE indexer_helper (
    singleton  INTEGER PRIMARY KEY CHECK (singleton = 1),
    id         TEXT COLLATE "C" NOT NULL CHECK (length(id) = 36),
    address    TEXT COLLATE "C" NOT NULL CHECK (length(address) BETWEEN 1 AND 2048),
    changed_at TIMESTAMPTZ NOT NULL
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE indexer_helper;
-- +goose StatementEnd
