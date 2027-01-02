-- PostgreSQL migration 00056: waits, health, and an off for each site of the indexers module.
-- failures counts the failed calls in a row, and failed_since is the time of the first one.
-- needs_search says that only a search can show that the site works again. Bloom itself
-- makes no call before wait_until. connection grows with each change of the address, the key,
-- or the kind, and a result counts only for the connection that it is from. A site without turned_off_at is on. While
-- one is off, called_at is far in the future, because an older version reads only that.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE indexer_sites ADD COLUMN connection BIGINT NOT NULL DEFAULT 0;
ALTER TABLE indexer_sites ADD COLUMN failures BIGINT NOT NULL DEFAULT 0;
ALTER TABLE indexer_sites ADD COLUMN needs_search BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE indexer_sites ADD COLUMN failed_since TIMESTAMPTZ;
ALTER TABLE indexer_sites ADD COLUMN failure_reason TEXT COLLATE "C" NOT NULL DEFAULT '';
ALTER TABLE indexer_sites ADD COLUMN failure_host TEXT COLLATE "C" NOT NULL DEFAULT '';
ALTER TABLE indexer_sites ADD COLUMN wait_until TIMESTAMPTZ;
ALTER TABLE indexer_sites ADD COLUMN turned_off_at TIMESTAMPTZ;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
UPDATE indexer_sites SET called_at = created_at WHERE turned_off_at IS NOT NULL;
ALTER TABLE indexer_sites DROP COLUMN turned_off_at;
ALTER TABLE indexer_sites DROP COLUMN wait_until;
ALTER TABLE indexer_sites DROP COLUMN failure_host;
ALTER TABLE indexer_sites DROP COLUMN failure_reason;
ALTER TABLE indexer_sites DROP COLUMN failed_since;
ALTER TABLE indexer_sites DROP COLUMN needs_search;
ALTER TABLE indexer_sites DROP COLUMN failures;
ALTER TABLE indexer_sites DROP COLUMN connection;
-- +goose StatementEnd
