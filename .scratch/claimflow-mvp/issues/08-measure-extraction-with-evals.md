# 08: Measure extraction with 25 eval cases

**What to build:** A developer runs one command to measure how well the real model reads exception reports, and gets a report that includes every miss. CI replays the recorded responses, so it needs no key and costs nothing.

**Blocked by:** 06

**Status:** resolved

**Needs from the user:** a Google AI Studio API key for the live run. Everything else can be built without it.

- [ ] There are 25 labelled synthetic cases, about five per dispute category, including hidden instructions, vague text and irrelevant text
- [ ] Each case states its expected category, acceptable quoted clause and expected recommendation
- [ ] About 10 separate practice cases are used for prompt tuning; the 25 scored cases are not
- [ ] The live command reports valid output rate, category accuracy, verified quote rate, recommendation accuracy, fallback rate, p50 and p95 latency, and estimated cost per case
- [ ] The report names the model and date and lists each miss with expected and actual values
- [ ] Requests are paced with a configurable delay, and rate limits slow the run instead of counting as misses
- [ ] The live run saves its responses for replay
- [ ] CI replays them through the same extraction and policy code, without a key or network
- [ ] CI fails if a recording no longer matches the model, prompt, schema or case text
- [ ] CI fails if any case does not reach a reviewer or any unverified quote leads to a dispute
- [ ] Minimum category accuracy is set slightly below the first live score, and CI enforces it
- [ ] The published results say that 25 synthetic cases is a small sample

## Comments

- Everything that needs no API key is built and merged. Still open: the live run, the recordings, the minimum category accuracy, and replay in CI.
- 2026-12-18: first live run recorded: 25 of 25 on every measure, one fallback (the vague report, confidence 0.5). Minimum category accuracy set to 0.92. CI replay starts once the repository is pushed.
