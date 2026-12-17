-- +goose Up
-- Without this, a case with no rule flags looks the same whether it passed the checks or
-- they never ran. The default is the safe answer.
ALTER TABLE cases ADD COLUMN rules_checked boolean NOT NULL DEFAULT false;

-- Until now only this sentence told the two apart, so it is read once here and never again.
UPDATE cases SET rules_checked = true
WHERE recommendation_reason NOT LIKE '%The results of the rule checks are missing.';

-- +goose Down
ALTER TABLE cases DROP COLUMN rules_checked;
