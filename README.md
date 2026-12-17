# ClaimFlow

A Go service that helps a shipper decide whether to pay or dispute carrier invoices. It uses an LLM without trusting it: fixed rules check the numbers, the LLM only reads free text, and a person makes every decision.

**Status: in progress.** An invoice can be submitted and triaged in the background, with duplicates, overcharges and delivery problems flagged. Exception reports are read by Gemini, or by default by a fake extractor that only matches keywords, needs no API key and says nothing about the quality of an LLM. A reviewer can log in and make the final decision. The Gemini client is tested against a local stub only; its first real call is still to come.

- [Glossary](GLOSSARY.md)
- [Architecture decisions](docs/adr)

## Run locally

Needs Docker.

```bash
make up                # http://localhost:8090/healthz
make test              # no database, network or API key needed
make test-integration  # starts PostgreSQL in Docker
```

Submit an invoice, then read the case it creates. Resending with the same
`Idempotency-Key` returns the same case; sending different content under it is refused.

```bash
curl -i localhost:8090/v1/cases -H 'Idempotency-Key: my-first-submission' \
  -d '{"booking_reference":"BK-1001","invoice_number":"INV-1","invoice_cents":125000}'
curl localhost:8090/v1/cases/<id>
curl localhost:8090/v1/cases      # recent cases
```

Add `"exception_report":"Two pallets arrived crushed."` to see what is read from a report.

To have Gemini read the reports instead of the fake extractor, set the key in the environment only:

```bash
read -rs GEMINI_API_KEY && export GEMINI_API_KEY
EXTRACTOR=gemini make up
```

Every call is recorded with its attempt, outcome, tokens, latency and cost. The cost is an estimate at list price, even on the free tier. Before each call its worst case is set aside from a daily budget ($0.50 unless `LLM_DAILY_BUDGET_CENTS` says otherwise), so simultaneous calls cannot exceed it. After a timeout the provider may still bill, so the worst case stays counted. When a report cannot be read, the case goes to a reviewer with the reason. [.env.example](.env.example) lists all settings.

Create a reviewer, log in and decide the case. Only an operator can create reviewers, because it needs the owner connection:

```bash
read -rs REVIEWER_PASSWORD && export REVIEWER_PASSWORD   # at least 12 characters
docker compose run --rm -e REVIEWER_PASSWORD migrate create-reviewer ana

curl -c cookies.txt localhost:8090/v1/login -d '{"username":"ana","password":"<password>"}'
curl -b cookies.txt localhost:8090/v1/cases/<id>/decision \
  -d '{"decision":"dispute","reason":"Agreed with the carrier by phone"}'
curl -b cookies.txt -X POST localhost:8090/v1/logout
```

A reason is required unless the decision follows an approve or dispute recommendation.

All carriers, bookings and invoices are synthetic.
