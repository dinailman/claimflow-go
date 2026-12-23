# Technical Requirements Document: ClaimFlow

| Field | Value |
| --- | --- |
| Status | Built and deployed |
| Date | 2026-12-22 |
| Owner | dinailman |
| Repository | `github.com/dinailman/claimflow-go` |
| Live | https://claimflow-go.onrender.com |
| Related | [README](../README.md), [Glossary](../GLOSSARY.md), [ADRs](adr) |

## 1. Purpose and scope

**Problem.** A shipper receives carrier invoices that may be wrong: billed twice, above the agreed rate, or for a late or damaged delivery. The numbers can be checked against known data, but what went wrong is often only in a free-text exception report. An LLM can read those reports, but it can also misread them, invent quotes, follow instructions hidden in the text, or be unavailable, so it must not decide what gets paid.

**In scope.**
- Submission of carrier invoices with an optional exception report, idempotent by key.
- Background triage: deterministic rule flags, LLM extraction checked in Go, and a fixed recommendation policy.
- A final human decision with login, and an append-only audit history.
- Gemini as the one model provider, with a fake extractor for local use and recorded answers for the public demo.
- An eval of the extraction against 25 labelled cases, replayed in CI.
- Server-rendered review pages, a public demo mode, and deployment on Render and Neon.

**Out of scope.**
- Automatic approval or payment; partial payment; reopening a decided case.
- APIs for bookings or delivery events; currencies other than USD; more than one category per report.
- Sign-up, user management and several shippers.
- Kafka, Redis, or workers as a separate service; a second LLM provider; live model calls from the public demo.

## 2. Actors and use cases

| Actor | Use cases |
| --- | --- |
| Shipper's system | Submit a carrier invoice with an `Idempotency-Key`; read cases |
| Reviewer | Log in; read a case with its evidence; approve or dispute it; log out |
| Visitor to the public demo | Run a sample; read cases; decide as the published `demo` reviewer |
| Operator | With the owner connection: run migrations and seeding, create reviewers; run the live eval; deploy |

## 3. Functional requirements

### Submission
- **FR-01 Accept and queue.** `POST /v1/cases` shall validate the invoice, then save the case, its triage job, its idempotency record and a `submitted` audit event in one transaction, and answer 202 with the case ID without waiting for triage.
- **FR-02 Idempotency.** The same key and content shall return the original case. The same key with different content shall answer 422 and create nothing. Content is compared as parsed fields, so JSON key order and whitespace do not matter. Fifty simultaneous submissions with one key shall create one case.
- **FR-03 Validation.** Missing fields, a non-positive amount or one above $10 million, a currency other than USD, a reference or invoice number above 100 characters, a report above `REPORT_MAX_CHARS`, and text PostgreSQL cannot store shall each be refused, all reported in one 422 naming the fields. An unknown booking answers 422. A malformed body answers 400, an oversized one 413, without quoting the decoder's error.

### Triage
- **FR-04 Rule flags.** Triage shall raise: an exact duplicate (same carrier and invoice number, ignoring case and surrounding spaces); a suspected duplicate (another invoice for an already invoiced booking, replaced by the exact flag when both apply); an overcharge more than `OVERCHARGE_TOLERANCE_BPS` above the agreed rate, in whole cents; a late delivery (after the promised date); and an unconfirmed delivery (no delivery date). Each flag carries the values compared.
- **FR-05 Duplicate order.** A case shall be judged only against cases with a lower submission sequence. Submission locks the carrier, so of two invoices arriving together only the later is flagged.
- **FR-06 Extraction.** For a case with a report, the extractor shall return a category (`damage`, `shortage`, `late_delivery`, `unauthorized_charge`, `other`), a quoted clause and a confidence. Go code shall treat an unknown category, a confidence outside 0 to 1 or NaN, and unstorable text as a failed extraction, and shall verify that the quote occurs in the report as whole words, ignoring case and spacing.
- **FR-07 Recommendation policy**, first match wins:

  | Evidence | Recommendation |
  | --- | --- |
  | Exact duplicate | Dispute |
  | Missing invoice or booking details, or an unrecognised flag | Manual review |
  | Extraction failed, quote not verified, or confidence below 0.7 | Manual review |
  | Suspected duplicate, unconfirmed delivery, or category `other` | Manual review |
  | Report says late but the booking says on time | Manual review |
  | Overcharge or late delivery flag; or a damage, shortage, late delivery or unauthorized charge extraction | Dispute |
  | No flags and no report | Approve |
  | Anything else | Manual review |

- **FR-08 Rule checks recorded.** A case shall record whether its rule checks ran, so that "no rule flags" is never shown for checks that did not run.

