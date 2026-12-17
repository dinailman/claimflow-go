# ClaimFlow

A Go service that helps a shipper decide whether to pay or dispute carrier invoices. It uses an LLM without trusting it: fixed rules check the numbers, the LLM only reads free text, and a person makes every decision.

**Status: in progress.** An invoice can be submitted and triaged in the background, with duplicates, overcharges and delivery problems flagged. The LLM and reviewer decisions do not exist yet.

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
curl -i localhost:8090/api/cases -H 'Idempotency-Key: my-first-submission' \
  -d '{"booking_reference":"BK-1001","invoice_number":"INV-1","invoice_cents":125000}'
curl localhost:8090/api/cases/<id>
curl localhost:8090/api/cases      # recent cases
```

All carriers, bookings and invoices are synthetic.
