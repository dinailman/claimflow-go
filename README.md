# ClaimFlow

A Go service that helps a shipper decide whether to pay or dispute carrier invoices. It uses an LLM without trusting it: fixed rules check the numbers, the LLM only reads free text, and a person makes every decision.

**Status: in progress.** An invoice can be submitted and triaged in the background, with duplicates, overcharges and delivery problems flagged. Exception reports are read by a fake extractor that only matches keywords; it stands in for the LLM and says nothing about its quality. A reviewer can log in and make the final decision. The LLM does not exist yet.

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
