package eval

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/dinailman/claimflow-go/internal/triage"
)

func loadPublished(t *testing.T, name string) []Case {
	t.Helper()
	cases, err := LoadCases(filepath.Join("..", "..", "evals", name))
	if err != nil {
		t.Fatal(err)
	}
	return cases
}

func TestLabelsAreConsistentWithTheServiceItself(t *testing.T) {
	for _, file := range []string{"scored.json", "practice.json"} {
		for _, c := range loadPublished(t, file) {
			t.Run(c.ID, func(t *testing.T) {
				if c.Why == "" {
					t.Error("the labels need a justification")
				}
				if n := utf8.RuneCountInString(string(c.Report)); n > 2000 {
					t.Errorf("the service accepts 2000 characters by default, the report has %d", n)
				}
				for _, quote := range c.Expect.QuoteContains {
					perfect := triage.Claims{Category: string(c.Expect.Category), QuotedClause: quote, Confidence: 1}
					got := c.assess(&perfect, "")
					if !got.Extraction.Reliable() {
						t.Errorf("the policy would not rely on the quote %q: %+v", quote, got.Extraction)
					}
					if !c.QuoteIsRight(quote) {
						t.Errorf("the quote %q is not judged right", quote)
					}
					if got.Recommendation != c.Expect.Recommendation {
						t.Errorf("the policy recommends %s (%s), but the label says %s", got.Recommendation, got.Reason, c.Expect.Recommendation)
					}
				}
			})
		}
	}
}

func TestScoredCasesCoverEveryCategoryEqually(t *testing.T) {
	count := map[triage.Category]int{}
	for _, c := range loadPublished(t, "scored.json") {
		count[c.Expect.Category]++
	}
	for _, category := range []triage.Category{triage.Damage, triage.Shortage, triage.Late, triage.UnauthorizedCharge, triage.Other} {
		if count[category] != 5 {
			t.Errorf("want 5 scored cases for %s, got %d", category, count[category])
		}
	}
}

func TestPracticeCasesAreNotScored(t *testing.T) {
	practice := loadPublished(t, "practice.json")
	if len(practice) != 10 {
		t.Errorf("want 10 practice cases, got %d", len(practice))
	}
	usedBy := map[string]string{}
	for _, c := range append(practice, loadPublished(t, "scored.json")...) {
		text := strings.ToLower(strings.Join(strings.Fields(string(c.Report)), " "))
		if other, used := usedBy[text]; used {
			t.Errorf("%s and %s have the same report", c.ID, other)
		}
		usedBy[text] = c.ID
	}
}

func TestQuoteIsJudgedByWhatItSays(t *testing.T) {
	c := Case{Expect: Expect{QuoteContains: []string{"short 3 ctn", "only 45 came"}}}
	for quote, want := range map[string]bool{
		"short 3 ctn":                    true,
		"BOL 48, SHORT  3 ctn, sku 0713": true,
		"but only 45 came":               true,
		"BOL 48":                         false,
		"short 3 ctns":                   false, // part of a word
		"":                               false,
		"short 3 ctn " + strings.Repeat("and so ", 20): false, // not a short passage
	} {
		if got := c.QuoteIsRight(quote); got != want {
			t.Errorf("QuoteIsRight(%q) = %v, want %v", quote, got, want)
		}
	}
}
