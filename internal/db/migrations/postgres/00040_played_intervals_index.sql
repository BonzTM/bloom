-- PostgreSQL migration 00040: find the intervals that played in a window of the statistics.
-- Nearly every interval is short, so a range of starts finds it. Long ones and open
-- ones can begin at any time before the window, and each has an index of its own.

-- +goose Up
-- +goose StatementBegin
CREATE INDEX watch_segments_started_idx ON watch_segments (started_at, ended_at, watch_id);
CREATE INDEX watch_segments_length_idx ON watch_segments ((ended_at - started_at));
CREATE INDEX watch_segments_open_idx ON watch_segments (started_at, watch_id)
    WHERE ended_at IS NULL;
-- Only an index on the length itself gives the planner statistics about it. Without
-- them it expects many long intervals, and reads every watch to join them.
ANALYZE watch_segments;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX watch_segments_open_idx;
DROP INDEX watch_segments_length_idx;
DROP INDEX watch_segments_started_idx;
-- +goose StatementEnd
