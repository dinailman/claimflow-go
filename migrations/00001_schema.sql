-- +goose Up
CREATE TABLE carriers (
    id   bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code text NOT NULL UNIQUE,
    name text NOT NULL
);

CREATE TABLE bookings (
    id                   bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    reference            text NOT NULL UNIQUE,
    carrier_id           bigint NOT NULL REFERENCES carriers (id),
    origin               text NOT NULL,
    destination          text NOT NULL,
    agreed_rate_cents    bigint NOT NULL CHECK (agreed_rate_cents > 0),
    promised_delivery_on date NOT NULL,
    delivered_on         date,
    created_at           timestamptz NOT NULL DEFAULT now(),
    -- Target for the composite key that keeps a case's carrier and booking in agreement.
    UNIQUE (id, carrier_id)
);

CREATE TABLE reviewers (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username      text NOT NULL UNIQUE,
    password_hash text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sessions (
    token_hash  bytea PRIMARY KEY,
    reviewer_id bigint NOT NULL REFERENCES reviewers (id),
    expires_at  timestamptz NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE cases (
    id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Submission order. "Earlier invoice" in the duplicate rules means a lower seq.
    seq                   bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
    booking_id            bigint NOT NULL,
    carrier_id            bigint NOT NULL,
    invoice_number        text NOT NULL CHECK (invoice_number <> ''),
    invoice_cents         bigint NOT NULL CHECK (invoice_cents > 0),
    exception_report      text CHECK (exception_report <> ''),
    status                text NOT NULL DEFAULT 'pending_triage'
        CHECK (status IN ('pending_triage', 'triaging', 'awaiting_decision', 'approved', 'disputed')),
    recommendation        text CHECK (recommendation IN ('approve', 'dispute', 'manual_review')),
    recommendation_reason text,
    decided_by            bigint REFERENCES reviewers (id),
    decided_at            timestamptz,
    decision_reason       text CHECK (btrim(decision_reason) <> ''),
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),

    FOREIGN KEY (booking_id, carrier_id) REFERENCES bookings (id, carrier_id),

    CONSTRAINT recommendation_exists_once_triaged CHECK (
        (status IN ('pending_triage', 'triaging'))
        = (recommendation IS NULL AND recommendation_reason IS NULL)
        AND (recommendation IS NULL) = (recommendation_reason IS NULL)
    ),
    -- The database, not only the API, refuses a final status without a reviewer.
    CONSTRAINT decided_by_a_reviewer CHECK (
        (status IN ('approved', 'disputed')) = (decided_by IS NOT NULL)
        AND (decided_by IS NULL) = (decided_at IS NULL)
    ),
    CONSTRAINT reason_unless_following_recommendation CHECK (
        status NOT IN ('approved', 'disputed')
        OR (status = 'approved' AND recommendation = 'approve')
        OR (status = 'disputed' AND recommendation = 'dispute')
        OR decision_reason IS NOT NULL
    )
);
CREATE INDEX cases_carrier_invoice ON cases (carrier_id, invoice_number);
CREATE INDEX cases_booking ON cases (booking_id);

CREATE TABLE idempotency_keys (
    key          text PRIMARY KEY,
    request_hash bytea NOT NULL,
    case_id      uuid NOT NULL REFERENCES cases (id),
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE jobs (
    id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    case_id          uuid NOT NULL UNIQUE REFERENCES cases (id),
    state            text NOT NULL DEFAULT 'ready' CHECK (state IN ('ready', 'leased', 'done')),
    attempts         integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    run_at           timestamptz NOT NULL DEFAULT now(),
    lease_token      uuid,
    lease_expires_at timestamptz,
    CHECK ((state = 'leased') = (lease_token IS NOT NULL)),
    CHECK ((lease_token IS NULL) = (lease_expires_at IS NULL))
);
CREATE INDEX jobs_ready ON jobs (run_at) WHERE state = 'ready';
CREATE INDEX jobs_leased ON jobs (lease_expires_at) WHERE state = 'leased';

CREATE TABLE rule_flags (
    case_id uuid NOT NULL REFERENCES cases (id),
    kind    text NOT NULL CHECK (kind IN (
        'exact_duplicate', 'suspected_duplicate', 'overcharge', 'late_delivery', 'delivery_unconfirmed')),
    detail  jsonb NOT NULL DEFAULT '{}',
    PRIMARY KEY (case_id, kind)
);

-- One row per case that had an exception report, whether or not reading it worked.
CREATE TABLE extractions (
    case_id        uuid PRIMARY KEY REFERENCES cases (id),
    failure_reason text,
    category       text CHECK (category IN (
        'damage', 'shortage', 'late_delivery', 'unauthorized_charge', 'other')),
    quoted_clause  text,
    quote_verified boolean,
    confidence     double precision CHECK (confidence BETWEEN 0 AND 1),
    CHECK (
        (failure_reason IS NOT NULL AND num_nonnulls(category, quoted_clause, quote_verified, confidence) = 0)
        OR (failure_reason IS NULL AND num_nulls(category, quoted_clause, quote_verified, confidence) = 0)
    )
);

CREATE TABLE llm_calls (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    case_id       uuid NOT NULL REFERENCES cases (id),
    attempt       integer NOT NULL CHECK (attempt > 0),
    provider      text NOT NULL,
    model         text NOT NULL,
    outcome       text NOT NULL,
    input_tokens  integer NOT NULL DEFAULT 0 CHECK (input_tokens >= 0),
    output_tokens integer NOT NULL DEFAULT 0 CHECK (output_tokens >= 0),
    cost_microusd bigint NOT NULL DEFAULT 0 CHECK (cost_microusd >= 0),
    latency_ms    integer NOT NULL CHECK (latency_ms >= 0),
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX llm_calls_case ON llm_calls (case_id);

CREATE TABLE llm_budget_days (
    day            date PRIMARY KEY,
    spent_microusd bigint NOT NULL DEFAULT 0 CHECK (spent_microusd >= 0)
);

CREATE TABLE audit_events (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    case_id     uuid NOT NULL REFERENCES cases (id),
    kind        text NOT NULL,
    from_status text,
    to_status   text,
    actor       text NOT NULL,
    detail      jsonb NOT NULL DEFAULT '{}',
    occurred_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_events_case ON audit_events (case_id, id);

-- +goose Down
DROP TABLE audit_events, llm_budget_days, llm_calls, extractions, rule_flags, jobs,
    idempotency_keys, cases, sessions, reviewers, bookings, carriers;
