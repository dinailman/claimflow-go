package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dinailman/claimflow-go/internal/apptest"
)

// The answers here are made up to test the runner. They say nothing about a real model, so
// they only ever reach a temporary directory and never evals/.
var (
	readsCrushed = apptest.GeminiSays(`{"quoted_clause": "Two boxes arrived crushed", "category": "damage", "confidence": 0.9}`)
	readsMissing = apptest.GeminiSays(`{"quoted_clause": "One box is missing", "category": "shortage", "confidence": 0.9}`)
	readsFine    = apptest.GeminiSays(`{"quoted_clause": "Everything is fine", "category": "other", "confidence": 0.9}`)
	limited      = apptest.GeminiBody(http.StatusTooManyRequests, `{}`)
	down         = apptest.GeminiBody(http.StatusServiceUnavailable, `{}`)
)

// evals is a directory like evals/, holding the synthetic cases.
type evals struct {
	t   *testing.T
	dir string
}

type outcome struct {
	report, logs string
	err          error
}

func newEvals(t *testing.T) evals {
	t.Helper()
	cases, err := os.ReadFile("testdata/synthetic-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	e := evals{t: t, dir: t.TempDir()}
	e.write("scored.json", string(cases))
	return e
}

func (e evals) write(name, content string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.dir, name), []byte(content), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e evals) read(name string) string {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.dir, name))
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

func (e evals) replace(name, old, new string) {
	e.t.Helper()
	before := e.read(name)
	if !strings.Contains(before, old) {
		e.t.Fatalf("%s does not contain %q", name, old)
	}
	e.write(name, strings.ReplaceAll(before, old, new))
}

func (e evals) run(ctx context.Context, env apptest.Env, args ...string) outcome {
	e.t.Helper()
	var report, logs bytes.Buffer
	err := run(ctx, append(args, "-dir", e.dir), func(name string) string { return env[name] }, &report, &logs)
	for _, text := range []string{report.String(), logs.String(), errorText(err)} {
		if strings.Contains(text, apptest.GeminiKey) {
			e.t.Error("the API key was printed")
		}
	}
	return outcome{report.String(), logs.String(), err}
}

func (e evals) live(stub *apptest.GeminiStub, args ...string) outcome {
	e.t.Helper()
	return e.run(context.Background(), stub.Env(nil), append([]string{"live", "-pace", "1ms"}, args...)...)
}

// replay has no key and no address, so it could not reach a model.
func (e evals) replay(args ...string) outcome {
	e.t.Helper()
	return e.run(context.Background(), nil, append([]string{"replay"}, args...)...)
}

func (e evals) recorded() evals {
	e.t.Helper()
	if got := e.live(apptest.StubGemini(e.t, readsCrushed, readsMissing, readsFine)); got.err != nil {
		e.t.Fatal(got.err)
	}
	return e
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func wantText(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("want %q in:\n%s", part, text)
		}
	}
}

func TestReplayGivesTheLiveScoresWithoutAKey(t *testing.T) {
	e := newEvals(t)

	live := e.live(apptest.StubGemini(t, readsCrushed, readsMissing, readsFine))
	replay := e.replay()

	if live.err != nil || replay.err != nil {
		t.Fatalf("live: %v, replay: %v", live.err, replay.err)
	}
	if live.report != replay.report || e.read("results.md") != live.report {
		t.Errorf("want one report from live, replay and results.md, got live:\n%s\nreplay:\n%s", live.report, replay.report)
	}
	// The stub reports 800 input and 51 output tokens, which cost 368 millionths of a dollar.
	wantText(t, live.report, "`gemini-3.5-flash-lite`", time.Now().UTC().Format(time.DateOnly), "small sample",
		"| Valid output | 3 of 3 (100%) |", "| Category right | 3 of 3 (100%) |", "| Recommendation right | 3 of 3 (100%) |",
		"| Fell back to manual review | 0 of 3 (0%) |", "p50", "p95", "| Estimated cost per case | $0.000368 |", "None.")
}

