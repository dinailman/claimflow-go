# ClaimFlow MVP: triage carrier invoices and let a reviewer decide

Status: ready-for-agent

Already built: the database schema, the restricted database role, seed data, the service skeleton and the CI workflow. This spec covers everything after that.

## Problem Statement

A shipper receives carrier invoices that may be wrong. A carrier can bill the same booking twice, charge more than the agreed rate, or bill for a late or damaged delivery. The numbers are easy to check, but the story of what went wrong is in free-text exception reports that someone has to read. Reviewers spend time gathering evidence instead of deciding, and it is hard to show later why an invoice was paid.

An LLM can read those reports, but it can also misread them, invent quotes, follow instructions hidden in the text, or be unavailable. A shipper cannot let it decide what gets paid.

## Solution

A shipper submits a carrier invoice with an optional exception report and gets an immediate acknowledgement. In the background, ClaimFlow compares the invoice with its booking and raises rule flags. If there is an exception report, an LLM extracts the dispute category, a quoted clause and a confidence. A fixed policy turns that evidence into a recommendation: approve, dispute or manual review.

A reviewer sees all the evidence on one page and makes the final decision. Every step is kept in an append-only audit history. If the LLM fails, the case still reaches the reviewer. An eval harness publishes how well the LLM reads reports.

## User Stories

### Submitting

1. As a shipper's system, I want to submit a carrier invoice against a booking reference, so that it is checked before anyone pays it.
2. As a shipper's system, I want to attach an exception report, so that delivery problems count as evidence.
3. As a shipper's system, I want to submit without an exception report, so that ordinary invoices are handled too.
4. As a shipper's system, I want an immediate acknowledgement with a case ID, so that I do not wait for triage.
5. As a shipper's system, I want to retry with the same idempotency key and get the original case back, so that a network timeout does not create a second case.
6. As a shipper's system, I want an error when I reuse a key for different content, so that a client bug is not hidden.
7. As a shipper's system, I want an error for an unknown booking, so that I can correct the reference.
8. As a shipper's system, I want every validation problem reported clearly, so that I can fix the request in one go.
9. As a shipper's system, I want non-USD invoices refused, so that amounts are never compared across currencies.

### Rule flags

10. As a reviewer, I want an exact duplicate flagged, so that the same invoice is not paid twice.
11. As a reviewer, I want a second invoice number for an already invoiced booking flagged as a suspected duplicate, so that I can tell a double bill from an extra charge.
12. As a reviewer, I want duplicate flags to link to the earlier case, so that I can compare them.
13. As a reviewer, I want only the later of two invoices flagged, even when both arrive together, so that the original is not disputed by mistake.
14. As a reviewer, I want an overcharge above 2% flagged with the agreed and billed amounts, so that I can see the difference.
15. As a reviewer, I want small differences and undercharges left unflagged, so that rounding does not waste my time.
16. As a reviewer, I want a late delivery flagged with both dates, so that I can dispute it.
17. As a reviewer, I want unconfirmed delivery flagged, so that I do not pay for freight that may not have arrived.

### Extraction

18. As a reviewer, I want the dispute category extracted from the report, so that I do not classify every report by hand.
19. As a reviewer, I want the quoted clause shown, so that I can check the extraction against the carrier's or receiver's own words.
20. As a reviewer, I want to see whether the quoted clause was found in the report, so that I am never misled by an invented quote.
21. As a reviewer, I want the model's confidence shown, so that I know when it was unsure.
22. As a reviewer, I want instructions hidden in a report to have no power to decide the case, so that a carrier cannot talk its way to payment.
23. As a reviewer, I want cases to reach me with a stated reason when extraction fails, so that an LLM outage does not block invoices.

### Recommendation

24. As a reviewer, I want one recommendation with its reason, so that I know where to start.
25. As a reviewer, I want conflicting evidence sent to manual review, so that the system does not guess which source is right.
26. As a reviewer, I want weak or unverified extractions sent to manual review, so that bad readings do not drive disputes.
27. As a reviewer, I want approval recommended only when there are no flags and no exception report, so that "approve" means the invoice is clean.

### Deciding

28. As a reviewer, I want to log in before deciding, so that decisions are tied to an account.
29. As a reviewer, I want to approve or dispute a triaged case, so that the shipper knows what to do.
30. As a reviewer, I want to follow a clear recommendation without typing a reason, so that simple cases are quick.
31. As a reviewer, I want to be asked for a reason when I override a recommendation or decide a manual review case, so that unusual decisions are explained.
32. As a reviewer, I want to be told if someone already decided the case, so that two people cannot record different outcomes.
33. As a reviewer, I want a decision to be final, so that the record can be relied on.
34. As a reviewer, I want to be prevented from deciding before triage finishes, so that I always see the evidence.
35. As a reviewer, I want to log out, so that nobody else decides in my name.

