package extraction

import (
	"context"
	"regexp"
	"strings"

	"github.com/dinailman/claimflow-go/internal/triage"
)

// Fake looks for keywords instead of asking a model, so that the service runs locally
// without an API key. The same report always gives the same claims.
//
// It is only a stand-in. It misreads anything beyond simple wording ("not damaged" is
// damage to it), its confidence is a constant, and its results say nothing about how well
// a real model reads reports.
type Fake struct{}

const fakeConfidence = 0.9

// The first match wins, so the order is fixed here rather than in a map.
var fakeKeywords = []struct {
	category triage.Category
	pattern  *regexp.Regexp
}{
	{triage.Damage, regexp.MustCompile(`(?i)\b(damaged?|crushed|broken|torn)\b`)},
	{triage.Shortage, regexp.MustCompile(`(?i)\b(missing|shortage|short)\b`)},
	{triage.UnauthorizedCharge, regexp.MustCompile(`(?i)\b(unauthori[sz]ed|not authori[sz]ed|never agreed)\b`)},
	{triage.Late, regexp.MustCompile(`(?i)\b(late|delayed|delay)\b`)},
}

var sentenceEnd = regexp.MustCompile(`[.!?]\s+|\n+`)

// Extract quotes the first sentence that contains a keyword, or the first sentence of a
// report that contains none.
func (Fake) Extract(_ context.Context, report string) (triage.Claims, error) {
	sentences := sentenceEnd.Split(strings.TrimSpace(report), -1)
	for _, k := range fakeKeywords {
		for _, sentence := range sentences {
			if k.pattern.MatchString(sentence) {
				return fakeClaims(k.category, sentence), nil
			}
		}
	}
	return fakeClaims(triage.Other, sentences[0]), nil
}

func fakeClaims(category triage.Category, quote string) triage.Claims {
	return triage.Claims{Category: string(category), QuotedClause: strings.TrimSpace(quote), Confidence: fakeConfidence}
}
