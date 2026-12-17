-- Two independent guards: the application role is never granted UPDATE or DELETE
-- on audit_events, and a trigger refuses both for every role, the owner included.
-- The owner could still drop the trigger, so this is append-only, not tamper-proof.

-- +goose Up
-- +goose StatementBegin
CREATE FUNCTION refuse_audit_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit_events is append-only' USING ERRCODE = 'insufficient_privilege';
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER audit_events_append_only
    BEFORE UPDATE OR DELETE OR TRUNCATE ON audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION refuse_audit_change();

GRANT USAGE ON SCHEMA public TO claimflow_app;
GRANT SELECT ON carriers, bookings, reviewers TO claimflow_app;
-- Sample runs create their own booking. Carrier rows are locked to order submissions,
-- and SELECT ... FOR UPDATE needs UPDATE on at least one column.
GRANT INSERT ON bookings TO claimflow_app;
GRANT UPDATE (name) ON carriers TO claimflow_app;
GRANT SELECT, INSERT ON idempotency_keys, rule_flags, extractions, llm_calls, audit_events TO claimflow_app;
GRANT SELECT, INSERT, UPDATE ON cases, jobs, llm_budget_days TO claimflow_app;
GRANT SELECT, INSERT, DELETE ON sessions TO claimflow_app;

-- +goose Down
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM claimflow_app;
REVOKE USAGE ON SCHEMA public FROM claimflow_app;
DROP TRIGGER audit_events_append_only ON audit_events;
DROP FUNCTION refuse_audit_change();