### Audit

36. As an auditor, I want every status change recorded with its actor and time, so that I can reconstruct what happened.
37. As an auditor, I want the recommendation kept beside the decision, so that I can find overrides.
38. As an auditor, I want audit history that the service cannot edit or delete, so that I can trust it.

### Running it

39. As an operator, I want unfinished triage to resume after a crash or sleep, so that no case is lost.
40. As an operator, I want a worker that lost its lease to have its result rejected, so that a case is triaged once.
41. As an operator, I want temporary LLM errors retried with increasing delays, so that short outages do not cause manual work.
42. As an operator, I want tokens, estimated cost, latency and outcome recorded for every LLM call, so that I can explain spend and slowness.
43. As an operator, I want a daily LLM spend limit, so that a bug cannot run up a bill.
44. As an operator, I want workers to stay quiet when there is nothing to do, so that free hosting can suspend.
45. As an operator, I want shutdown to finish or safely release current work, so that deployments lose nothing.

### Evaluating

46. As a developer, I want to run 25 labelled cases against the real model with one command, so that I can measure extraction quality.
47. As a developer, I want a report of accuracy, fallback rate, latency and cost, so that I can compare prompts with evidence.
48. As a developer, I want each miss listed with expected and actual values, so that I know what to improve.
49. As a developer, I want recorded responses replayed in CI, so that regressions are caught free of charge and without a key.
50. As a developer, I want CI to fail when recordings no longer match the prompt, schema or model, so that a stale score is never presented as current.
51. As a developer, I want separate practice cases for prompt tuning, so that the score is not fitted to the test.
52. As a developer, I want the eval to slow down at rate limits, so that limits do not distort the score.
53. As a developer, I want the whole service to run locally without an API key, so that anyone can try it.

### Hiring manager visiting the demo

54. As a hiring manager, I want to run a sample case with one click, so that I understand the project in two minutes.
55. As a hiring manager, I want samples for a clean invoice, duplicate, overcharge, damage, conflicting evidence and LLM failure, so that I see the interesting paths.
56. As a hiring manager, I want a sample to give the same result each time, so that earlier visitors do not affect mine.
57. As a hiring manager, I want to watch the status change without refreshing, so that the background work is visible.
58. As a hiring manager, I want flags, extraction, recommendation, audit history and LLM cost on one page, so that I can follow the reasoning.
59. As a hiring manager, I want a ready-to-use demo login, so that I can make a decision myself.
60. As a hiring manager, I want recorded LLM responses labelled as recorded, so that I am not misled.
61. As a hiring manager, I want the real eval results, including misses, so that I can judge the claims.
62. As a hiring manager, I want a note about the slow first load, so that I do not think the demo is broken.

## Implementation Decisions

### Modules

- **Triage**: pure logic with no I/O. Holds the rules, quote verification and recommendation policy.
- **Extraction**: one small interface with three implementations: Gemini, recorded replay, and a deterministic fake.
- **Store**: all SQL, including submission, the queue, audit events and the daily budget.
- **Worker**: a bounded pool that claims jobs, runs triage and handles retries and shutdown.
- **HTTP API**: submission, reading, samples, decisions, login and limits.
- **Web**: server-rendered pages with HTMX, embedded in the same binary.
- **Eval runner**: a separate command with live and replay modes.

### Lifecycle

- A case moves `pending_triage → triaging → awaiting_decision → approved` or `disputed`. Final statuses never change.
- Submission locks the carrier, then saves the case, job, idempotency record and audit event in one transaction. Locking gives concurrent invoices a definite order.
- Workers claim jobs with `SKIP LOCKED` and a lease token (ADR 0001). LLM calls happen outside any transaction.
- Triage results commit together, only if the lease token still matches. A crash during an LLM call can repeat the call, but the result is applied once.
- Workers run in the web process and do not poll while idle (ADR 0003).

### Rules

- Invoice numbers are compared ignoring case and surrounding spaces.
- An exact duplicate replaces the suspected duplicate flag rather than adding to it.
- Overcharge means more than 2% above the agreed rate, configurable, calculated in whole cents.
- Late means delivered after the promised date. Delivery on that date is on time.

### Recommendation policy, first match wins

