# 01: Triage a clean invoice from start to finish

**What to build:** A shipper's system submits a carrier invoice against a booking and is acknowledged immediately with a case ID. A background worker triages it, and reading the case shows an approve recommendation with its reason and the audit history. This is the thinnest path through the whole system; later tickets widen it.

**Blocked by:** None (can start immediately)

**Status:** ready-for-agent

- [ ] Submitting an invoice for a seeded booking returns 202 with a case ID, without waiting for triage
- [ ] The case, its job and its first audit event are saved together or not at all
- [ ] A worker in the same process triages the case without anyone asking it to
- [ ] Workers claim jobs under a lease, run with bounded concurrency, and never claim the same job twice at once
- [ ] Reading the case shows its status, invoice, booking, recommendation, reason and audit history
- [ ] Recent cases can be listed
- [ ] The audit history shows each status change with its actor and time
- [ ] A case with no exception report is recommended for approval
- [ ] A case with an exception report is recommended for manual review until extraction exists, never approval
- [ ] An unknown booking returns 422
- [ ] A test harness runs the real service and workers over HTTP against real PostgreSQL, for later tickets to reuse
