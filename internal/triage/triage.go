// Package triage turns the evidence on a case into a recommendation. It does no I/O:
// callers load the evidence first and save the result afterwards.
package triage

import "time"

// Input is the evidence known about one case.
type Input struct {
	InvoiceCents       int64
	AgreedRateCents    int64
	PromisedDeliveryOn time.Time
	DeliveredOn        *time.Time // nil when no delivery is recorded
	ExceptionReport    string     // empty when there is none

	// What the extractor made of the report: its claims, or why it has none. With neither,
	// a report counts as unread. Assess checks the claims, so callers must not.
	Claims            *Claims
	ExtractionFailure string

	// The first earlier case from this carrier with the same invoice number, and the
	// first earlier case for the same booking. Empty when there is none.
	SameNumber  EarlierCase
	SameBooking EarlierCase
}

// EarlierCase is a case submitted before the one being triaged.
type EarlierCase struct {
	ID            string
	InvoiceNumber string
}

// Result is what triage concluded.
type Result struct {
	// RulesChecked is false if the rules could not be checked. No flags then means nothing.
	RulesChecked   bool
	Flags          []Flag
	Extraction     *Extraction // nil only when there is no exception report
	Recommendation Recommendation
	Reason         string
}

// Assess checks the rules and the extractor's claims, then recommends what to do about them.
func (r Rules) Assess(in Input) Result {
	flags := r.check(in)
	extraction := in.extraction()
	recommendation, reason := Recommend(in, flags, extraction)
	return Result{RulesChecked: true, Flags: flags, Extraction: extraction, Recommendation: recommendation, Reason: reason}
}

// GiveUp is the result for a case whose triage failed, for a reason that reviewers will
// read. in is what is known about the case, or nil if not even that could be loaded.
//
// A repeated invoice number is proof enough by itself. Any other finding could look
// different with the evidence that is missing, so it is shown but stays a manual review.
func (r Rules) GiveUp(in *Input, reason string) Result {
	if in == nil {
		return Result{Recommendation: ManualReview, Reason: reason + " The results of the rule checks are missing."}
	}
	evidence := *in
	if evidence.ExceptionReport != "" {
		evidence.ExtractionFailure = "Automatic triage failed before the report could be used."
	}
	result := r.Assess(evidence)
	if hasFlag(result.Flags, ExactDuplicate) {
		result.Recommendation, result.Reason = Dispute, duplicateReason+" "+reason
	} else {
		result.Recommendation, result.Reason = ManualReview, reason
	}
	return result
}