| Evidence | Recommendation |
|---|---|
| Exact duplicate | Dispute |
| Extraction failed, confidence below 0.7, or quoted clause not in the report | Manual review |
| Suspected duplicate, unconfirmed delivery, or category `other` | Manual review |
| Report says late but the booking says on time | Manual review |
| Overcharge or late delivery flag; or category damage, shortage, late delivery or unauthorized charge | Dispute |
| No flags and no exception report | Approve |

Anything unexpected becomes manual review, never approve.

### LLM

- The LLM extracts; it never recommends or decides (ADR 0002).
- The provider is Gemini 3.5 Flash-Lite, with the model name in configuration. It replaces 3.1 Flash-Lite, which Google lists for shutdown on 2027-05-07.
- Output is constrained by a JSON schema and validated again in Go: category, confidence range and quoted clause.
- The quoted clause must match whole words in the report, ignoring case and spacing.
- Timeouts, rate limits and server errors are retried. Invalid output and an exhausted budget are not.
- Cost is an estimate at list price, even on the free tier, and is labelled that way.
- Exception reports are sent as data, and the model has no tools.

### API

- Submission requires an `Idempotency-Key` and returns 202. The same key and content returns the original case; different content returns 422.
- An unknown booking or invalid content returns 422.
- Deciding requires login. It returns 409 if the case is already decided or not yet triaged, and 422 if a required reason is missing.
- The health check does not touch the database.

### Demo

- The public demo accepts samples only and uses recorded responses, so visitors never cause a live LLM call. This keeps it free, and avoids Google's rule that apps available to users in the EEA, UK or Switzerland need the paid tier. Custom submissions are refused there but work locally.
- Each sample run creates its own booking, and the duplicate sample creates its own earlier invoice.
- Limits are configurable: 2,000 characters per report, 10 submissions per hour per visitor, 200 submissions per day, and $0.50 estimated LLM spend per day.
- Demo cases are kept, not cleaned up.
- The published demo account can only decide cases. Passwords and session tokens are stored hashed, login attempts are limited, and cross-site requests are refused.
- Hosting is Render for the service and Neon for PostgreSQL. The owner database login is never given to the running service.

## Testing Decisions

A good test checks what a caller can observe: a response, a case's visible state, an audit history. It does not check which internal function ran or how a query is written, so the code can be reorganised without rewriting tests.

### Seams

1. **The HTTP API (main seam).** Tests run the real service and workers against real PostgreSQL. Only the LLM is replaced, by a local stub server that speaks Gemini's protocol, so our real client is tested too. This covers:
   - 50 simultaneous submissions with one key creating one case
   - simultaneous invoices for one booking flagging only the later ones
   - recovery of an expired lease, and rejection of the old worker's result
   - two simultaneous decisions giving one success and one 409
   - timeout, 429, 500, malformed output, invented quote and exhausted budget all reaching the reviewer
   - login, limits, samples and refusal of custom submissions in demo mode
2. **The triage policy.** Fast table tests with no I/O, because there are too many evidence combinations to run through HTTP. One test tries every combination and checks that an unverified quote never supports a dispute, and that approval needs no flags and no report.

The eval replay runs through the same extraction and policy code. It measures the model, so it is not a third seam.

### Eval pass criteria

- Must be 100%: every case reaches a reviewer, and no unverified quote leads to a dispute.
- Category accuracy gets a minimum only after the first live run, set slightly below that score.
- Results state that 25 synthetic cases is a small sample.

### Prior art

The existing database integration tests give each test its own migrated PostgreSQL database and fail, rather than skip, when none is available. They already cover append-only audit history and the decision constraints. New tests should use the same helper.

## Out of Scope

- Automatic approval or payment
- Partial payment, and reopening decided cases
- APIs for bookings or delivery events
- More than one category per report
- Currencies other than USD
- Sign-up, user management and several shippers
- Kafka, Redis, and running workers as a separate service
- A second LLM provider, RAG and chat
- Live LLM calls from the public demo

## Further Notes

- **Audience:** hiring managers for mid-to-senior Go backend roles at companies adding LLM features. The pitch is "a Go service that uses an LLM without trusting it, with evals to prove it".
- **Delivery:** small steps, each ending with passing tests and a local commit, with a pause for review. Pushing and deploying need separate approval.
- **Order:** triage policy, submission, workers with the fake extractor, Gemini, evals, review pages, deployment.
- **Needed later:** a Google AI Studio key for the live eval, plus Render and Neon accounts for hosting.
- Free-tier rate limits for this model are not published in Google's docs and must be checked in AI Studio.
