package triage

import "slices"

// Recommendation is the system's suggestion. A reviewer makes the decision.
type Recommendation string

const (
	Approve      Recommendation = "approve"
	Dispute      Recommendation = "dispute"
	ManualReview Recommendation = "manual_review"
)

// Recommend applies the policy table in the spec; the first match wins. Approve is
// returned only for a case with nothing against it, and anything the policy does not
// recognise goes to manual review.
func Recommend(in Input, flags []Flag) (Recommendation, string) {
	has := func(kind FlagKind) bool {
		return slices.ContainsFunc(flags, func(f Flag) bool { return f.Kind == kind })
	}
	switch {
	case has(ExactDuplicate):
		return Dispute, "This carrier already sent an invoice with the same number."
	case in.InvoiceCents <= 0 || in.AgreedRateCents <= 0 || in.PromisedDeliveryOn.IsZero():
		return ManualReview, "Invoice or booking details needed for the checks are missing."
	case slices.ContainsFunc(flags, unrecognised):
		return ManualReview, "A rule flag was raised that the policy does not cover."
	case in.ExceptionReport != "":
		return ManualReview, "The exception report has not been read automatically."
	case has(SuspectedDuplicate):
		return ManualReview, "The booking was already invoiced under another invoice number."
	case has(DeliveryUnconfirmed):
		return ManualReview, "No delivery date is recorded for the booking."
	case has(Overcharge):
		return Dispute, "The invoice is above the agreed rate by more than the tolerance."
	case has(LateDelivery):
		return Dispute, "The delivery was later than promised."
	case len(flags) == 0:
		return Approve, "No rule flags and no exception report."
	default:
		return ManualReview, "The evidence does not match any policy rule."
	}
}

func unrecognised(f Flag) bool {
	switch f.Kind {
	case ExactDuplicate, SuspectedDuplicate, Overcharge, LateDelivery, DeliveryUnconfirmed:
		return false
	}
	return true
}
