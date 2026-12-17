package triage

import "time"

// FlagKind names the discrepancy a rule found.
type FlagKind string

const (
	ExactDuplicate      FlagKind = "exact_duplicate"
	SuspectedDuplicate  FlagKind = "suspected_duplicate"
	Overcharge          FlagKind = "overcharge"
	LateDelivery        FlagKind = "late_delivery"
	DeliveryUnconfirmed FlagKind = "delivery_unconfirmed"
)

// Flag is a discrepancy together with the evidence for it.
type Flag struct {
	Kind   FlagKind   `json:"kind"`
	Detail FlagDetail `json:"detail"`
}

// FlagDetail holds the values that were compared. Each kind of flag fills in only the
// fields it is about. Dates are YYYY-MM-DD.
type FlagDetail struct {
	EarlierCaseID        string `json:"earlier_case_id,omitempty"`
	EarlierInvoiceNumber string `json:"earlier_invoice_number,omitempty"`
	AgreedRateCents      int64  `json:"agreed_rate_cents,omitempty"`
	InvoiceCents         int64  `json:"invoice_cents,omitempty"`
	PromisedDeliveryOn   string `json:"promised_delivery_on,omitempty"`
	DeliveredOn          string `json:"delivered_on,omitempty"`
}

// Rules holds the adjustable limits.
type Rules struct {
	// OverchargeToleranceBPS is how far above the agreed rate an invoice may go, in
	// basis points: 200 is 2%.
	OverchargeToleranceBPS int64
}

func (r Rules) check(in Input) []Flag {
	var flags []Flag
	// The same invoice sent twice is also a second invoice for its booking, so only the
	// stronger finding is raised.
	if in.SameNumber.ID != "" {
		flags = append(flags, duplicateFlag(ExactDuplicate, in.SameNumber))
	} else if in.SameBooking.ID != "" {
		flags = append(flags, duplicateFlag(SuspectedDuplicate, in.SameBooking))
	}
	if in.InvoiceCents-in.AgreedRateCents > r.toleranceCents(in.AgreedRateCents) {
		flags = append(flags, Flag{Overcharge, FlagDetail{
			AgreedRateCents: in.AgreedRateCents,
			InvoiceCents:    in.InvoiceCents,
		}})
	}
	if in.DeliveredOn == nil {
		flags = append(flags, Flag{DeliveryUnconfirmed, FlagDetail{
			PromisedDeliveryOn: in.PromisedDeliveryOn.Format(time.DateOnly),
		}})
	} else if in.DeliveredOn.After(in.PromisedDeliveryOn) {
		flags = append(flags, Flag{LateDelivery, FlagDetail{
			PromisedDeliveryOn: in.PromisedDeliveryOn.Format(time.DateOnly),
			DeliveredOn:        in.DeliveredOn.Format(time.DateOnly),
		}})
	}
	return flags
}

func duplicateFlag(kind FlagKind, earlier EarlierCase) Flag {
	return Flag{kind, FlagDetail{EarlierCaseID: earlier.ID, EarlierInvoiceNumber: earlier.InvoiceNumber}}
}

// toleranceCents is the allowed excess, rounded down to a whole cent. Multiplying the
// whole rate first could overflow, which would hide an overcharge.
func (r Rules) toleranceCents(rate int64) int64 {
	const whole = 10_000 // basis points in 100%
	return rate/whole*r.OverchargeToleranceBPS + rate%whole*r.OverchargeToleranceBPS/whole
}