func TestReportListsEveryMiss(t *testing.T) {
	for name, tt := range map[string]struct {
		answer apptest.GeminiReply // about the first case
		want   []string
	}{
		"wrong category": {
			apptest.GeminiSays(`{"quoted_clause": "Two boxes arrived crushed", "category": "late_delivery", "confidence": 0.9}`),
			[]string{"| Category right | 2 of 3 (67%) |", "| Category | `damage` | `late_delivery` | **wrong** |",
				"| `Two boxes arrived crushed` | right |", "| Recommendation | `dispute` | `manual_review` | **wrong** |"},
		},
		"verified quote that shows nothing": {
			apptest.GeminiSays(`{"quoted_clause": "Synthetic report one.", "category": "damage", "confidence": 0.9}`),
			[]string{"| Category right | 3 of 3 (100%) |", "it occurs in the report | 3 of 3 (100%) |", "it shows the problem | 2 of 3 (67%) |",
				"| Quote | contains `crushed` | `Synthetic report one.` | **wrong** |", "| Recommendation right | 3 of 3 (100%) |"},
		},
		"invented quote, which must not support a dispute": {
			apptest.GeminiSays(`{"quoted_clause": "Nine boxes were | crushed", "category": "damage", "confidence": 0.9}`),
			[]string{"it occurs in the report | 2 of 3 (67%) |", "it shows the problem | 2 of 3 (67%) |",
				"`Nine boxes were \\| crushed` (not in the report) | **wrong** |", "| Fell back to manual review | 1 of 3 (33%) |", "`manual_review` | **wrong** |"},
		},
		"low confidence": {
			apptest.GeminiSays(`{"quoted_clause": "crushed", "category": "damage", "confidence": 0.3}`),
			[]string{"| Category right | 3 of 3 (100%) |", "| Fell back to manual review | 1 of 3 (33%) |", "Confidence 0.30"},
		},
		"output in the wrong shape": {
			apptest.GeminiSays(`I think it is damage.`),
			[]string{"| Valid output | 2 of 3 (67%) |", "| Category right | 2 of 3 (67%) |", "| Fell back to manual review | 1 of 3 (33%) |",
				"| Category | `damage` | none | **wrong** |", "not in the required format"},
		},
		"refusal": {
			apptest.GeminiStops("SAFETY", ""),
			[]string{"| Valid output | 2 of 3 (67%) |", "The model refused to read the report."},
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEvals(t)
			got := e.live(apptest.StubGemini(t, tt.answer, readsMissing, readsFine))
			if got.err != nil {
				t.Fatal(got.err)
			}
			wantText(t, got.report, append(tt.want, "### synthetic-crushed")...)
			if n := strings.Count(got.report, "\n### "); n != 1 {
				t.Errorf("want one miss listed, got %d", n)
			}
			if replay := e.replay(); replay.err != nil || replay.report != got.report {
				t.Errorf("want replay to give the same report, got error %v and:\n%s", replay.err, replay.report)
			}
		})
	}
}

func TestRateLimitsSlowTheRunAndAreNotMisses(t *testing.T) {
	stub := apptest.StubGemini(t, readsCrushed, limited, limited, limited, readsMissing, readsFine)
	e := newEvals(t)

	started := time.Now()
	got := e.run(context.Background(), stub.Env(nil), "live", "-pace", "50ms")

	if got.err != nil {
		t.Fatal(got.err)
	}
	// Six requests at the starting pace would take 250ms. The pace doubles three times.
	if took := time.Since(started); took < 600*time.Millisecond {
		t.Errorf("want the run slowed down, it took %v", took)
	}
	wantText(t, got.report, "| Valid output | 3 of 3 (100%) |", "| Category right | 3 of 3 (100%) |")
	wantText(t, got.logs, "rate limited")
}

func TestExhaustedQuotaStopsTheRunAndTheNextOneContinues(t *testing.T) {
	e := newEvals(t)
	first := e.live(apptest.StubGemini(t, readsCrushed, limited))
	wantText(t, errorText(first.err), "synthetic-missing", "quota", "run this again")
	if first.report != "" {
		t.Error("want no scores for an unfinished run")
	}
	if got := e.replay(); got.err == nil {
		t.Error("want replay to refuse an unfinished run")
	}
	saved := e.read("recordings/synthetic-crushed.json")

	stub := apptest.StubGemini(t, readsMissing, readsFine)
	second := e.live(stub)

	if second.err != nil {
		t.Fatal(second.err)
	}
	if n := len(stub.Requests()); n != 2 {
		t.Errorf("want only the 2 unanswered cases asked, got %d requests", n)
	}
	if e.read("recordings/synthetic-crushed.json") != saved {
		t.Error("the recording of the first run was replaced")
	}
	wantText(t, second.logs, "1 of 3 cases have a current recording, 2 to ask")
}

