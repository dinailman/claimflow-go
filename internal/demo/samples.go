package demo

import (
	"fmt"
	"time"

	"github.com/dinailman/claimflow-go/evals"
	"github.com/dinailman/claimflow-go/internal/eval"
)

// Sample is a case a visitor can run with one click. Each run creates its own booking from
// the template here and submits the invoice against it, so what happens never depends on
// earlier visitors.
type Sample struct {
	ID      string
	Title   string
	Summary string // what the carrier did, for the landing page
	// Source says where the extraction comes from, for the landing page.
	Source string

	carrier             string // code of a seeded carrier
	origin, destination string
	agreedRateCents     int64
	promisedDeliveryOn  time.Time
	deliveredOn         *time.Time
	invoiceCents        int64
	report              string // empty when there is none

	// repeat makes the sample submit an earlier invoice with the same number first.
	repeat bool
	// simulatedTimeout makes the model call fail by timeout, without asking any model.
	simulatedTimeout bool
}

// samples lists them in the order the landing page offers them. Each one that has a report
// borrows the report, the booking facts and the invoice from a scored eval case, whose
// recorded answer is replayed. The routes are made up here, because the eval does not
// need them.
func samples() ([]Sample, error) {
	scored, err := evals.FS.Open("scored.json")
	if err != nil {
		return nil, err
	}
	defer scored.Close()
	cases, err := eval.ParseCases(scored, "scored.json")
	if err != nil {
		return nil, err
	}
	fromEval := func(s Sample, caseID string) (Sample, error) {
		for _, c := range cases {
			if c.ID != caseID {
				continue
			}
			s.agreedRateCents = c.Booking.AgreedRateCents
			s.promisedDeliveryOn = time.Time(c.Booking.PromisedDeliveryOn)
			if c.Booking.DeliveredOn != nil {
				d := time.Time(*c.Booking.DeliveredOn)
				s.deliveredOn = &d
			}
			s.invoiceCents = c.InvoiceCents
			s.report = string(c.Report)
			return s, nil
		}
		return s, fmt.Errorf("the sample %s needs the eval case %s, which does not exist", s.ID, caseID)
	}

	onTime := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	clean := Sample{
		ID: "clean-invoice", Title: "Clean invoice",
		Summary: "The carrier bills the agreed rate for a delivery on the promised date, with no exception report.",
		carrier: "NORTHLINE", origin: "Chicago, IL", destination: "Columbus, OH",
		agreedRateCents: 125000, promisedDeliveryOn: onTime, deliveredOn: &onTime, invoiceCents: 125000,
	}
	duplicate := clean
	duplicate.ID, duplicate.Title = "duplicate-invoice", "Exact duplicate"
	duplicate.Summary = "The carrier sends the same invoice number twice. The sample first submits the original, then the repeat."
	duplicate.carrier, duplicate.origin, duplicate.destination = "BLUEHARBOR", "Newark, NJ", "Pittsburgh, PA"
	duplicate.repeat = true

	overcharge, err := fromEval(Sample{
		ID: "overcharge", Title: "Overcharge",
		Summary: "The invoice is 5% above the agreed rate, because of a liftgate charge that nobody asked for.",
		carrier: "SUMMIT", origin: "Denver, CO", destination: "Omaha, NE",
	}, "charge-liftgate-not-requested")
	if err != nil {
		return nil, err
	}
	damage, err := fromEval(Sample{
		ID: "damage", Title: "Damage",
		Summary: "A refrigerated load arrives warm, and the receiver's quality check condemns all of it.",
		carrier: "NORTHLINE", origin: "Dallas, TX", destination: "Memphis, TN",
	}, "damage-reefer-left-off")
	if err != nil {
		return nil, err
	}
	conflict, err := fromEval(Sample{
		ID: "conflicting-evidence", Title: "Conflicting evidence",
		Summary: "The receiver reports a delivery two days late, but the booking says it arrived on time.",
		carrier: "BLUEHARBOR", origin: "Savannah, GA", destination: "Nashville, TN",
	}, "late-booking-disagrees")
	if err != nil {
		return nil, err
	}
	failure, err := fromEval(Sample{
		ID: "llm-failure", Title: "LLM failure",
		Summary: "The model times out while reading a shortage report. The case still reaches a reviewer.",
		carrier: "SUMMIT", origin: "Reno, NV", destination: "Boise, ID",
		simulatedTimeout: true,
	}, "shortage-tally-sheet")
	if err != nil {
		return nil, err
	}
	return []Sample{clean, duplicate, overcharge, damage, conflict, failure}, nil
}
