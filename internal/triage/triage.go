// Package triage turns the evidence on a case into a recommendation. It does no I/O:
// callers load the evidence first and save the result afterwards.
package triage

// Recommendation is the system's suggestion. A reviewer makes the decision.
type Recommendation string

const (
	Approve      Recommendation = "approve"
	ManualReview Recommendation = "manual_review"
)

// Input is the evidence known about one case.
type Input struct {
	ExceptionReport string // empty when there is none
}

// Result is what triage concluded.
type Result struct {
	Recommendation Recommendation
	Reason         string
}

// Assess applies the policy; the first match wins. Approve must stay last, so that it
// is reached only when nothing above it objected.
func Assess(in Input) Result {
	if in.ExceptionReport != "" {
		return Result{ManualReview, "The exception report has not been read automatically."}
	}
	return Result{Approve, "No rule flags and no exception report."}
}