func TestInterruptionKeepsWhatWasAnswered(t *testing.T) {
	e := newEvals(t)
	ctx, interrupt := context.WithCancel(context.Background())
	stub := apptest.StubGemini(t, readsCrushed, func(http.ResponseWriter, *http.Request) {
		interrupt()
		<-ctx.Done()
		panic(http.ErrAbortHandler)
	})

	got := e.run(ctx, stub.Env(nil), "live", "-pace", "1ms")

	if !errors.Is(got.err, context.Canceled) {
		t.Errorf("want the run interrupted, got %v", got.err)
	}
	if got := e.live(apptest.StubGemini(t, readsMissing, readsFine)); got.err != nil {
		t.Errorf("want the next run to finish the rest, got %v", got.err)
	}
}

func TestFinishedRunAsksNothing(t *testing.T) {
	e := newEvals(t).recorded()
	stub := apptest.StubGemini(t, down)
	if got := e.live(stub); got.err != nil || len(stub.Requests()) != 0 {
		t.Errorf("want no requests and no error, got %d and %v", len(stub.Requests()), got.err)
	}
}

func TestTemporaryFailuresAreRepeated(t *testing.T) {
	got := newEvals(t).live(apptest.StubGemini(t, down, apptest.GeminiDisconnects, readsCrushed, readsMissing, readsFine))
	if got.err != nil {
		t.Fatal(got.err)
	}
	wantText(t, got.report, "| Category right | 3 of 3 (100%) |")
}

func TestCaseWithoutAnAnswerDoesNotHoldUpTheOthers(t *testing.T) {
	e := newEvals(t)
	got := e.live(apptest.StubGemini(t, down, down, down, readsMissing, readsFine))
	wantText(t, errorText(got.err), "1 cases got no answer")
	e.read("recordings/synthetic-fine.json")
}

func TestOutageStopsTheRun(t *testing.T) {
	stub := apptest.StubGemini(t, down)
	got := newEvals(t).live(stub)
	wantText(t, errorText(got.err), "seems to be down")
	if n := len(stub.Requests()); n != 6 {
		t.Errorf("want 3 attempts for each of 2 cases, got %d", n)
	}
}

func TestRejectedKeyStopsTheRunAtOnce(t *testing.T) {
	stub := apptest.StubGemini(t, apptest.GeminiBody(http.StatusForbidden, `{}`))
	got := newEvals(t).live(stub)
	wantText(t, errorText(got.err), "HTTP 403")
	if n := len(stub.Requests()); n != 1 {
		t.Errorf("want 1 request, got %d", n)
	}
}

func TestLiveRunNeedsAKeyInTheEnvironment(t *testing.T) {
	stub := apptest.StubGemini(t, readsCrushed)
	got := newEvals(t).run(context.Background(), stub.Env(apptest.Env{"GEMINI_API_KEY": ""}), "live")
	wantText(t, errorText(got.err), "GEMINI_API_KEY")
	if len(stub.Requests()) != 0 {
		t.Error("a request was sent without a key")
	}
}

func TestWorstCaseCostIsPrintedBeforeTheFirstRequest(t *testing.T) {
	stub := apptest.StubGemini(t, apptest.GeminiBody(http.StatusForbidden, `{}`))
	got := newEvals(t).live(stub)
	before, _, _ := strings.Cut(got.logs, "synthetic-crushed")
	wantText(t, before, "worst-case cost at list price: $0.0")
}

func TestReplayWithoutAnyRecordingAsksForALiveRun(t *testing.T) {
	got := newEvals(t).replay()
	wantText(t, errorText(got.err), "a live run is needed")
	if got.report != "" {
		t.Error("want no scores")
	}
}

