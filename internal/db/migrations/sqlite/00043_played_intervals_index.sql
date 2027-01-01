-- SQLite migration 00043: find the intervals that played in a window of the statistics.
-- Nearly every interval is short, so a range of starts finds it. Long ones and open
-- ones can begin at any time before the window, and each has a small index.

-- +goose Up
-- +goose StatementBegin
CREATE INDEX watch_segments_started_idx ON watch_segments (started_at, ended_at, watch_id);
CREATE INDEX watch_segments_long_idx ON watch_segments (ended_at, started_at, watch_id)
    WHERE julianday(ended_at) - julianday(started_at) > 0.5;
CREATE INDEX watch_segments_open_idx ON watch_segments (started_at, watch_id)
    WHERE ended_at IS NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX watch_segments_open_idx;
DROP INDEX watch_segments_long_idx;
DROP INDEX watch_segments_started_idx;
-- +goose StatementEnd
