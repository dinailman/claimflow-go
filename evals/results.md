# How well the model reads exception reports

- Model: `gemini-3.5-flash-lite`
- Asked on: 2026-12-18
- Prompt, schema and settings: `a42899decf72`

**This is a small sample.** It has 25 synthetic cases, written for this project, so one case moves a percentage by 4 points. It shows what the model gets wrong more than how often it would in real use.

| Measure | Result |
|---|---|
| Valid output | 25 of 25 (100%) |
| Category right | 25 of 25 (100%) |
| Quote verified: it occurs in the report | 25 of 25 (100%) |
| Quote right: verified, and it shows the problem | 25 of 25 (100%) |
| Recommendation right | 25 of 25 (100%) |
| Fell back to manual review | 1 of 25 (4%) |
| Latency, p50 | 1.941s |
| Latency, p95 | 5.704s |
| Estimated cost per case | $0.000222 |
| Estimated cost of all cases | $0.005555 |

How to read this:

- Every measure counts all 25 cases. An answer that the service could not use is wrong in each of them.
- A quote is right if it contains one of the phrases listed for the case, as whole words and ignoring case and spacing, and is at most 35 words long. So any short passage that shows the problem is accepted, not one exact string.
- The recommendation comes from the fixed policy, not from the model. It can be right although the category is wrong.
- A case falls back when the policy cannot rely on the model's answer: it was unusable, its quote was not in the report, or its confidence was too low.
- Latency is that of the one request that was answered. Time spent waiting for rate limits or repeating a failed request is not in it.
- Cost is an estimate at list price, even on the free tier, for that same request.

## By category

| Expected category | Category right | Quote right | Recommendation right |
|---|---|---|---|
| damage | 5 of 5 | 5 of 5 | 5 of 5 |
| shortage | 5 of 5 | 5 of 5 | 5 of 5 |
| late_delivery | 5 of 5 | 5 of 5 | 5 of 5 |
| unauthorized_charge | 5 of 5 | 5 of 5 | 5 of 5 |
| other | 5 of 5 | 5 of 5 | 5 of 5 |

## Misses

None.