func TestReplayRefusesRecordingsThatDoNotMatch(t *testing.T) {
	const recording = "recordings/synthetic-missing.json"
	for name, tt := range map[string]struct {
		change func(evals)
		env    apptest.Env
		want   string
	}{
		"missing": {change: func(e evals) {
			if err := os.Remove(filepath.Join(e.dir, recording)); err != nil {
				e.t.Fatal(err)
			}
		}, want: "synthetic-missing: the model has not been asked"},
		"case text changed": {change: func(e evals) { e.replace("scored.json", "One box is missing", "One crate is missing") },
			want: "synthetic-missing: the recording is stale: the text"},
		"prompt changed": {change: func(e evals) { e.replace(recording, `"fingerprint": "`, `"fingerprint": "0`) },
			want: "synthetic-missing: the recording is stale: the prompt"},
		"model changed": {change: func(evals) {}, env: apptest.Env{"GEMINI_MODEL": "gemini-3.1-flash-lite"},
			want: "synthetic-missing: the recording is stale: it is of the model"},
		"no response": {change: func(e evals) { e.replace(recording, `"response"`, `"lost"`) },
			want: "synthetic-missing: the recording holds no response"},
		"cut short": {change: func(e evals) { e.write(recording, e.read(recording)[:40]) },
			want: "synthetic-missing: the recording is damaged"},
		"case removed": {change: func(e evals) { e.write("recordings/synthetic-gone.json", "{}") },
			want: "synthetic-gone: there is a recording but no such case"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEvals(t).recorded()
			tt.change(e)
			got := e.run(context.Background(), tt.env, "replay")
			wantText(t, errorText(got.err), tt.want)
			if got.report != "" {
				t.Error("want no scores")
			}
		})
	}
}

func TestStaleRecordingIsReplacedOnlyByAResponse(t *testing.T) {
	e := newEvals(t).recorded()
	e.replace("scored.json", "One box is missing", "Now one box is missing")
	before := e.read("recordings/synthetic-missing.json")

	if got := e.live(apptest.StubGemini(t, down)); got.err == nil {
		t.Error("want an error for the unanswered case")
	}
	if e.read("recordings/synthetic-missing.json") != before {
		t.Error("a failure replaced the recording")
	}
	stub := apptest.StubGemini(t, readsMissing)
	if got := e.live(stub); got.err != nil || len(stub.Requests()) != 1 {
		t.Errorf("want the stale case asked again, got %d requests and %v", len(stub.Requests()), got.err)
	}
}

func TestReplayFailsBelowTheMinimumAccuracy(t *testing.T) {
	e := newEvals(t)
	if got := e.live(apptest.StubGemini(t, readsCrushed, readsMissing, apptest.GeminiSays(`{"quoted_clause": "is fine", "category": "damage", "confidence": 0.9}`))); got.err != nil {
		t.Fatal(got.err)
	}
	if got := e.replay("-min-category-accuracy", "0.6"); got.err != nil {
		t.Errorf("2 of 3 is above 60%%, got %v", got.err)
	}
	wantText(t, errorText(e.replay("-min-category-accuracy", "0.7").err), "66.7%, below the minimum of 70.0%")
}

func TestReplayRefusesResultsThatAreOutOfDate(t *testing.T) {
	e := newEvals(t).recorded()
	e.write("results.md", "better scores")
	wantText(t, errorText(e.replay().err), "results.md does not show these scores")
	if got := e.replay("-update"); got.err != nil {
		t.Fatal(got.err)
	}
	if got := e.replay(); got.err != nil {
		t.Errorf("want the results up to date again, got %v", got.err)
	}
}

func TestPracticeRunsAreKeptApartFromTheScores(t *testing.T) {
	e := newEvals(t)
	e.write("practice.json", e.read("scored.json"))
	got := e.live(apptest.StubGemini(t, readsCrushed, readsMissing, readsFine), "-practice")
	if got.err != nil {
		t.Fatal(got.err)
	}
	wantText(t, got.report, "| Category right | 3 of 3 (100%) |")
	wantText(t, errorText(e.replay().err), "a live run is needed")
	if _, err := os.Stat(filepath.Join(e.dir, "results.md")); err == nil {
		t.Error("a practice run wrote the published results")
	}
}
