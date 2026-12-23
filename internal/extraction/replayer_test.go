package extraction_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dinailman/claimflow-go/evals"
	"github.com/dinailman/claimflow-go/internal/backoff"
	"github.com/dinailman/claimflow-go/internal/eval"
	"github.com/dinailman/claimflow-go/internal/extraction"
)

func recordings(t *testing.T) []extraction.Recording {
	t.Helper()
	files, err := evals.FS.ReadDir("recordings")
	if err != nil {
		t.Fatal(err)
	}
	var all []extraction.Recording
	for _, f := range files {
		b, err := evals.FS.ReadFile("recordings/" + f.Name())
		if err != nil {
			t.Fatal(err)
		}
		var r extraction.Recording
		if err := json.Unmarshal(b, &r); err != nil {
			t.Fatal(err)
		}
		all = append(all, r)
	}
	return all
}

func report(t *testing.T, caseID string) string {
	t.Helper()
	f, err := evals.FS.Open("scored.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cases, err := eval.ParseCases(f, "scored.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if c.ID == caseID {
			return string(c.Report)
		}
	}
	t.Fatalf("no case %s", caseID)
	return ""
}

func TestReplayerAnswersFromTheRecordingOfThatReport(t *testing.T) {
	r := extraction.NewReplayer("gemini-3.5-flash-lite", recordings(t), nil)

	claims, err := r.Extract(context.Background(), extraction.Request{Report: report(t, "damage-count-is-right")})

	if err != nil {
		t.Fatal(err)
	}
	if claims.Category != "damage" || !strings.Contains(claims.QuotedClause, "cracked housing") {
		t.Errorf("want the recorded damage reading, got %+v", claims)
	}
}

// Guessing would show a visitor an answer that no model gave.
func TestReplayerFailsForAReportItHasNoRecordingFor(t *testing.T) {
	r := extraction.NewReplayer("gemini-3.5-flash-lite", recordings(t), nil)

	_, err := r.Extract(context.Background(), extraction.Request{Report: "Two pallets arrived crushed."})

	if err == nil {
		t.Fatal("want an error for a report that was never recorded")
	}
	if !backoff.IsPermanent(err) {
		t.Errorf("trying again cannot help, so want a permanent error, got %v", err)
	}
}

func TestReplayerFailsForARecordingThatNoLongerMatchesThePrompt(t *testing.T) {
	all := recordings(t)
	for i := range all {
		all[i].Fingerprint = "of-an-older-prompt"
	}

	_, err := extraction.NewReplayer("gemini-3.5-flash-lite", all, nil).Extract(context.Background(), extraction.Request{Report: report(t, "damage-count-is-right")})

	if err == nil || !strings.Contains(err.Error(), "stale") {
		t.Errorf("want a stale recording to be refused, got %v", err)
	}
}

func TestReplayerSimulatesATimeoutAndSaysSo(t *testing.T) {
	timedOut := report(t, "shortage-tally-sheet")
	r := extraction.NewReplayer("gemini-3.5-flash-lite", recordings(t), []string{timedOut})

	_, err := r.Extract(context.Background(), extraction.Request{Report: timedOut})

	if err == nil {
		t.Fatal("want a failure")
	}
	if reason := extraction.FailureReason(err); !strings.Contains(reason, "Simulated") || !strings.Contains(reason, "too long") {
		t.Errorf("want the reason to say that it is simulated and what happened, got %q", reason)
	}
	if !backoff.IsPermanent(err) {
		t.Errorf("a demo case must not wait for retries, got %v", err)
	}
}