### Workers
- **FR-09 Queue.** Workers shall claim jobs with `FOR UPDATE SKIP LOCKED` and a lease token, at most `TRIAGE_WORKERS` at once. Results shall be saved, and the job finished, in one transaction only while the lease token still matches.
- **FR-10 Recovery.** An expired lease shall be claimed again. Attempts are counted on claim, so a job that crashes its process every time still runs out. A failed attempt is retried with doubling, randomised delays from `TRIAGE_RETRY_DELAY`, honouring a provider's retry delay of at most 5 minutes. After `TRIAGE_MAX_ATTEMPTS`, or on a permanent error, the case goes to the reviewer with the reason and with its rule flags where they can be computed; an exact duplicate is still disputed.
- **FR-11 Idle and shutdown.** With nothing queued, retrying or leased, workers shall send no queries. They wake on submission, at startup, and when the next retry or lease expiry is due. Shutdown stops claiming, lets current jobs finish, and releases unfinished ones within `SHUTDOWN_TIMEOUT`.

### Model calls
- **FR-12 Gemini client.** One call per request to `generateContent` with a JSON schema, a system instruction that treats the report as untrusted data between tags, minimal thinking, at most 2,048 output tokens, no tools, and the API key in a header. Timeouts, rate limits and server errors are retryable; rejections, refusals, truncated and unusable answers are not.
- **FR-13 Budget.** Before each call, its worst-case cost shall be reserved atomically from the UTC day's `LLM_DAILY_BUDGET_CENTS`, then settled to the real cost. A call that may have been billed keeps its worst case. Over budget, the case goes to the reviewer without a call.
- **FR-14 Call log.** Every call shall be recorded with its attempt, model, outcome, tokens, estimated cost at list price and latency, including failed calls and calls whose job later lost its lease.

### Decisions and access
- **FR-15 Login.** Reviewers log in with a username and password; sessions last 12 hours, are stored as hashes, and end on the server at logout. Login is limited to 10 attempts per client per 15 minutes and does not reveal whether an account exists.
- **FR-16 Decision.** A logged-in reviewer may approve or dispute a case awaiting decision. Following an approve or dispute recommendation needs no reason; an override or a manual review decision does. A decision is final: deciding again, or before triage, answers 409, and of two simultaneous decisions exactly one succeeds. The database refuses a final status without a reviewer, and an override without a reason.
- **FR-17 Audit.** Every status change shall be recorded with its actor, time, and for a decision the recommendation, the reason and whether it was an override.

### Pages
- **FR-18 Review pages.** The service shall render a landing page with recent cases and a case page showing the invoice beside its booking, rule flags, the report with the verified quote marked, the extraction, the recommendation, the decision, the audit history and model usage. Pages update by polling while triage runs, keep working through failed polls, and use the same login and decision rules as the API.

### Demo mode
- **FR-19 Samples.** With `DEMO_MODE=true`, six samples shall be offered. Each run creates its own booking and goes through the normal submission path; the duplicate sample first submits its own earlier invoice. Reports are read from recorded eval answers, labelled with their model and date; the label is saved with the extraction and returned with the case. The failure sample is a simulated timeout and says so. The service refuses to start if a recording is not of `GEMINI_MODEL`.
- **FR-20 Demo rules.** No live model is called and no key is needed. Custom submissions answer 403. Each visitor may run `DEMO_SAMPLES_PER_HOUR` samples an hour, counted in memory, and all visitors together `DEMO_SAMPLES_PER_DAY` a UTC day, counted in the database. Decisions take one of five fixed reasons. The login page shows the demo account. The service refuses to start if a sample's recording is missing or stale.
- **FR-21 Visitor address.** Limits count a visitor by the address in `CLIENT_IP_HEADER`, or by the connection when the header is unset or unusable. IPv6 addresses count per /64. `GET /v1/whoami` returns the caller's key and the address headers their request arrived with.

## 4. Non-functional requirements

### Safety of the recommendation
- The LLM never recommends or decides; an unverified quote never supports a dispute; approval needs no flags and no report. One test tries every combination of evidence to prove it.
- A report cannot close its own data tags: tags inside it are replaced before sending.

### Resilience
- No case is lost or stuck: every failure path ends at a reviewer with a reason.
- A crash during a model call can repeat the call, but the result is applied once.

### Security
- The running service has only the restricted `claimflow_app` account: it can read and add rows, update cases, jobs and the daily budget, and end sessions, but it cannot change the schema, delete cases or change audit history. The owner account is used only by operator commands.
- Audit history is append-only: no grant to change it, plus a trigger that refuses updates, deletes and truncation for every role. The owner could drop the trigger, so it is not tamper-proof.
- Cross-site requests are refused; session cookies are `HttpOnly`, `Secure` and `SameSite=Lax`; login redirects stay on the site. Pages send a strict Content-Security-Policy with no inline scripts or styles and load nothing from other sites.
- The API key and provider error text never reach logs, responses or audit history.

