package eval

import (
	"fmt"
	"strings"
	"time"

	"github.com/dinailman/claimflow-go/internal/triage"
)

// Markdown is the report to publish. It depends only on the cases and the recordings, so
// replaying them gives the same text again.
func (s Scores) Markdown() string {
	var b strings.Builder
	n := len(s.Results)
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	share := func(is func(Result) bool) string {
		k := s.count(is)
		return fmt.Sprintf("%d of %d (%.0f%%)", k, n, 100*float64(k)/float64(n))
	}

	line("# How well the model reads exception reports\n")
	line("- Model: `%s`", s.Model)
	line("- Asked on: %s", s.dates())
	line("- Prompt, schema and settings: `%s`\n", s.Fingerprint[:12])
	line("**This is a small sample.** It has %d synthetic cases, written for this project, so one case moves a percentage by %.0f points. It shows what the model gets wrong more than how often it would in real use.\n", n, 100/float64(n))

	line("| Measure | Result |")
	line("|---|---|")
	line("| Valid output | %s |", share(Result.validOutput))
	line("| Category right | %s |", share(Result.categoryRight))
	line("| Quote verified: it occurs in the report | %s |", share(Result.quoteVerified))
	line("| Quote right: verified, and it shows the problem | %s |", share(Result.quoteRight))
	line("| Recommendation right | %s |", share(Result.recommendationRight))
	line("| Fell back to manual review | %s |", share(Result.fellBack))
	line("| Latency, p50 | %s |", s.latency(50).Round(time.Millisecond))
	line("| Latency, p95 | %s |", s.latency(95).Round(time.Millisecond))
	line("| Estimated cost per case | %s |", microDollars(s.costMicroUSD()/int64(n)))
	line("| Estimated cost of all cases | %s |\n", microDollars(s.costMicroUSD()))

	line("How to read this:\n")
	line("- Every measure counts all %d cases. An answer that the service could not use is wrong in each of them.", n)
	line("- A quote is right if it contains one of the phrases listed for the case, as whole words and ignoring case and spacing, and is at most %d words long. So any short passage that shows the problem is accepted, not one exact string.", maxQuoteWords)
	line("- The recommendation comes from the fixed policy, not from the model. It can be right although the category is wrong.")
	line("- A case falls back when the policy cannot rely on the model's answer: it was unusable, its quote was not in the report, or its confidence was too low.")
	line("- Latency is that of the one request that was answered. Time spent waiting for rate limits or repeating a failed request is not in it.")
	line("- Cost is an estimate at list price, even on the free tier, for that same request.\n")

	line("## By category\n")
	line("| Expected category | Category right | Quote right | Recommendation right |")
	line("|---|---|---|---|")
	for _, category := range []triage.Category{triage.Damage, triage.Shortage, triage.Late, triage.UnauthorizedCharge, triage.Other} {
		of := s.only(category)
		if total := len(of.Results); total > 0 {
			line("| %s | %d of %d | %d of %d | %d of %d |", category, of.count(Result.categoryRight), total,
				of.count(Result.quoteRight), total, of.count(Result.recommendationRight), total)
		}
	}

	line("\n## Misses\n")
	if s.count(Result.missed) == 0 {
		line("None.")
	} else {
		line("%s had the wrong category, quote or recommendation.", share(Result.missed))
	}
	for _, r := range s.Results {
		if r.missed() {
			b.WriteString(r.markdown())
		}
	}
	return b.String()
}

func (r Result) markdown() string {
	var b strings.Builder
	mark := func(right bool) string {
		if right {
			return "right"
		}
		return "**wrong**"
	}
	got, want := r.Triage.Extraction, r.Case.Expect
	category, quote := code(string(got.Category)), code(got.QuotedClause)
	if !r.validOutput() {
		category, quote = "none", "none"
	} else if !r.quoteVerified() {
		quote += " (not in the report)"
	}
	var phrases []string
	for _, phrase := range want.QuoteContains {
		phrases = append(phrases, code(phrase))
	}
	fmt.Fprintf(&b, "\n### %s\n\n%s\n\n", r.Case.ID, r.Case.Why)
	b.WriteString("| | Expected | Actual | |\n|---|---|---|---|\n")
	fmt.Fprintf(&b, "| Category | %s | %s | %s |\n", code(string(want.Category)), category, mark(r.categoryRight()))
	fmt.Fprintf(&b, "| Quote | contains %s | %s | %s |\n", strings.Join(phrases, " or "), quote, mark(r.quoteRight()))
	fmt.Fprintf(&b, "| Recommendation | %s | %s | %s |\n\n", code(string(want.Recommendation)), code(string(r.Triage.Recommendation)), mark(r.recommendationRight()))
	if r.validOutput() {
		fmt.Fprintf(&b, "Confidence %.2f. ", got.Confidence)
	}
	fmt.Fprintf(&b, "Policy: %s\n", r.Triage.Reason)
	return b.String()
}

func (s Scores) only(category triage.Category) (of Scores) {
	for _, r := range s.Results {
		if r.Case.Expect.Category == category {
			of.Results = append(of.Results, r)
		}
	}
	return of
}

// dates is one day, or the first and last when the run took several.
func (s Scores) dates() string {
	first, last := s.Results[0].RecordedAt, s.Results[0].RecordedAt
	for _, r := range s.Results {
		if r.RecordedAt.Before(first) {
			first = r.RecordedAt
		}
		if r.RecordedAt.After(last) {
			last = r.RecordedAt
		}
	}
	from, to := first.UTC().Format(time.DateOnly), last.UTC().Format(time.DateOnly)
	if from == to {
		return from
	}
	return from + " to " + to
}

// code shows text from a model inside a table without letting it add markup of its own.
func code(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > 300 {
		text = string(r[:300]) + "..."
	}
	if text == "" {
		return "(empty)"
	}
	return "`" + strings.NewReplacer("`", "'", "|", `\|`).Replace(text) + "`"
}

// microDollars shows millionths of a dollar.
func microDollars(microUSD int64) string {
	return fmt.Sprintf("$%d.%06d", microUSD/1_000_000, microUSD%1_000_000)
}
