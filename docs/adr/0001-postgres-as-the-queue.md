# Use PostgreSQL as the job queue

Triage runs asynchronously, so submitted cases need a queue. We keep jobs in a PostgreSQL table, claimed with `FOR UPDATE SKIP LOCKED` and a lease, instead of adding Kafka or Redis. A case and its job then commit in one transaction, so neither can exist without the other, and there is no extra service to host.

## Considered Options

- **Kafka**: needs an outbox to publish safely and another service to host, for a volume of hundreds of cases a day.
- **Redis**: can drift from PostgreSQL when the database commits but the push fails.

## Consequences

- Throughput is bounded by one database. If triage outgrew it, an outbox feeding a broker would be the next step.
- A worker that dies mid-job leaves an expired lease, so another worker repeats the job. Results are applied only if the lease still matches.
