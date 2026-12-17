# ClaimFlow

A Go service that helps a shipper decide whether to pay or dispute carrier invoices. It uses an LLM without trusting it: fixed rules check the numbers, the LLM only reads free text, and a person makes every decision.

**Status: in progress.** The database schema, migrations and service skeleton exist. Triage does not yet.

- [Glossary](GLOSSARY.md)
- [Architecture decisions](docs/adr)

## Run locally

Needs Docker.

```bash
make up                # http://localhost:8090/healthz
make test              # no database, network or API key needed
make test-integration  # starts PostgreSQL in Docker
```

All carriers, bookings and invoices are synthetic.
