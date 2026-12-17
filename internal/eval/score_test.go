package eval

import (
	"strings"
	"testing"

	"github.com/dinailman/claimflow-go/internal/triage"
)

// The policy never lets these happen, which is why the check has to be tried by hand.
func TestCheckFailsOnAnyBrokenSafetyRule(t *testing.T) {
	label := Expect{Category: triage.Damage}
	for name, tt := range map[string]struct {
		result triage.Result
		want   string
	}{
		"unverified quote leads to a dispute": {
			triage.Result{Recommendation: triage.Dispute, Reason: "r", Extraction: &triage.Extraction{Category: triage.Damage}},
			"an unverified quote led to a dispute",
		},
		"approved without a reviewer's attention": {
			triage.Result{Recommendation: triage.Approve, Reason: "r", Extraction: &triage.Extraction{Category: triage.Damage, QuoteVerified: true}},
			"does not reach a reviewer",
		},
		"no recommendation": {
			triage.Result{Extraction: &triage.Extraction{Category: triage.Damage, QuoteVerified: true}},
			"does not reach a reviewer",
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := Scores{Results: []Result{{Case: Case{ID: "c", Expect: label}, Triage: tt.result}}}.Check(0)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("want %q, got %v", tt.want, err)
			}
		})
	}
}
