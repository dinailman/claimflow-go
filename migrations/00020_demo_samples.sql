-- +goose Up
-- A call that replays a recorded answer says when the real model gave it, so that the case
-- page can label it. It is NULL for a live call.
ALTER TABLE llm_calls ADD COLUMN recorded_at timestamptz;

-- One row per sample a visitor ran in demo mode. The daily limit counts these rows, so
-- that it survives the restarts of a free host. day is fixed when the row is made, in UTC.
CREATE TABLE sample_runs (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sample     text NOT NULL,
    day        date NOT NULL DEFAULT (now() AT TIME ZONE 'UTC')::date,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sample_runs_day ON sample_runs (day);

GRANT SELECT, INSERT ON sample_runs TO claimflow_app;

-- +goose Down
DROP TABLE sample_runs;
ALTER TABLE llm_calls DROP COLUMN recorded_at;
