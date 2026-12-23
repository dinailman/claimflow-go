package web

import (
	"fmt"
	"html/template"
	"math"
	"strings"
	"time"

	"github.com/dinailman/claimflow-go/internal/demo"
	"github.com/dinailman/claimflow-go/internal/extraction"
	"github.com/dinailman/claimflow-go/internal/store"
	"github.com/dinailman/claimflow-go/internal/triage"
)

var funcs = template.FuncMap{
	"dollars":        dollars,
	"microDollars":   microDollars,
	"status":         statusLabel,
	"statusGlyph":    statusGlyph,
	"recommendation": recommendationLabel,
	"category":       categoryLabel,
	"flagTitle":      flagTitle,
	"flagText":       flagText,
	"percent":        percent,
	"when":           when,
	"event":          eventLabel,
	"actor":          actorLabel,
	"difference":     difference,
	"outcome":        outcomeLabel,
	"callLabel":      callLabel,
	"maxReason":      func() int { return store.MaxReasonLength },
	"noModelAsked":   func() string { return extraction.NoModelAsked },
	"evalResultsURL": func() string { return demo.EvalResultsURL },
}

// dollars formats integer cents without going through floating point.
func dollars(cents int64) string {
	sign := ""
	// Negating the smallest int64 would overflow, so work with an unsigned value.
	abs := uint64(cents)
	if cents < 0 {
		sign, abs = "-", -uint64(cents)
	}
	return fmt.Sprintf("%s$%s.%02d", sign, groupThousands(abs/100), abs%100)
}

// microDollars formats millionths of a dollar. Model costs are fractions of a cent, so
// it keeps at least four decimals and drops zeros beyond that.
func microDollars(micro int64) string {
	whole, frac := micro/1_000_000, fmt.Sprintf("%06d", micro%1_000_000)
	frac = strings.TrimRight(frac, "0")
	for len(frac) < 4 {
		frac += "0"
	}
	return fmt.Sprintf("$%s.%s", groupThousands(uint64(whole)), frac)
}

func groupThousands(n uint64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func statusLabel(s store.Status) string {
	switch s {
	case store.PendingTriage:
		return "Waiting for triage"
	case store.Triaging:
		return "Being triaged"
	case store.AwaitingDecision:
		return "Awaiting decision"
	case store.Approved:
		return "Approved"
	case store.Disputed:
		return "Disputed"
	}
	return string(s)
}

// statusGlyph is decoration beside the words, so that a status never relies on colour.
func statusGlyph(s store.Status) string {
	switch s {
	case store.PendingTriage:
		return "…"
	case store.Triaging:
		return "↻"
	case store.AwaitingDecision:
		return "?"
	case store.Approved:
		return "✓"
	case store.Disputed:
		return "✕"
	}
	return ""
}

func recommendationLabel(r triage.Recommendation) string {
	switch r {
	case triage.Approve:
		return "Approve"
	case triage.Dispute:
		return "Dispute"
	case triage.ManualReview:
		return "Manual review"
	}
	return "None yet"
}

func categoryLabel(c triage.Category) string {
	switch c {
	case triage.Damage:
		return "Damage"
	case triage.Shortage:
		return "Shortage"
	case triage.Late:
		return "Late delivery"
	case triage.UnauthorizedCharge:
		return "Unauthorized charge"
	case triage.Other:
		return "Other"
	}
	return string(c)
}

func flagTitle(k triage.FlagKind) string {
	switch k {
	case triage.ExactDuplicate:
		return "Exact duplicate"
	case triage.SuspectedDuplicate:
		return "Suspected duplicate"
	case triage.Overcharge:
		return "Overcharge"
	case triage.LateDelivery:
		return "Late delivery"
	case triage.DeliveryUnconfirmed:
		return "Unconfirmed delivery"
	}
	return string(k)
}

// flagText says what was compared, using the values the rule saw.
func flagText(f triage.Flag) string {
	d := f.Detail
	switch f.Kind {
	case triage.ExactDuplicate:
		return fmt.Sprintf("This carrier already sent an invoice numbered %s.", d.EarlierInvoiceNumber)
	case triage.SuspectedDuplicate:
		return fmt.Sprintf("This booking was already invoiced as %s. It may be a legitimate extra charge.", d.EarlierInvoiceNumber)
	case triage.Overcharge:
		return fmt.Sprintf("Invoiced %s against an agreed rate of %s.", dollars(d.InvoiceCents), dollars(d.AgreedRateCents))
	case triage.LateDelivery:
		return fmt.Sprintf("Promised %s, delivered %s.", d.PromisedDeliveryOn, d.DeliveredOn)
	case triage.DeliveryUnconfirmed:
		return fmt.Sprintf("Promised %s, but no delivery is recorded.", d.PromisedDeliveryOn)
	}
	return ""
}

func percent(confidence float64) string {
	return fmt.Sprintf("%d%%", int(math.Round(confidence*100)))
}

func when(t time.Time) string { return t.UTC().Format("2 Jan 2006, 15:04 UTC") }

func eventLabel(kind string) string {
	switch kind {
	case "submitted":
		return "Submitted"
	case "triage_started":
		return "Triage started"
	case "triage_completed":
		return "Triage completed"
	case "decided":
		return "Decided"
	}
	return kind
}

// actorLabel turns the stored actor into words. Reviewers are stored as "reviewer:name".
func actorLabel(actor string) string {
	switch name, isReviewer := strings.CutPrefix(actor, "reviewer:"); {
	case isReviewer:
		return "Reviewer " + name
	case actor == "worker":
		return "Triage worker"
	case actor == "api":
		return "the API"
	}
	return actor
}

func difference(cents int64) string {
	switch {
	case cents > 0:
		return dollars(cents) + " over the agreed rate"
	case cents < 0:
		return dollars(-cents) + " under the agreed rate"
	}
	return "Matches the agreed rate"
}

func outcomeLabel(o string) string { return strings.ReplaceAll(o, "_", " ") }

// callLabel says what answered a request in the usage table. A replayed or simulated
// answer is never presented as a live call.
func callLabel(c store.LLMCall) string {
	switch {
	case c.Provider == extraction.ProviderRecorded && c.RecordedAt != nil:
		return extraction.RecordedSource(c.Model, *c.RecordedAt)
	case c.Provider == extraction.ProviderSimulated:
		return "Simulated. " + extraction.NoModelAsked
	}
	return c.Provider + " " + c.Model
}
