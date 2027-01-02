-- SQLite migration 00071: downloads that somebody has to deal with, and those that are handled.
-- ended_at is when Bloom first saw that the client was done with the job. For the jobs from
-- before, it is the end that the client named, or else the last look. handled_how says who or
-- what dealt with it.

-- +goose Up
-- +goose StatementBegin
ALTER TABLE downloads ADD COLUMN ended_at TEXT;
ALTER TABLE downloads ADD COLUMN handled_at TEXT;
ALTER TABLE downloads ADD COLUMN handled_how TEXT NOT NULL DEFAULT '';
UPDATE downloads
SET ended_at = MIN(looked_at, COALESCE(strftime('%Y-%m-%dT%H:%M:%S', json_extract(look, '$.ended_at')) || '.000000Z', looked_at))
WHERE phase = 'following' AND job_state IN ('finished', 'failed', 'needs_attention') AND looked_at IS NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE downloads DROP COLUMN handled_how;
ALTER TABLE downloads DROP COLUMN handled_at;
ALTER TABLE downloads DROP COLUMN ended_at;
-- +goose StatementEnd
