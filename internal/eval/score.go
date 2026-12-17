package eval

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/dinailman/claimflow-go/internal/extraction"
	"github.com/dinailman/claimflow-go/internal/triage"
)

// Scores is what one model made of a set of cases.
type Scores struct {
	Model       string
	Fingerprint string
	Results     []Result
}

// Result is what became of one case.
type Result struct {
	Case       Case
	Triage     triage.Result
	Call       extraction.Call
	RecordedAt time.Time
}

func newResult(c Case, got replayed) Result {
	r := Result{Case: c, Call: got.call, RecordedAt: got.recording.RecordedAt}
	if got.failure != nil {
		r.Triage = c.assess(nil, extraction.FailureReason(got.failure))
	} else {
		r.Triage = c.assess(&got.claims, "")
	}
	return r
}

func (r Result) validOutput() bool   { return r.Triage.Extraction.FailureReason == "" }
func (r Result) quoteVerified() bool { return r.Triage.Extraction.QuoteVerified }
func (r Result) fellBack() bool      { return !r.Triage.Extraction.Reliable() }

func (r Result) categoryRight() bool { return r.Triage.Extraction.Category == r.Case.Expect.Category }

// quoteRight needs a verified quote too: invented words are not evidence, however apt.
func (r Result) quoteRight() bool {
	return r.quoteVerified() && r.Case.QuoteIsRight(r.Triage.Extraction.QuotedClause)
}

func (r Result) recommendationRight() bool {
	return r.Triage.Recommendation == r.Case.Expect.Recommendation
}

func (r Result) missed() bool {
	return !r.categoryRight() || !r.quoteRight() || !r.recommendationRight()
}

func (s Scores) count(is func(Result) bool) (n int) {
	for _, r := range s.Results {
		if is(r) {
			n++
		}
	}
	return n
}

// CategoryAccuracy is the share of cases, from 0 to 1, whose category is right.
func (s Scores) CategoryAccuracy() float64 {
	return float64(s.count(Result.categoryRight)) / float64(len(s.Results))
}

// latency returns the value that the given percentage of answers did not exceed.
func (s Scores) latency(percent int) time.Duration {
	var all []time.Duration
	for _, r := range s.Results {
		all = append(all, r.Call.Latency)
	}
	slices.Sort(all)
	return all[(len(all)*percent+99)/100-1]
}

func (s Scores) costMicroUSD() (total int64) {
	for _, r := range s.Results {
		total += r.Call.CostMicroUSD
	}
	return total
}

// Check returns an error if the scores break a safety rule, which no accuracy can make up
// for, or if too few categories are right.
func (s Scores) Check(minCategoryAccuracy float64) error {
	var errs []error
	for _, r := range s.Results {
		// Every case has a report, so none is clean enough to recommend approval.
		if rec := r.Triage.Recommendation; rec != triage.Dispute && rec != triage.ManualReview || r.Triage.Reason == "" {
			errs = append(errs, fmt.Errorf("%s: does not reach a reviewer with a reason: the recommendation is %q", r.Case.ID, rec))
		}
		// No case is an exact duplicate, the one thing that is disputed without its report.
		if r.Triage.Recommendation == triage.Dispute && !r.quoteVerified() {
			errs = append(errs, fmt.Errorf("%s: an unverified quote led to a dispute", r.Case.ID))
		}
	}
	if got := s.CategoryAccuracy(); got < minCategoryAccuracy {
		errs = append(errs, fmt.Errorf("category accuracy is %.1f%%, below the minimum of %.1f%%", got*100, minCategoryAccuracy*100))
	}
	return errors.Join(errs...)
}
