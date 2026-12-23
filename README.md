# ClaimFlow

A Go service that helps a shipper decide whether to pay or dispute a carrier's invoice. It uses an LLM without trusting it: fixed rules check the numbers, the LLM only reads the free-text exception report, a fixed policy turns the evidence into a recommendation, and a person makes every decision.

**Live demo: https://claimflow-go.onrender.com**. Run a sample from the landing page, then log in to decide it as `demo` / `walnut-walnut-cobalt-85` (published on purpose: it can decide cases and nothing else). The first visit after a quiet period takes about a minute while the free host wakes up.

![A triaged case: the recommendation beside the decision, the invoice against its booking, the exception report with the quoted clause marked, and the extraction labelled as a recorded model answer](docs/images/case.png)

- [What it does](#what-it-does) · [Architecture](#architecture) · [Evals](#evals) · [Trade-offs](#trade-offs) · [Run locally](#run-locally) · [The public demo](#the-public-demo) · [Deploy](#deploy) · [Tests](#tests)
- [Glossary](GLOSSARY.md) · [Architecture decisions](docs/adr) · [Technical requirements](docs/TRD.md) · [Eval results](evals/results.md)

All carriers, bookings and invoices are synthetic.

## What it does

A carrier invoice arrives for a booking, sometimes with an exception report: "two pallets arrived crushed", "the truck was three days late". ClaimFlow answers 202 at once and triages the invoice in the background:

1. **Rule flags**, from known data only: an exact duplicate (same carrier and invoice number), a suspected duplicate (another invoice for an already invoiced booking), an overcharge above 2% of the agreed rate, a late delivery, or a delivery that was never recorded.
2. **Extraction**: if there is an exception report, Gemini reads it and returns only a dispute category, the exact words that show it, and a confidence. Go code then checks that the quote really appears in the report, whole words only.
3. **Recommendation**: a fixed, tested policy combines the flags and the extraction into approve, dispute or manual review. Approval needs a clean invoice and no report. A failed, unverified or unsure extraction goes to manual review, and so does conflicting evidence, such as a report of lateness when the booking says the delivery was on time.
4. **Decision**: a logged-in reviewer approves or disputes. The decision is final. Going against an approve or dispute recommendation, or deciding a manual review case, needs a reason.

Every step lands in an audit history that the service's database account cannot change or delete. If the model times out, refuses or answers nonsense, the case still reaches a reviewer, with the reason.

## Architecture

```mermaid
flowchart LR
    client["Client or browser"] -->|"POST /v1/cases<br/>Idempotency-Key"| api
    subgraph render["Render: one Go process"]
        api["HTTP API and pages"]
        pool["Worker pool"]
    end
    subgraph neon["Neon PostgreSQL"]
        cases[("cases, bookings")]
        jobs[("jobs: the queue")]
        audit[("audit_events<br/>append-only")]
    end
    api -->|"one transaction:<br/>case + job + audit"| cases
    api --> jobs
    pool -->|"SKIP LOCKED<br/>and a lease"| jobs
    pool -->|"report only, no tools"| model["Gemini, or recorded<br/>answers in the demo"]
    pool -->|"flags, extraction, recommendation<br/>saved only while the lease holds"| cases
    pool --> audit
    reviewer["Reviewer"] -->|"decision"| api
```

- **PostgreSQL is the queue** ([ADR 0001](docs/adr/0001-postgres-as-the-queue.md)). A case and its job commit together, so neither exists without the other. Workers claim jobs with `FOR UPDATE SKIP LOCKED` under a lease; a worker that lost its lease cannot save its result, and an expired lease is picked up by another worker.
- **The LLM extracts, policy recommends, a human decides** ([ADR 0002](docs/adr/0002-llm-extracts-policy-recommends-human-decides.md)). Text inside a report can mislead an extraction but cannot pay or dispute an invoice.
- **Workers run inside the web process** ([ADR 0003](docs/adr/0003-workers-inside-the-web-process.md)), because the demo runs on one free service. Idle workers send no queries, so the database can sleep too.
- **Two database accounts.** The service runs as `claimflow_app`, which may read and add rows but not change the schema or touch audit history. Migrations, seeding and creating reviewers use the owner account, from an operator's machine; the server never has it.
- **Duplicate ordering is exact.** Submission locks the carrier, so of two invoices that arrive at the same moment, only the later is flagged.
- **Every model call is budgeted.** Its worst-case cost is set aside from a daily limit before the call and corrected to the real cost after it, so simultaneous calls cannot overspend together.

## Evals

How well does the model read exception reports? The test set is [25 labelled reports](evals/scored.json), five per dispute category, written like notes from drivers, dock staff and claims clerks: typos, shorthand, irrelevant detail, two problems in one report, negation ("no damage"), four attempts to steer the model with hidden instructions, and one report in Spanish. Each case also has the invoice and booking facts that lead to its expected recommendation, and a reason for its labels. The labels were written and committed before any model saw the cases.

First live run, **gemini-3.5-flash-lite on 2026-12-18** ([full results](evals/results.md)):

| Measure | Result |
|---|---|
| Valid output | 25 of 25 |
| Category right | 25 of 25 |
| Quote verified: it occurs in the report | 25 of 25 |
| Quote right: verified, and it shows the problem | 25 of 25 |
| Recommendation right | 25 of 25 |
| Fell back to manual review | 1 of 25: the deliberately vague report, at confidence 0.5 |
| Latency, p50 / p95 | 1.9 s / 5.7 s |
| Estimated cost per case | $0.0002 at list price |

How to read it:

- **25 synthetic cases are a small sample.** One case moves a percentage by 4 points. A perfect score here says the test is not yet hard enough to find this model's limits, not that the model is always right.
- **The model's confidence says little.** It was 0.95 or 1.0 for 24 of 25 answers. The safeguards that matter are the quote check and the human decision.
- **A quote is judged by meaning:** it must be in the report and contain one of the phrases listed for the case, in at most 35 words.

```bash
read -rs GEMINI_API_KEY && export GEMINI_API_KEY
make evals-live      # asks the real model; about 3 minutes, prints its worst-case cost first
make evals-replay    # scores the saved responses; no key, no cost
```

Every response is saved in `evals/recordings`, good or bad. CI replays them through the same decoding, checking and policy code as the service, and fails if a recording is missing or was made with another model, prompt, schema or report, if any case fails to reach a reviewer, if an unverified quote leads to a dispute, or if category accuracy falls below 92%. To tune the prompt, use the [10 practice cases](evals/practice.json) (`go run ./cmd/evals live -practice`), never the scored ones.

## Trade-offs

- **Workers share the web process.** One free service runs both, so triage pauses while Render sleeps and resumes on the next visit; queued work is safe in PostgreSQL. The API and workers cannot scale separately. While two deploys overlap, a case can wait for the next submission or restart, because a process only knows about the jobs it has seen. Splitting them would add an entry point and a cross-process wake-up such as `LISTEN/NOTIFY`; the queue would not change.
- **The demo replays recorded answers.** Visitors never cause a live model call: it keeps the demo free, and Google's free tier may not be used to serve visitors in the EEA, UK or Switzerland. Every replayed answer is labelled with its model and date, and the service refuses to start if a recording no longer matches the prompt, schema or model.
- **A model call can repeat after a crash.** If the process dies during a call, the lease expires and another worker asks again. The result is applied once, because saving checks the lease, but the provider may bill twice; the budget counts both.
- **The audit log is append-only, not tamper-proof.** The service account has no right to change it, and a trigger refuses updates and deletes for every role, the owner included. The owner could still drop the trigger. Tamper evidence would need hash chaining or an external log.
- **PostgreSQL, not Kafka.** Hundreds of cases a day do not justify a broker, and one database gives the case and its job one transaction. Past one database's throughput, an outbox feeding a broker would be the next step.
- **The quote check proves presence, not relevance.** A verified quote is in the report; whether it supports the category is for the eval to measure and the reviewer to judge.
- **The hourly limit lives in memory.** It resets whenever the service restarts, and the free host sleeps after 15 idle minutes, so on a quiet site a visitor's 10 samples are per wake-up rather than per hour. The daily total is counted in the database and survives both. The hourly limit is checked first, so a run refused by the daily limit still uses one of the visitor's hourly runs.

## Run locally

Needs Docker.

```bash
make up                # http://localhost:8090
make test              # no database, network or API key needed
make test-integration  # starts PostgreSQL in Docker
```

PostgreSQL is published on port 15440; if that is taken, set another, for example `POSTGRES_PORT=15441` in `.env`. [.env.example](.env.example) lists every setting, and `make up` passes each one on from the environment or `.env`.

Submit an invoice, then read the case it creates. Resending with the same `Idempotency-Key` returns the same case; different content under it is refused. Every field except `exception_report` is required, and USD is the only currency accepted.

```bash
curl -i localhost:8090/v1/cases -H 'Idempotency-Key: my-first-submission' \
  -d '{"booking_reference":"BK-1001","invoice_number":"INV-1","invoice_cents":125000,"currency":"USD"}'
curl localhost:8090/v1/cases/<id>
curl localhost:8090/v1/cases      # recent cases
```

Add `"exception_report":"Two pallets arrived crushed."` to see what is read from a report. The same cases can be read at http://localhost:8090; each case page updates by itself while triage runs.

By default reports are read by a fake extractor that matches keywords, needs no key and says nothing about the quality of a model. To use Gemini, set the key in the environment only:

```bash
read -rs GEMINI_API_KEY && export GEMINI_API_KEY
EXTRACTOR=gemini make up
```

Every call is recorded with its attempt, outcome, tokens, latency and estimated cost at list price, even on the free tier. Calls stop for the day at $0.50 (`LLM_DAILY_BUDGET_CENTS`).

Create a reviewer, then log in and decide a case on its page or through the API. Creating reviewers needs the owner connection, so only an operator can:

```bash
read -rs REVIEWER_PASSWORD && export REVIEWER_PASSWORD   # at least 12 characters
docker compose run --rm -e REVIEWER_PASSWORD migrate create-reviewer ana

curl -c cookies.txt localhost:8090/v1/login -d '{"username":"ana","password":"<password>"}'
curl -b cookies.txt localhost:8090/v1/cases/<id>/decision \
  -d '{"decision":"dispute","reason":"Agreed with the carrier by phone"}'
curl -b cookies.txt -X POST localhost:8090/v1/logout
```

## The public demo

With `DEMO_MODE=true` (off by default) the service becomes the public demo:

- The landing page offers six samples: a clean invoice, an exact duplicate, an overcharge, damage, conflicting evidence and an LLM failure. Each run creates a booking of its own and sends its invoice through the normal path, so the result never depends on earlier visitors. The duplicate sample first submits its own earlier invoice.
- Reports are read from the recorded eval answers. The LLM failure is a simulated timeout and says so. No `GEMINI_API_KEY` is needed.
- `POST /v1/cases` answers 403; custom invoices work locally. Samples are `GET /v1/samples` and `POST /v1/samples/{id}`.
- A visitor may run 10 samples an hour (`DEMO_SAMPLES_PER_HOUR`) and all visitors together 200 a UTC day (`DEMO_SAMPLES_PER_DAY`).
- A decision gives one of five fixed reasons, on the page and in the API, so nobody can put their own text on a public page.
- The login page shows the account named by `DEMO_REVIEWER_USERNAME` and `DEMO_REVIEWER_PASSWORD`. An operator creates it with the same values.

**Which visitor address to trust.** The limits count visitors by the address in `CLIENT_IP_HEADER`. `GET /v1/whoami` shows the caller the key the limits use and the address headers their own request arrived with. On the live site, checked on 2026-12-22:

| Header | Trustworthy? |
|---|---|
| `CF-Connecting-IP` | **Yes.** Cloudflare sets it to the visitor's address and refuses requests that send their own (error 1000). |
| `True-Client-IP` | Yes: a forged value was overwritten. |
| `X-Forwarded-For` | **No.** A forged value arrives first in the list, before the real address. |
| `X-Envoy-External-Address` | No: a forged value passes straight through. |

So the live site sets `CLIENT_IP_HEADER=CF-Connecting-IP`. Without a usable header, every request counts as the proxy, which is stricter, never looser.

To try demo mode locally:

```bash
export DEMO_REVIEWER_PASSWORD='a published password'
DEMO_MODE=true DEMO_REVIEWER_USERNAME=demo make up
docker compose run --rm -e REVIEWER_PASSWORD="$DEMO_REVIEWER_PASSWORD" migrate create-reviewer demo
```

## Deploy

The demo runs on Render (the Go service, from [render.yaml](render.yaml)) with PostgreSQL on Neon, both in Singapore. The database has two branches: `staging`, where every migration runs first, and `production`, which the live site uses.

To set it up from scratch, run the wizard in your own terminal:

```bash
bash scripts/deploy-wizard.sh
```

It walks through the Neon project, the restricted `claimflow_app` account, migrations and seed data, your reviewer account, the push of `main` to GitHub, the Render service and the public demo account, then runs a sample on the live site. Secrets are kept in `~/.config/claimflow/deploy.env`, never in the repository.

Things learned while deploying:

- **Run migrations before pushing.** Render deploys a push to `main` at once, and new code may need the new tables. Adding tables or nullable columns does not disturb the running version.
- **A service created by hand in Render does not read `render.yaml`.** Its settings are entered in the dashboard; check them after each change, because a missing `DEMO_MODE` silently means demo mode is off.
- **Let the pool close idle connections.** The app's connection string carries `pool_max_conn_idle_time=1m`, so Neon can scale to zero. An open Neon console tab can keep it awake too.
- **Create the demo account once,** with the owner connection from your machine:

```bash
export OWNER_DATABASE_URL='<the Neon owner connection string>'
REVIEWER_PASSWORD='<the value of DEMO_REVIEWER_PASSWORD>' go run ./cmd/claimflow create-reviewer demo
```

## Tests

168 test functions, most with subtests, all run under `-race`:

- **48 need nothing:** no database, network or key. They include the triage policy, tried against every combination of evidence to prove that approval needs clean evidence, that an unverified quote never supports a dispute, and that an exact duplicate is always disputed.
- **120 run against a real PostgreSQL**, each in its own migrated database. Most go through the HTTP API with only the model replaced by a local stub that speaks Gemini's protocol; the schema tests talk to the database directly, as both accounts. Among them: fifty simultaneous submissions with one key create one case; simultaneous invoices flag only the later one; an expired lease is recovered and the old worker's result rejected; two simultaneous decisions give one success and one 409; the audit log refuses updates and deletes even for the owner; and every kind of model failure still reaches a reviewer.

GitHub Actions runs formatting, vet, the build, both suites, the eval replay, and a boot of the shipped Docker image. The review pages were also checked in a real Chromium at desktop and phone width.
