package triage_test

import (
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/dinailman/claimflow-go/internal/triage"
)

var rules = triage.Rules{OverchargeToleranceBPS: 200}

func date(day int) time.Time { return time.Date(2026, time.November, day, 0, 0, 0, 0, time.UTC) }

func dateOrNil(day int) *time.Time {
	d := date(day)
	return &d
}

// clean bills the agreed rate for a booking delivered on the promised date.
func clean() triage.Input {
	return triage.Input{
		InvoiceCents:       100000,
		AgreedRateCents:    100000,
		PromisedDeliveryOn: date(10),
		DeliveredOn:        dateOrNil(10),
	}
}

func TestRuleFlags(t *testing.T) {
	first := triage.EarlierCase{ID: "case-1", InvoiceNumber: "INV-1"}
	second := triage.EarlierCase{ID: "case-2", InvoiceNumber: "INV-2"}
	tests := []struct {
		name   string
		change func(*triage.Input)
		want   []triage.Flag
	}{
		{"clean", func(*triage.Input) {}, nil},
		{"exactly 2% over", func(in *triage.Input) { in.InvoiceCents = 102000 }, nil},
		{
			"one cent more than 2% over",
			func(in *triage.Input) { in.InvoiceCents = 102001 },
			[]triage.Flag{{Kind: "overcharge", Detail: triage.FlagDetail{AgreedRateCents: 100000, InvoiceCents: 102001}}},
		},
		{"2% of 199 cents is 3.98, so 3 over is allowed", func(in *triage.Input) { in.AgreedRateCents, in.InvoiceCents = 199, 202 }, nil},
		{
			"2% of 199 cents is 3.98, so 4 over is not",
			func(in *triage.Input) { in.AgreedRateCents, in.InvoiceCents = 199, 203 },
			[]triage.Flag{{Kind: "overcharge", Detail: triage.FlagDetail{AgreedRateCents: 199, InvoiceCents: 203}}},
		},
		{
			"amount near the integer limit",
			func(in *triage.Input) { in.InvoiceCents = math.MaxInt64 },
			[]triage.Flag{{Kind: "overcharge", Detail: triage.FlagDetail{AgreedRateCents: 100000, InvoiceCents: math.MaxInt64}}},
		},
		{"agreed rate near the integer limit", func(in *triage.Input) { in.AgreedRateCents, in.InvoiceCents = math.MaxInt64, math.MaxInt64 }, nil},
		{"undercharge", func(in *triage.Input) { in.InvoiceCents = 50000 }, nil},
		{"delivered early", func(in *triage.Input) { in.DeliveredOn = dateOrNil(9) }, nil},
		{
			"delivered a day late",
			func(in *triage.Input) { in.DeliveredOn = dateOrNil(11) },
			[]triage.Flag{{Kind: "late_delivery", Detail: triage.FlagDetail{PromisedDeliveryOn: "2026-11-10", DeliveredOn: "2026-11-11"}}},
		},
		{
			"no delivery date",
			func(in *triage.Input) { in.DeliveredOn = nil },
			[]triage.Flag{{Kind: "delivery_unconfirmed", Detail: triage.FlagDetail{PromisedDeliveryOn: "2026-11-10"}}},
		},
		{
			"invoice number already used",
			func(in *triage.Input) { in.SameNumber = first },
			[]triage.Flag{{Kind: "exact_duplicate", Detail: triage.FlagDetail{EarlierCaseID: "case-1", EarlierInvoiceNumber: "INV-1"}}},
		},
		{
			"booking already invoiced",
			func(in *triage.Input) { in.SameBooking = second },
			[]triage.Flag{{Kind: "suspected_duplicate", Detail: triage.FlagDetail{EarlierCaseID: "case-2", EarlierInvoiceNumber: "INV-2"}}},
		},
		{
			"an exact duplicate is not also a suspected one",
			func(in *triage.Input) { in.SameNumber, in.SameBooking = first, second },
			[]triage.Flag{{Kind: "exact_duplicate", Detail: triage.FlagDetail{EarlierCaseID: "case-1", EarlierInvoiceNumber: "INV-1"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := clean()
			tt.change(&in)
			if got := rules.Assess(in).Flags; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestOverchargeToleranceIsConfigurable(t *testing.T) {
	in := clean()
	in.InvoiceCents = 100001
	if got := (triage.Rules{OverchargeToleranceBPS: 0}).Assess(in); got.Recommendation != "dispute" {
		t.Errorf("no tolerance: want dispute, got %+v", got)
	}
	in.InvoiceCents = 105000
	if got := (triage.Rules{OverchargeToleranceBPS: 500}).Assess(in); got.Recommendation != "approve" {
		t.Errorf("5%% tolerance: want approve, got %+v", got)
	}
}

func TestRecommendation(t *testing.T) {
	const report = "Two pallets arrived crushed."
	tests := []struct {
		name   string
		flags  []triage.FlagKind
		report string
		want   triage.Recommendation
	}{
		{"nothing wrong", nil, "", "approve"},
		{"exact duplicate", []triage.FlagKind{"exact_duplicate"}, "", "dispute"},
		{"suspected duplicate", []triage.FlagKind{"suspected_duplicate"}, "", "manual_review"},
		{"unconfirmed delivery", []triage.FlagKind{"delivery_unconfirmed"}, "", "manual_review"},
		{"overcharge", []triage.FlagKind{"overcharge"}, "", "dispute"},
		{"late delivery", []triage.FlagKind{"late_delivery"}, "", "dispute"},
		{"unread report", nil, report, "manual_review"},

		{"exact duplicate outranks unconfirmed delivery", []triage.FlagKind{"delivery_unconfirmed", "exact_duplicate"}, "", "dispute"},
		{"exact duplicate outranks an unread report", []triage.FlagKind{"exact_duplicate"}, report, "dispute"},
		{"unread report outranks overcharge", []triage.FlagKind{"overcharge"}, report, "manual_review"},
		{"suspected duplicate outranks overcharge", []triage.FlagKind{"overcharge", "suspected_duplicate"}, "", "manual_review"},
		{"suspected duplicate outranks late delivery", []triage.FlagKind{"late_delivery", "suspected_duplicate"}, "", "manual_review"},
		{"unconfirmed delivery outranks overcharge", []triage.FlagKind{"overcharge", "delivery_unconfirmed"}, "", "manual_review"},
		{"overcharge and late delivery", []triage.FlagKind{"overcharge", "late_delivery"}, "", "dispute"},

		{"unrecognised flag", []triage.FlagKind{"new_rule"}, "", "manual_review"},
		{"unrecognised flag beside an overcharge", []triage.FlagKind{"overcharge", "new_rule"}, "", "manual_review"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := clean()
			in.ExceptionReport = tt.report
			var flags []triage.Flag
			for _, kind := range tt.flags {
				flags = append(flags, triage.Flag{Kind: kind})
			}
			got, reason := triage.Recommend(in, flags)
			if got != tt.want || reason == "" {
				t.Errorf("got %q because %q, want %q with a reason", got, reason, tt.want)
			}
		})
	}
}

func TestMissingEvidenceGoesToManualReview(t *testing.T) {
	missing := map[string]func(*triage.Input){
		"everything":     func(in *triage.Input) { *in = triage.Input{} },
		"invoice amount": func(in *triage.Input) { in.InvoiceCents = 0 },
		"agreed rate":    func(in *triage.Input) { in.AgreedRateCents = 0 },
		"promised date":  func(in *triage.Input) { in.PromisedDeliveryOn = time.Time{} },
		"delivery date":  func(in *triage.Input) { in.DeliveredOn = nil },
	}
	for name, remove := range missing {
		t.Run(name, func(t *testing.T) {
			in := clean()
			remove(&in)
			if got := rules.Assess(in); got.Recommendation != "manual_review" {
				t.Errorf("got %+v", got)
			}
		})
	}
}

// Tries every set of flags, with and without a report.
func TestApprovalNeedsNoFlagsAndNoReport(t *testing.T) {
	kinds := []triage.FlagKind{"exact_duplicate", "suspected_duplicate", "overcharge", "late_delivery", "delivery_unconfirmed", "new_rule"}
	for set := range 1 << len(kinds) {
		var flags []triage.Flag
		for i, kind := range kinds {
			if set&(1<<i) != 0 {
				flags = append(flags, triage.Flag{Kind: kind})
			}
		}
		for _, report := range []string{"", "Two pallets arrived crushed."} {
			in := clean()
			in.ExceptionReport = report
			got, _ := triage.Recommend(in, flags)
			if isClean := len(flags) == 0 && report == ""; (got == "approve") != isClean {
				t.Errorf("flags %+v, report %q: got %q", flags, report, got)
			}
		}
	}
}
