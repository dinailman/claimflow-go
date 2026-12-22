package extraction

import (
	"errors"
	"fmt"
	"time"

	"github.com/dinailman/claimflow-go/internal/backoff"
)

// outcome is how a call to the model ended, as it is recorded in llm_calls.
type outcome string

const (
	answered    outcome = "answered" // in the right shape; triage checks what it says
	timedOut    outcome = "timed_out"
	rateLimited outcome = "rate_limited"
	unavailable outcome = "unavailable"
	interrupted outcome = "interrupted"
	rejected    outcome = "rejected"
	refused     outcome = "refused"
	truncated   outcome = "truncated"
	unusable    outcome = "unusable_output"
	overBudget  outcome = "over_budget" // no call was made, so this is never recorded
)

// failures says for each outcome what the reviewer is told, and whether another attempt
// could end differently.
var failures = map[outcome]struct {
	reason string
	retry  bool
}{
	timedOut:    {"The model took too long to answer.", true},
	rateLimited: {"The model service was limiting how many requests it accepts.", true},
	unavailable: {"The model service was unavailable.", true},
	interrupted: {"The call to the model was interrupted.", true},
	rejected:    {"The model service rejected the request.", false},
	refused:     {"The model refused to read the report.", false},
	truncated:   {"The model's answer was cut off.", false},
	unusable:    {"The model's answer was not in the required format.", false},
	overBudget:  {"The daily spending limit for the model was reached.", false},
}

// Failure is why a report could not be read. It never holds text from the provider, which
// could repeat the report or the request: only an outcome chosen here and an HTTP status.
type Failure struct {
	outcome    outcome
	httpStatus int           // 0 when there was no response
	retryAfter time.Duration // how long the provider asked to wait; 0 when it did not say
	simulated  bool          // made up by the demo; no model was asked
}

func (f *Failure) Error() string {
	if f.simulated {
		return fmt.Sprintf("simulated model call failure: %s", f.outcome)
	}
	if f.httpStatus != 0 {
		return fmt.Sprintf("model call failed: %s (HTTP %d)", f.outcome, f.httpStatus)
	}
	return fmt.Sprintf("model call failed: %s", f.outcome)
}

// err marks the failure as permanent when trying again cannot help.
func (f *Failure) err() error {
	if failures[f.outcome].retry {
		return f
	}
	return backoff.Permanent(f)
}

// FailureReason explains an extractor's error to a reviewer in fixed words.
func FailureReason(err error) string {
	if f, ok := errors.AsType[*Failure](err); ok {
		if f.simulated {
			return "Simulated: " + failures[f.outcome].reason + " No model was asked."
		}
		return failures[f.outcome].reason
	}
	return "The extractor returned an error."
}

// RetryAfter is how long the provider asked to wait before the next attempt, or 0.
func RetryAfter(err error) time.Duration {
	if f, ok := errors.AsType[*Failure](err); ok {
		return f.retryAfter
	}
	return 0
}

// IsRateLimited reports whether the provider refused a call only because of its limits,
// which says nothing about the report or the model.
func IsRateLimited(err error) bool {
	f, ok := errors.AsType[*Failure](err)
	return ok && f.outcome == rateLimited
}