### Cost and observability
- Every model call's tokens, estimated cost and latency are recorded and shown on the case page.
- An idle site costs nothing: Render sleeps after 15 minutes, and Neon scales to zero because the pool closes idle connections after a minute.

### Maintainability
- Triage policy is pure Go with no I/O. All SQL lives in one package. Terms follow the [glossary](../GLOSSARY.md).

## 5. Architecture

One Go binary serves the JSON API and the HTML pages and runs the worker pool ([ADR 0003](adr/0003-workers-inside-the-web-process.md)). PostgreSQL holds the data and the job queue ([ADR 0001](adr/0001-postgres-as-the-queue.md)). The model only extracts ([ADR 0002](adr/0002-llm-extracts-policy-recommends-human-decides.md)).

```mermaid
sequenceDiagram
    participant C as Client
    participant A as API
    participant DB as PostgreSQL
    participant W as Worker
    participant M as Gemini
    C->>A: POST /v1/cases (Idempotency-Key)
    A->>DB: lock carrier; insert case, job, key, audit (one transaction)
    A-->>C: 202 case ID
    A->>W: wake
    W->>DB: claim job (SKIP LOCKED, lease)
    W->>DB: load evidence and earlier cases
    W->>DB: reserve worst-case cost
    W->>M: report as data, JSON schema
    M-->>W: category, quote, confidence
    W->>DB: settle cost, record call
    W->>W: check quote, apply rules and policy
    W->>DB: flags, extraction, recommendation, audit, finish job (only if lease holds)
```

| Package | Responsibility |
| --- | --- |
| `internal/triage` | Rule flags, quote checking and the recommendation policy; no I/O |
| `internal/extraction` | The extractor interface; the Gemini client, fake, replayer and recordings; budget metering |
| `internal/store` | All SQL: submission, queue, triage results, decisions, audit, budget, migrations |
| `internal/worker` | The pool: claiming, leases, retries, idle wake-up and shutdown |
| `internal/api`, `internal/web` | JSON API and server-rendered pages |
| `internal/auth`, `internal/ratelimit` | Sessions and passwords; client keys and limits |
| `internal/demo` | Samples, demo limits and preset reasons |
| `cmd/claimflow`, `cmd/evals` | The service and operator commands; the eval runner |

## 6. Tech stack

Go 1.26 with the standard library's HTTP server and `html/template`; pgx 5 and goose 3; PostgreSQL 17 locally and 18 on Neon; HTMX 2, vendored; Gemini `gemini-3.5-flash-lite` over plain HTTP; Docker and Docker Compose; GitHub Actions; Render and Neon.

## 7. Data model

| Table | Holds |
| --- | --- |
| `carriers`, `bookings` | Seeded carriers; bookings with agreed rate and promised and actual delivery dates |
| `cases` | One carrier invoice under review: status, recommendation and reason, whether rules ran, decision, reviewer and reason |
| `jobs` | The triage queue: state, attempts, run time, lease token and expiry |
| `idempotency_keys` | Key, content hash and case |
| `rule_flags`, `extractions` | Triage evidence per case; an extraction also says where it came from when no live model gave it |
| `llm_calls`, `llm_budget_days` | Every model call, and spending per UTC day |
| `audit_events` | Append-only history of every status change |
| `reviewers`, `sessions` | Accounts with password hashes; sessions by token hash |
| `sample_runs` | Demo runs, for the daily limit |

Check constraints keep a case consistent: a recommendation exists exactly once triaged, a final status needs a reviewer, and a decision that does not follow an approve or dispute recommendation needs a reason. A case's carrier must match its booking's.

## 8. Interfaces

| Method and path | Purpose |
| --- | --- |
| `POST /v1/cases` | Submit an invoice (403 in demo mode) |
| `GET /v1/cases`, `GET /v1/cases/{id}` | Recent cases; one case with its evidence and audit history |
| `POST /v1/cases/{id}/decision` | Approve or dispute (login required) |
| `POST /v1/login`, `POST /v1/logout` | Sessions |
| `GET /v1/samples`, `POST /v1/samples/{id}` | Demo samples |
| `GET /v1/whoami` | The caller's limit key and address headers |
| `GET /healthz` | Health, without touching the database |

Errors are one JSON shape, `{"error": "...", "fields": {...}}`: 400 malformed, 401 not logged in, 403 refused by demo mode or cross-site protection, 404 unknown case or sample, 409 already decided or not triaged, 413 too large, 422 invalid with the fields named, 429 a limit with `Retry-After`, 500 with no internal detail.

