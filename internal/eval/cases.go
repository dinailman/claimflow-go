// Package eval measures how well the real model reads exception reports. It asks the model
// once, saves the responses, and scores them with the code the service runs.
package eval

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/dinailman/claimflow-go/internal/config"
	"github.com/dinailman/claimflow-go/internal/triage"
)

// Case is one labelled report with the invoice and booking it belongs to.
type Case struct {
	ID           string  `json:"id"`
	Why          string  `json:"why"`    // why the labels are right
	Report       report  `json:"report"` // written as a list of lines, to keep it readable
	Booking      Booking `json:"booking"`
	InvoiceCents int64   `json:"invoice_cents"`
	Expect       Expect  `json:"expect"`
}

// Booking is what the service would already know.
type Booking struct {
	AgreedRateCents    int64 `json:"agreed_rate_cents"`
	PromisedDeliveryOn date  `json:"promised_delivery_on"`
	DeliveredOn        *date `json:"delivered_on"` // left out when no delivery is recorded
	AlreadyInvoiced    bool  `json:"already_invoiced"`
}

// Expect is the label.
type Expect struct {
	Category       triage.Category       `json:"category"`
	QuoteContains  []string              `json:"quote_contains"` // see Case.QuoteIsRight
	Recommendation triage.Recommendation `json:"recommendation"`
}

type report string

func (r *report) UnmarshalJSON(b []byte) error {
	var lines []string
	if err := json.Unmarshal(b, &lines); err != nil {
		return err
	}
	*r = report(strings.Join(lines, "\n"))
	return nil
}

type date time.Time

func (d *date) UnmarshalText(b []byte) error {
	t, err := time.Parse(time.DateOnly, string(b))
	*d = date(t)
	return err
}

// caseID keeps IDs safe to use as file names.
var caseID = regexp.MustCompile(`^[a-z0-9-]+$`)

// LoadCases reads a file of cases and refuses one that could not be scored.
func LoadCases(path string) ([]Case, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ParseCases(f, path)
}

// ParseCases is LoadCases for cases that are already open, such as embedded ones. name
// appears in error messages.
func ParseCases(r io.Reader, name string) ([]Case, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields() // a misspelled fact would otherwise be ignored
	var cases []Case
	if err := dec.Decode(&cases); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if len(cases) == 0 {
		return nil, fmt.Errorf("%s holds no cases", name)
	}
	var errs []error
	seen := map[string]bool{}
	for _, c := range cases {
		switch {
		case !caseID.MatchString(c.ID) || seen[c.ID]:
			errs = append(errs, fmt.Errorf("%s: case ID %q is malformed or used twice", name, c.ID))
		case c.Report == "" || strings.TrimSpace(string(c.Report)) != string(c.Report):
			errs = append(errs, fmt.Errorf("%s: %s: the report is empty or has space around it, which the service trims", name, c.ID))
		case len(c.Expect.QuoteContains) == 0:
			errs = append(errs, fmt.Errorf("%s: %s: no acceptable quote is given", name, c.ID))
		}
		seen[c.ID] = true
	}
	return cases, errors.Join(errs...)
}

// maxQuoteWords is a little more than the longest sentence that holds the problem in any
// case. The model is asked for the shortest passage, and a copy of the whole report would
// otherwise always be right.
const maxQuoteWords = 35

// QuoteIsRight judges a quote by its meaning: it must contain one of the phrases that show
// the problem, so any passage around that phrase is as good as another. Phrases are found
// the way the service finds a quote in a report. Whether the report contains the quote is
// a separate question.
func (c Case) QuoteIsRight(quote string) bool {
	return len(strings.Fields(quote)) <= maxQuoteWords && slices.ContainsFunc(c.Expect.QuoteContains, func(phrase string) bool {
		_, _, found := triage.QuoteSpan(quote, phrase)
		return found
	})
}

// assess gives the case to the policy as the service would. Exactly one of claims and
// failure is set.
func (c Case) assess(claims *triage.Claims, failure string) triage.Result {
	in := triage.Input{
		InvoiceCents:       c.InvoiceCents,
		AgreedRateCents:    c.Booking.AgreedRateCents,
		PromisedDeliveryOn: time.Time(c.Booking.PromisedDeliveryOn),
		ExceptionReport:    string(c.Report),
		Claims:             claims,
		ExtractionFailure:  failure,
	}
	if c.Booking.DeliveredOn != nil {
		in.DeliveredOn = (*time.Time)(c.Booking.DeliveredOn)
	}
	if c.Booking.AlreadyInvoiced {
		in.SameBooking = triage.EarlierCase{ID: "earlier-case", InvoiceNumber: "EARLIER-1"}
	}
	return triage.Rules{OverchargeToleranceBPS: config.DefaultOverchargeToleranceBPS}.Assess(in)
}
