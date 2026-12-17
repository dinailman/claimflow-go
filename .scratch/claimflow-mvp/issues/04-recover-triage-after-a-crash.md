# 04: Recover triage after a crash or sleep

**What to build:** No case is lost when the service crashes, sleeps or is redeployed. Interrupted triage resumes by itself, and each case's result is applied only once.

**Blocked by:** 01

**Status:** ready-for-agent

- [ ] Cases waiting when the service stops are triaged when it starts again
- [ ] A job whose lease expired is picked up by another worker
- [ ] A worker that lost its lease cannot save its result, and the case keeps a single set of results and audit events
- [ ] A failed job is retried with increasing, randomised delays
- [ ] A job that keeps failing sends its case to manual review with a recorded reason, so no case is stuck
- [ ] Shutdown stops claiming work, then finishes current jobs or releases them within a time limit
- [ ] With nothing queued, retrying or leased, workers send no database queries
- [ ] A retry or expired lease is picked up on time without a new submission
