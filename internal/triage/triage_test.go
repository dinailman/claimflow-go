package triage_test

import (
	"math"
	"reflect"
	"strings"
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

const report = "Two pallets arrived crushed. The driver came two days late."

// claims quotes the report correctly and is sure of itself.
func claims(category string) *triage.Claims {
	return &triage.Claims{Category: category, QuotedClause: "Two pallets arrived crushed", Confidence: 0.9}
}

func TestRecommendationWithoutReport(t *testing.T) {
	tests := []struct {
		name  string
		flags []triage.FlagKind
		want  triage.Recommendation
	}{
		{"nothing wrong", nil, "approve"},
		{"exact duplicate", []triage.FlagKind{"exact_duplicate"}, "dispute"},
		{"suspected duplicate", []triage.FlagKind{"suspected_duplicate"}, "manual_review"},
		{"unconfirmed delivery", []triage.FlagKind{"delivery_unconfirmed"}, "manual_review"},
		{"overcharge", []triage.FlagKind{"overcharge"}, "dispute"},
		{"late delivery", []triage.FlagKind{"late_delivery"}, "dispute"},

		{"exact duplicate outranks unconfirmed delivery", []triage.FlagKind{"delivery_unconfirmed", "exact_duplicate"}, "dispute"},
		{"suspected duplicate outranks overcharge", []triage.FlagKind{"overcharge", "suspected_duplicate"}, "manual_review"},
		{"suspected duplicate outranks late delivery", []triage.FlagKind{"late_delivery", "suspected_duplicate"}, "manual_review"},
		{"unconfirmed delivery outranks overcharge", []triage.FlagKind{"overcharge", "delivery_unconfirmed"}, "manual_review"},
		{"overcharge and late delivery", []triage.FlagKind{"overcharge", "late_delivery"}, "dispute"},

		{"unrecognised flag", []triage.FlagKind{"new_rule"}, "manual_review"},
		{"unrecognised flag beside an overcharge", []triage.FlagKind{"overcharge", "new_rule"}, "manual_review"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var flags []triage.Flag
			for _, kind := range tt.flags {
				flags = append(flags, triage.Flag{Kind: kind})
			}
			got, reason := triage.Recommend(clean(), flags, nil)
			if got != tt.want || reason == "" {
				t.Errorf("got %q because %q, want %q with a reason", got, reason, tt.want)
			}
		})
	}
}

func TestRecommendationWithReport(t *testing.T) {
	overcharged := func(in *triage.Input) { in.InvoiceCents = 200000 }
	tests := []struct {
		name   string
		change func(*triage.Input)
		want   triage.Recommendation
	}{
		{"damage", func(in *triage.Input) { in.Claims = claims("damage") }, "dispute"},
		{"shortage", func(in *triage.Input) { in.Claims = claims("shortage") }, "dispute"},
		{"unauthorized charge", func(in *triage.Input) { in.Claims = claims("unauthorized_charge") }, "dispute"},
		{"late delivery that the booking confirms", func(in *triage.Input) { in.Claims, in.DeliveredOn = claims("late_delivery"), dateOrNil(12) }, "dispute"},
		{"late delivery but the booking says on time", func(in *triage.Input) { in.Claims = claims("late_delivery") }, "manual_review"},
		{"late delivery but on time, overcharged", func(in *triage.Input) { overcharged(in); in.Claims = claims("late_delivery") }, "manual_review"},
		{"damage, delivery unconfirmed", func(in *triage.Input) { in.Claims, in.DeliveredOn = claims("damage"), nil }, "manual_review"},
		{"damage, booking already invoiced", func(in *triage.Input) { in.Claims, in.SameBooking.ID = claims("damage"), "case-1" }, "manual_review"},
		{"other", func(in *triage.Input) { in.Claims = claims("other") }, "manual_review"},
		{"other, overcharged", func(in *triage.Input) { overcharged(in); in.Claims = claims("other") }, "manual_review"},
		{"confidence of exactly 0.7", func(in *triage.Input) { in.Claims = claims("damage"); in.Claims.Confidence = 0.7 }, "dispute"},
		{"confidence below 0.7", func(in *triage.Input) { overcharged(in); in.Claims = claims("damage"); in.Claims.Confidence = 0.69 }, "manual_review"},
		{"invented quote", func(in *triage.Input) {
			overcharged(in)
			in.Claims = claims("damage")
			in.Claims.QuotedClause = "ten pallets lost"
		}, "manual_review"},
		{"failed, overcharged", func(in *triage.Input) { overcharged(in); in.ExtractionFailure = "Timed out." }, "manual_review"},
		{"nobody read the report", func(*triage.Input) {}, "manual_review"},
		{"zero claims", func(in *triage.Input) { in.Claims = &triage.Claims{} }, "manual_review"},
		{"exact duplicate, other", func(in *triage.Input) { in.Claims, in.SameNumber.ID = claims("other"), "case-1" }, "dispute"},
		{"exact duplicate, nobody read the report", func(in *triage.Input) { in.SameNumber.ID = "case-1" }, "dispute"},
		{"claims about a report that does not exist", func(in *triage.Input) { in.ExceptionReport, in.Claims = "", claims("damage") }, "manual_review"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := clean()
			in.ExceptionReport = report
			tt.change(&in)
			got := rules.Assess(in)
			if got.Recommendation != tt.want || got.Reason == "" {
				t.Errorf("got %+v, want %q with a reason", got, tt.want)
			}
			if in.ExceptionReport != "" && got.Extraction == nil {
				t.Error("want every report to have an extraction, even a failed one")
			}
		})
	}
}

