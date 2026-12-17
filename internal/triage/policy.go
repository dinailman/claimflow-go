package triage

import "slices"

// Recommendation is the system's suggestion. A reviewer makes the decision.
type Recommendation string

const (
	Approve      Recommendation = "approve"
	Dispute      Recommendation = "dispute"
	ManualReview Recommendation = "manual_review"
)

// minConfidence is the lowest confidence at which an extraction counts as evidence.
const minConfidence = 0.7

const duplicateReason = "This carrier already sent an invoice with the same number."

// Recommend applies the policy table in the spec; the first match wins. Approve is
// returned only for a case with nothing against it, and anything the policy does not
// recognise goes to manual review. extraction is nil when there is no exception report; a
// report without one goes to manual review.
func Recommend(in Input, flags []Flag, extraction *Extraction) (Recommendation, string) {
	has := func(kind FlagKind) bool { return hasFlag(flags, kind) }
	switch {
	case has(ExactDuplicate):
		return Dispute, duplicateReason
	case in.InvoiceCents <= 0 || in.AgreedRateCents <= 0 || in.PromisedDeliveryOn.IsZero():
		return ManualReview, "Invoice or booking details needed for the checks are missing."
	case slices.ContainsFunc(flags, unrecognised):
		return ManualReview, "A rule flag was raised that the policy does not cover."
	case in.ExceptionReport == "" && extraction != nil:
		return ManualReview, "There is an extraction but no exception report."
	case in.ExceptionReport != "":
		if problem := weakness(extraction); problem != "" {
			return ManualReview, problem
		}
	}

	// From here on there is either no report or an extraction that can be relied on.
	says := func(c Category) bool { return extraction != nil && extraction.Category == c }
	switch {
	case has(SuspectedDuplicate):
		return ManualReview, "The booking was already invoiced under another invoice number."
	case has(DeliveryUnconfirmed):
		return ManualReview, "No delivery date is recorded for the booking."
	case says(Other):
		return ManualReview, "The exception report describes a problem outside the known dispute categories."
	case says(Late) && !has(LateDelivery):
		return ManualReview, "The exception report says the delivery was late, but the booking shows it was on time."
	case has(Overcharge):
		return Dispute, "The invoice is above the agreed rate by more than the tolerance."
	case has(LateDelivery):
		return Dispute, "The delivery was later than promised."
	case says(Damage):
		return Dispute, "The exception report describes damage."
	case says(Shortage):
		return Dispute, "The exception report describes a shortage."
	case says(UnauthorizedCharge):
		return Dispute, "The exception report describes an unauthorized charge."
	case len(flags) == 0 && extraction == nil:
		return Approve, "No rule flags and no exception report."
	default:
		return ManualReview, "The evidence does not match any policy rule."
	}
}

func hasFlag(flags []Flag, kind FlagKind) bool {
	return slices.ContainsFunc(flags, func(f Flag) bool { return f.Kind == kind })
}

// Reliable reports whether the policy may rely on the extraction as evidence. When it may
// not, the case falls back to manual review.
func (e *Extraction) Reliable() bool { return weakness(e) == "" }

// weakness says why an extraction cannot be relied on, or returns "" if it can.
func weakness(e *Extraction) string {
	switch {
	case e == nil:
		return "The exception report has not been read automatically."
	case e.FailureReason != "":
		return "The exception report could not be read automatically. " + e.FailureReason
	case !e.Category.known():
		return "The extraction has no known dispute category."
	case !e.QuoteVerified:
		return "The quoted clause was not found in the exception report."
	case !(e.Confidence >= minConfidence): // also true for NaN
		return "The extractor was not confident enough in its reading of the exception report."
	}
	return ""
}

func unrecognised(f Flag) bool {
	switch f.Kind {
	case ExactDuplicate, SuspectedDuplicate, Overcharge, LateDelivery, DeliveryUnconfirmed:
		return false
	}
	return true
}
