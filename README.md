# ClaimFlow

A Go service that helps a shipper decide whether to pay or dispute carrier invoices. It uses an LLM without trusting it: fixed rules check the numbers, the LLM only reads free text, and a person makes every decision.

**Status: in progress.** An invoice can be submitted and triaged in the background, with duplicates, overcharges and delivery problems flagged. Exception reports are read by Gemini, or by default by a fake extractor that only matches keywords, needs no API key and says nothing about the quality of an LLM. A reviewer can log in and make the final decision, and a demo mode lets visitors run recorded samples. The Gemini client is tested against a local stub only; its first real call is still to come, and so are the [eval](#evals) results.

- [Glossary](GLOSSARY.md)
- [Architecture decisions](docs/adr)

## Run locally

Needs Docker.

```bash
make up                # http://localhost:8090/healthz
make test              # no database, network or API key needed
make test-integration  # starts PostgreSQL in Docker
```

PostgreSQL is published on port 15440. If something else already uses it, choose another, for example `POSTGRES_PORT=15441 make up`.

Submit an invoice, then read the case it creates. Resending with the same
`Idempotency-Key` returns the same case; sending different content under it is refused. Every field here is required, and
USD is the only currency accepted.

```bash
curl -i localhost:8090/v1/cases -H 'Idempotency-Key: my-first-submission' \
  -d '{"booking_reference":"BK-1001","invoice_number":"INV-1","invoice_cents":125000,"currency":"USD"}'
curl localhost:8090/v1/cases/<id>
curl localhost:8090/v1/cases      # recent cases
```

Add `"exception_report":"Two pallets arrived crushed."` to see what is read from a report.

The same cases can be read in a browser at http://localhost:8090. Each case page shows the
rule flags, the exception report with the quoted clause marked, the recommendation, the
audit history and the estimated cost of model calls. It updates by itself while triage
runs. A reviewer who logs in on the page can decide the case there.

To have Gemini read the reports instead of the fake extractor, set the key in the environment only:

```bash
read -rs GEMINI_API_KEY && export GEMINI_API_KEY
EXTRACTOR=gemini make up
```

Every call is recorded with its attempt, outcome, tokens, latency and cost. The cost is an estimate at list price, even on the free tier. Before each call its worst case is set aside from a daily budget ($0.50 unless `LLM_DAILY_BUDGET_CENTS` says otherwise), so simultaneous calls cannot exceed it. After a timeout the provider may still bill, so the worst case stays counted. When a report cannot be read, the case goes to a reviewer with the reason. [.env.example](.env.example) lists all settings, including `GEMINI_BASE_URL`, and `make up` passes each one on from the environment or `.env`.

Create a reviewer, then log in and decide the case on its page or with the API below. Only an operator can create reviewers, because it needs the owner connection:

```bash
read -rs REVIEWER_PASSWORD && export REVIEWER_PASSWORD   # at least 12 characters
docker compose run --rm -e REVIEWER_PASSWORD migrate create-reviewer ana

curl -c cookies.txt localhost:8090/v1/login -d '{"username":"ana","password":"<password>"}'
curl -b cookies.txt localhost:8090/v1/cases/<id>/decision \
  -d '{"decision":"dispute","reason":"Agreed with the carrier by phone"}'
curl -b cookies.txt -X POST localhost:8090/v1/logout
```

A reason is required unless the decision follows an approve or dispute recommendation.

## Evals

How well does the model read reports? **This has not been measured yet**: it needs a live run with a key. What exists is the test itself: [25 labelled reports](evals/scored.json), five per dispute category, written like notes from drivers, dock staff and claims clerks. They include hidden instructions, vague and irrelevant text, and one report in Spanish. Each has the invoice and booking facts that lead to its expected recommendation, and a reason for its labels.

```bash
read -rs GEMINI_API_KEY && export GEMINI_API_KEY
make evals-live      # asks the real model; about 3 minutes
make evals-replay    # scores the saved responses; no key, no cost
```

The live run prints its worst-case cost before it starts and slows down at rate limits. After an interruption, run it again: it asks only about cases without a current recording. Every response is saved in `evals/recordings`, good or bad, and the scores with every miss go to `evals/results.md`. To keep the score honest, do not delete a recording because its answer was wrong.

A replay sends the saved responses through the code that the service uses. It fails if one is missing or was made with another model, prompt, schema or report. It also fails if a case does not reach a reviewer, or an unverified quote leads to a dispute. CI replays them once they exist and says so when it has nothing to replay.

A quote counts as right if it is in the report and contains one of the phrases that show the problem, in at most 35 words. So it is judged by meaning, not against one exact string.

To tune the prompt, use the [10 practice cases](evals/practice.json) with `go run ./cmd/evals live -practice`, never the scored ones. Synthetic cases in this number are a small sample: they show what the model gets wrong, not how often it would in real use.

All carriers, bookings and invoices are synthetic.

## The public demo

With `DEMO_MODE=true` (off by default, so nothing above changes) the service becomes the public demo:

- The landing page offers six samples: a clean invoice, an exact duplicate, an overcharge, damage, conflicting evidence and an LLM failure. One click books a shipment of its own and sends an invoice through the normal path, so every run gives the same result whoever came before. The duplicate sample first submits its own earlier invoice.
- Reports are read from the answers the real model gave when the [eval](#evals) was run, labelled "recorded from gemini-3.5-flash-lite on 2026-12-18". The LLM failure is a simulated timeout and says so. Nothing calls a model and no `GEMINI_API_KEY` is needed. A report without a recording is an error, never a guess, and the service refuses to start if a sample's recording no longer matches the prompt, schema or model.
- `POST /v1/cases` answers 403, because custom invoices work locally. Samples are `GET /v1/samples` and `POST /v1/samples/{id}`.
- A visitor may run 10 samples an hour (`DEMO_SAMPLES_PER_HOUR`, counted in memory by the address that `CLIENT_IP_HEADER` allows to be trusted) and all visitors 200 a UTC day (`DEMO_SAMPLES_PER_DAY`, counted in the database, so restarts do not reset it).
- A decision gives one of five fixed reasons, on the page and in the API, instead of free text.
- The login page shows the demo account from `DEMO_REVIEWER_USERNAME` and `DEMO_REVIEWER_PASSWORD`. It is an ordinary reviewer, so it can decide cases and nothing else. The service does not create it: an operator does, with the same values, through the owner connection.

`GET /v1/whoami` returns the key that the limits count for the caller. On the live site, request it with and without a forged `CF-Connecting-IP` and `X-Forwarded-For` header. Only if the forged headers change nothing and the real `CF-Connecting-IP` does change the key, set `CLIENT_IP_HEADER=CF-Connecting-IP`. Until then leave it unset: every visitor then counts as the proxy and they share one hourly limit, which is stricter and never looser.

To try it locally:

```bash
export DEMO_REVIEWER_PASSWORD='a published password'
DEMO_MODE=true DEMO_REVIEWER_USERNAME=demo make up
docker compose run --rm -e REVIEWER_PASSWORD="$DEMO_REVIEWER_PASSWORD" migrate create-reviewer demo
```

## Deploy

The public demo runs on Render (the Go service, from [render.yaml](render.yaml)) with PostgreSQL on Neon, both in Singapore. To set it up from scratch, run the wizard in your own terminal:

```bash
bash scripts/deploy-wizard.sh
```

It walks through creating the Neon project, the restricted `claimflow_app` account, migrations and seed data, the GitHub push and the Render service, then checks the live site. The demo account is created afterwards, by hand: in the Render dashboard set `DEMO_REVIEWER_PASSWORD` (at least 12 characters; the username is `demo` in `render.yaml`), then run once against Neon, from your machine with the owner connection:

```bash
export OWNER_DATABASE_URL='<the Neon owner connection string>'
REVIEWER_PASSWORD='<the same password>' go run ./cmd/claimflow create-reviewer demo
``` Secrets are kept in `~/.config/claimflow/deploy.env`, never in the repository. The running service only ever gets the restricted account; migrations and seeding use the owner connection from your machine.

