# 06: Read exception reports with Gemini

**What to build:** Exception reports are read by Gemini. Each call's tokens, estimated cost, latency and outcome are recorded, spending is limited per day, and every kind of failure still brings the case to a reviewer with a reason.

**Blocked by:** 04, 05

**Status:** ready-for-agent

- [ ] Configuration chooses the extractor and model, defaulting to Gemini 3.5 Flash-Lite when Gemini is selected
- [ ] The service still runs without an API key when the fake extractor is selected, and refuses to start if Gemini is selected without one
- [ ] Gemini's official documentation is checked for the current request format before the client is written
- [ ] Output is constrained by a JSON schema and validated again in Go
- [ ] The report is sent as data, and the model has no tools
- [ ] Timeouts, rate limits and server errors are retried; invalid output, refusals and an exhausted budget are not
- [ ] Tests use a local stub server to cover a timeout, 429, 500, malformed output, truncated output, refusal and invented quote; each case reaches the reviewer with the right reason
- [ ] Every call records its attempt, model, tokens, estimated cost, latency and outcome, including failed calls
- [ ] Cost is labelled as an estimate at list price
- [ ] Budget is reserved before each call, so simultaneous workers cannot exceed the daily limit ($0.50 by default)
- [ ] The API key and raw provider errors never appear in logs, responses or audit history
- [ ] Tests never reach the real API
