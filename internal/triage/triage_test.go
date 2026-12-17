package triage_test

import (
	"testing"

	"github.com/dinailman/claimflow-go/internal/triage"
)

func TestAssess(t *testing.T) {
	tests := []struct {
		name string
		in   triage.Input
		want triage.Result
	}{
		{
			"no exception report",
			triage.Input{},
			triage.Result{Recommendation: "approve", Reason: "No rule flags and no exception report."},
		},
		{
			"exception report",
			triage.Input{ExceptionReport: "Two pallets arrived crushed."},
			triage.Result{Recommendation: "manual_review", Reason: "The exception report has not been read automatically."},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := triage.Assess(tt.in); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}
