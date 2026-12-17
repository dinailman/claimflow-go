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
	Flags          []Flag
	Recommendation Recommendation
	Reason         string
}

// Assess checks the rules and recommends what to do about the flags they raise.
func (r Rules) Assess(in Input) Result {
	flags := r.check(in)
	recommendation, reason := Recommend(in, flags)
	return Result{Flags: flags, Recommendation: recommendation, Reason: reason}
}
