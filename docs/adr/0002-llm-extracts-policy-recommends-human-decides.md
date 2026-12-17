# The LLM extracts, policy recommends, a human decides

The LLM reads an exception report and returns only a dispute category, a quoted clause and a confidence. Go code combines that with the rule flags into a recommendation, and a reviewer makes every decision. Wrong or manipulated model output can therefore mislead a recommendation, but it cannot pay or dispute an invoice.

## Considered Options

- **Let the LLM recommend an action**: less code, but the reasoning could not be unit-tested, and text inside a report could argue for an outcome.
- **Auto-approve clean invoices**: saves reviewer time, but weakens a guarantee that is currently absolute.

## Consequences

- The quoted clause must appear in the report, otherwise the case goes to manual review. Confidence is self-reported by the model, so it is the weaker of the two checks.
- When the model is unavailable, cases still reach a reviewer with their rule flags.