## 9. External dependencies

| Dependency | Use | When unavailable |
| --- | --- | --- |
| Gemini API | Reading reports, when `EXTRACTOR=gemini` | Retried, then the case reaches a reviewer with the reason |
| Neon PostgreSQL | All data and the queue | The service cannot work; queued jobs wait safely |
| Render, behind Cloudflare | Hosting the demo | The demo is down; nothing is lost |

## 10. Configuration

[.env.example](../.env.example) lists every setting. The important ones:

| Setting | Default | Meaning |
| --- | --- | --- |
| `DATABASE_URL` | required | The restricted `claimflow_app` account |
| `OWNER_DATABASE_URL` | operator commands only | The owner account; never given to the service |
| `TRIAGE_WORKERS`, `TRIAGE_LEASE`, `TRIAGE_MAX_ATTEMPTS`, `TRIAGE_RETRY_DELAY` | 4, 1m, 5, 5s | The worker pool |
| `SHUTDOWN_TIMEOUT` | 20s | Below Render's 30-second shutdown delay |
| `OVERCHARGE_TOLERANCE_BPS` | 200 | 2% |
| `REPORT_MAX_CHARS` | 2000 | Longest exception report |
| `EXTRACTOR`, `GEMINI_MODEL`, `LLM_TIMEOUT`, `LLM_DAILY_BUDGET_CENTS` | fake, gemini-3.5-flash-lite, 15s, 50 | Model calls; the timeout must be at most half the lease |
| `DEMO_MODE`, `DEMO_SAMPLES_PER_HOUR`, `DEMO_SAMPLES_PER_DAY` | false, 10, 200 | The public demo |
| `DEMO_REVIEWER_USERNAME`, `DEMO_REVIEWER_PASSWORD` | none | The published demo account |
| `CLIENT_IP_HEADER` | none | `CF-Connecting-IP` on Render |

## 11. Deployment and operations

- **Render** runs the Docker image on the free plan in Singapore, with the settings in [render.yaml](../render.yaml): health check `/healthz`, port 10000, demo mode on, so reports are read from recorded answers and no model is called, `CLIENT_IP_HEADER=CF-Connecting-IP`, and a 30-second shutdown delay.
- **Neon** runs PostgreSQL 18 in Singapore with two branches, `staging` and `production`. Migrations and seeding run from the operator's machine with the owner connection, on staging first, and before the push that needs them.
- The [deployment wizard](../scripts/deploy-wizard.sh) walks through a fresh setup and keeps secrets in `~/.config/claimflow/deploy.env`.
- Checked live on 2026-12-22: samples, demo login and a decision; custom submissions refused; the service and the database sleep when idle and wake on the next visit; a forged visitor address does not change the client key.

## 12. Testing and verification

- **48 test functions with no dependencies**, including the triage policy against every combination of evidence.
- **120 against a real PostgreSQL**, each in its own migrated database, mostly through the HTTP API with the model replaced by a local Gemini stub. They cover idempotency under concurrency, duplicate ordering, lease recovery and late results, retries and shutdown, every model failure, the budget, decisions under concurrency, login limits, cross-site refusal, the demo, and that the audit log refuses changes even from the owner.
- **The eval**, replayed in CI from recordings of the real model, with a 92% minimum for category accuracy.
- GitHub Actions runs formatting, vet, the build, both suites under `-race`, the eval replay and a boot of the shipped image. The pages were checked in Chromium at desktop and phone width.

## 13. Constraints, assumptions and open issues

- The eval has 25 synthetic cases; a perfect first score means the set should grow harder before it can rank models.
- The model's confidence is nearly always 0.95 or 1.0, so the 0.7 threshold rarely matters; the quote check carries the weight.
- The hourly sample limit is counted in memory, so it resets on every restart and, because the free host sleeps after 15 idle minutes, is per wake-up on a quiet site. A run refused by the daily limit still uses an hourly slot.
- While two deploys overlap, a job queued by one process can wait for the next submission or restart.
- Free hosting adds a cold start of about a minute after idle periods.

## 14. Traceability

Tickets 01 to 11 were planned in a local spec that is not published.

| Requirement | Ticket |
| --- | --- |
| FR-01, FR-02, FR-03 | 01, 03 |
| FR-04, FR-05, FR-08 | 02 |
| FR-06, FR-07 | 05 |
| FR-09, FR-10, FR-11 | 04 |
| FR-12, FR-13, FR-14 | 06 |
| FR-15, FR-16, FR-17 | 07 |
| FR-18 | 09 |
| FR-19, FR-20, FR-21 | 10 |
| Evals | 08 |
| Deployment | 11 |
