-- +goose Up
-- Says where an extraction came from when no live model gave it, such as a recorded answer
-- in the demo. It is saved with the extraction, so the label cannot be lost on its own. NULL
-- for a live answer. The service's existing INSERT and SELECT grants on the table cover it.
ALTER TABLE extractions ADD COLUMN source text;

-- Calls replayed before this migration keep their label in llm_calls.
UPDATE extractions e SET source = 'Replayed, recorded from ' || c.model || ' on ' || to_char(c.recorded_at AT TIME ZONE 'UTC', 'YYYY-MM-DD')
FROM (
    SELECT DISTINCT ON (case_id) case_id, model, recorded_at FROM llm_calls
    WHERE provider = 'recorded' AND recorded_at IS NOT NULL
    ORDER BY case_id, id DESC
) c
WHERE c.case_id = e.case_id AND e.failure_reason IS NULL;

-- +goose Down
ALTER TABLE extractions DROP COLUMN source;
