# 03: Make submission safe to retry

**What to build:** A shipper's system can resend a submission after a timeout and get its original case back instead of creating another. Bad requests are refused with clear explanations.

**Blocked by:** 01

**Status:** ready-for-agent

- [ ] Submission without an `Idempotency-Key` is refused
- [ ] The same key and content returns 202 with the original case
- [ ] The same key with different content returns 422 and creates nothing
- [ ] Fifty simultaneous submissions with one key create exactly one case, one job and one submission audit event
- [ ] Two different keys for the same invoice create two cases, so a duplicate invoice is still recorded as a case
- [ ] A submission that fails validation does not use up its key
- [ ] Missing fields, non-positive or unreasonably large amounts, and currencies other than USD are refused
- [ ] Exception reports over the configured length (2,000 characters by default) are refused
- [ ] All validation problems are reported in one response
- [ ] Oversized and malformed bodies are refused without exposing internal details