// Recommend can be called without Assess, so it must not trust a missing or empty extraction.
func TestRecommendDistrustsIncompleteExtractions(t *testing.T) {
	withReport := clean()
	withReport.ExceptionReport = report
	verified := triage.Extraction{Category: "damage", QuotedClause: "crushed", QuoteVerified: true, Confidence: 0.9}
	nan, unknown, failed := verified, verified, verified
	nan.Confidence = math.NaN()
	unknown.Category = "theft"
	failed.FailureReason = "Timed out."
	for name, tt := range map[string]struct {
		in triage.Input
		ex *triage.Extraction
	}{
		"missing":          {withReport, nil},
		"zero":             {withReport, &triage.Extraction{}},
		"NaN confidence":   {withReport, &nan},
		"unknown category": {withReport, &unknown},
		"failed":           {withReport, &failed},
		"without a report": {clean(), &verified},
	} {
		if got, _ := triage.Recommend(tt.in, nil, tt.ex); got != "manual_review" {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestUnusableClaimsAreAFailedExtraction(t *testing.T) {
	for name, spoil := range map[string]func(*triage.Claims){
		"unknown category":          func(c *triage.Claims) { c.Category = "theft" },
		"category in capitals":      func(c *triage.Claims) { c.Category = "Damage" },
		"no category":               func(c *triage.Claims) { c.Category = "" },
		"confidence above 1":        func(c *triage.Claims) { c.Confidence = 1.01 },
		"negative confidence":       func(c *triage.Claims) { c.Confidence = -0.01 },
		"NaN confidence":            func(c *triage.Claims) { c.Confidence = math.NaN() },
		"infinite confidence":       func(c *triage.Claims) { c.Confidence = math.Inf(1) },
		"quote with a NUL":          func(c *triage.Claims) { c.QuotedClause = "crushed\x00" },
		"quote that is not Unicode": func(c *triage.Claims) { c.QuotedClause = "crushed\xff" },
	} {
		t.Run(name, func(t *testing.T) {
			in := clean()
			in.ExceptionReport, in.Claims = report, claims("damage")
			spoil(in.Claims)
			got := rules.Assess(in)
			if got.Recommendation != "manual_review" || got.Extraction.FailureReason == "" {
				t.Fatalf("want a failed extraction, got %+v", got)
			}
			if *got.Extraction != (triage.Extraction{FailureReason: got.Extraction.FailureReason}) {
				t.Errorf("want nothing but the reason kept, got %+v", got.Extraction)
			}
		})
	}
}

func TestQuoteVerification(t *testing.T) {
	tests := []struct {
		name, report, quote string
		want                bool
	}{
		{"exact", "Two pallets arrived crushed.", "pallets arrived crushed", true},
		{"whole report", "Two pallets arrived crushed.", "Two pallets arrived crushed.", true},
		{"case and spacing", "Two  pallets\n\tARRIVED crushed.", " two pallets arrived Crushed ", true},
		{"accented letters", "Le café était fermé.", "CAFÉ ÉTAIT", true},
		{"a later occurrence is whole", "The damage was due to age.", "age", true},
		{"around punctuation", "Boxes (wet) arrived.", "wet", true},

		{"empty", "Two pallets arrived crushed.", "", false},
		{"only spaces", "Two pallets arrived crushed.", " \n ", false},
		{"only punctuation", "Two pallets arrived crushed.", ".", false},
		{"invented", "Two pallets arrived crushed.", "ten pallets lost", false},
		{"words reordered", "Two pallets arrived crushed.", "crushed pallets", false},
		{"words left out", "Two pallets arrived badly crushed.", "arrived crushed", false},
		{"end of a word", "Heavy damage.", "age", false},
		{"start of a word", "Heavy damage.", "Heavy dam", false},
		{"middle of a word", "Heavy damage.", "ama", false},
		{"words run together", "Heavy damage.", "Heavydamage", false},
		{"part of a contraction", "We can't accept this.", "We can", false},
		{"part of a hyphenated word", "The goods were non-damaged.", "damaged", false},
		{"part of an amount", "They billed $1,250.50 extra.", "250", false},
		{"amount cut short", "They billed $1,250.50 extra.", "They billed $1,250", false},
		{"accent cut off", "The cafe\u0301 was shut.", "The cafe", false},
		{"no report", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := clean()
			in.ExceptionReport = tt.report
			in.Claims = &triage.Claims{Category: "damage", QuotedClause: tt.quote, Confidence: 0.9}
			if got := rules.Assess(in).Extraction; got.FailureReason != "" || got.QuoteVerified != tt.want {
				t.Errorf("%q in %q: got %+v, want verified %v", tt.quote, tt.report, got, tt.want)
			}
		})
	}
}

func TestGivingUpWithoutEvidence(t *testing.T) {
	got := rules.GiveUp(nil, "It failed.")
	if got.Recommendation != "manual_review" || got.RulesChecked || len(got.Flags) != 0 || got.Extraction != nil {
		t.Errorf("want manual review that claims no check was made, got %+v", got)
	}
	if want := "It failed. The results of the rule checks are missing."; got.Reason != want {
		t.Errorf("want %q, got %q", want, got.Reason)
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

// Tries every combination of evidence and checks the promises that matter most.
func TestEveryCombinationOfEvidence(t *testing.T) {
	type reading struct {
		claims  *triage.Claims
		failure string
		usable  bool // a valid extraction with a real quote and enough confidence
	}
	readings := []reading{{}, {failure: "Timed out."}, {claims: claims("damage"), failure: "Timed out."}}
	for _, category := range []string{"damage", "shortage", "late_delivery", "unauthorized_charge", "other", "theft", ""} {
		for quote, real := range map[string]bool{"Two pallets arrived crushed": true, "ten pallets lost": false, "rushed": false, "": false} {
			for confidence, enough := range map[float64]bool{-1: false, 0: false, 0.69: false, 0.7: true, 1: true, 2: false, math.NaN(): false} {
				readings = append(readings, reading{
					claims: &triage.Claims{Category: category, QuotedClause: quote, Confidence: confidence},
					usable: real && enough && category != "theft" && category != "",
				})
			}
		}
	}
	earlier := triage.EarlierCase{ID: "case-1", InvoiceNumber: "INV-1"}
	tried := map[triage.Recommendation]int{}
	for _, sameNumber := range []triage.EarlierCase{{}, earlier} {
		for _, sameBooking := range []triage.EarlierCase{{}, earlier} {
			for _, invoice := range []int64{0, 100000, 200000} {
				for _, rate := range []int64{0, 100000} {
					for _, promised := range []time.Time{{}, date(10)} {
						for _, delivered := range []*time.Time{nil, dateOrNil(10), dateOrNil(11)} {
							for _, text := range []string{"", report} {
								for _, r := range readings {
									in := triage.Input{
										InvoiceCents: invoice, AgreedRateCents: rate,
										PromisedDeliveryOn: promised, DeliveredOn: delivered,
										SameNumber: sameNumber, SameBooking: sameBooking,
										ExceptionReport: text, Claims: r.claims, ExtractionFailure: r.failure,
									}
									got := rules.Assess(in)
									tried[got.Recommendation]++

									complete := invoice > 0 && rate > 0 && !promised.IsZero() && delivered != nil
									noReport := text == "" && r.claims == nil && r.failure == ""
									if got.Recommendation == "approve" && !(complete && len(got.Flags) == 0 && noReport) {
										t.Fatalf("approved without clean, complete evidence: %+v, claims %+v", in, r.claims)
									}
									if got.Recommendation == "dispute" && sameNumber.ID == "" {
										if !complete {
											t.Fatalf("disputed on missing evidence: %+v", in)
										}
										if !noReport && !(text != "" && r.usable) {
											t.Fatalf("disputed on an unusable extraction: %+v, claims %+v", in, r.claims)
										}
									}
									if sameNumber.ID != "" && got.Recommendation != "dispute" {
										t.Fatalf("want an exact duplicate disputed, got %+v for %+v", got, in)
									}
									if got.Reason == "" {
										t.Fatalf("no reason: %+v", in)
									}

									gaveUp := rules.GiveUp(&in, "It failed.")
									wantGivenUp := triage.ManualReview
									if sameNumber.ID != "" {
										wantGivenUp = triage.Dispute
									}
									if gaveUp.Recommendation != wantGivenUp || !strings.HasSuffix(gaveUp.Reason, "It failed.") {
										t.Fatalf("after giving up: want %s, got %+v for %+v", wantGivenUp, gaveUp, in)
									}
									if !gaveUp.RulesChecked || !reflect.DeepEqual(gaveUp.Flags, got.Flags) {
										t.Fatalf("after giving up: want the flags %+v kept, got %+v", got.Flags, gaveUp)
									}
									if text != "" && (gaveUp.Extraction == nil || gaveUp.Extraction.FailureReason == "") {
										t.Fatalf("after giving up: want the report shown as unread, got %+v", gaveUp.Extraction)
									}
								}
							}
						}
					}
				}
			}
		}
	}
	if len(tried) != 3 || tried["approve"] == 0 || tried["dispute"] == 0 || tried["manual_review"] == 0 {
		t.Errorf("want all three recommendations to occur, got %v", tried)
	}
}

func TestQuoteSpanFindsTheOriginalWords(t *testing.T) {
	tests := []struct {
		name, report, quote, want string
		found                     bool
	}{
		{"exact", "Two pallets were crushed on arrival.", "pallets were crushed", "pallets were crushed", true},
		{"case differs", "Two Pallets WERE crushed.", "pallets were crushed", "Pallets WERE crushed", true},
		{"spacing differs", "Two pallets \n  were   crushed.", "pallets were crushed", "pallets \n  were   crushed", true},
		{"spacing in the quote differs", "Two pallets were crushed.", "pallets   were\tcrushed", "pallets were crushed", true},
		{"after multibyte text", "Überschreitung: Ärger — crushed box", "crushed box", "crushed box", true},
		{"ends in a replacement character", "Box crushed \uFFFD today", "crushed \uFFFD", "crushed \uFFFD", true},
		{"ends in a byte that is not text", "Box crushed \xff today", "crushed \uFFFD", "crushed \xff", true},
		{"later occurrence when the first splits a word", "scarred, then a car hit it", "car", "car", true},
		{"not a whole word", "The cartons arrived", "cart", "", false},
		{"absent", "All fine.", "crushed", "", false},
		{"empty quote", "All fine.", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start, end, found := triage.QuoteSpan(tt.report, tt.quote)
			if found != tt.found {
				t.Fatalf("found = %v, want %v", found, tt.found)
			}
			if found && tt.report[start:end] != tt.want {
				t.Errorf("span = %q, want %q", tt.report[start:end], tt.want)
			}
		})
	}
}
