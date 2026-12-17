// Command evals measures how well the real model reads exception reports. "live" asks the
// model and saves its responses. "replay" scores the saved responses, without a key or a
// network. Both score with the same code.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/dinailman/claimflow-go/internal/config"
	"github.com/dinailman/claimflow-go/internal/eval"
	"github.com/dinailman/claimflow-go/internal/extraction"
)

const usage = "usage: evals live|replay [flags]; -h after either lists them"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "evals:", err)
		os.Exit(1)
	}
}

// run writes the report to stdout and progress to logs.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, logs io.Writer) error {
	if len(args) == 0 || args[0] != "live" && args[0] != "replay" {
		return errors.New(usage)
	}
	live := args[0] == "live"
	flags := flag.NewFlagSet("evals "+args[0], flag.ContinueOnError)
	flags.SetOutput(logs)
	dir := flags.String("dir", "evals", "directory with the cases, recordings and results")
	practice := flags.Bool("practice", false, "use the practice cases, for tuning the prompt; their results are printed and not saved")
	minAccuracy := flags.Float64("min-category-accuracy", 0, "fail below this share of right categories, from 0 to 1")
	var pace, timeout time.Duration
	var update bool
	if live {
		// Google publishes no free-tier limits for this model. This is under 10 a minute.
		flags.DurationVar(&pace, "pace", 7*time.Second, "time between the starts of two requests")
		flags.DurationVar(&timeout, "timeout", config.DefaultLLMTimeout, "time for one request")
	} else {
		flags.BoolVar(&update, "update", false, "write results.md again, after changing labels or the report but not the recordings")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	switch {
	case flags.NArg() > 0:
		return fmt.Errorf("unexpected argument %q; %s", flags.Arg(0), usage)
	case live && (pace <= 0 || timeout <= 0):
		return errors.New("-pace and -timeout must be greater than zero")
	case !(*minAccuracy >= 0 && *minAccuracy <= 1):
		return errors.New("-min-category-accuracy must be from 0 to 1")
	}

	casesFile, recordings := "scored.json", eval.Recordings(filepath.Join(*dir, "recordings"))
	if *practice {
		casesFile, recordings = "practice.json", eval.Recordings(filepath.Join(*dir, "practice-recordings"))
	}
	cases, err := eval.LoadCases(filepath.Join(*dir, casesFile))
	if err != nil {
		return err
	}
	gemini := config.LoadGemini(getenv)
	if live {
		if err := gemini.Check(); err != nil {
			return err
		}
		client, err := extraction.NewGemini(extraction.GeminiConfig{
			APIKey: gemini.APIKey, BaseURL: gemini.BaseURL, Model: gemini.Model, Timeout: timeout,
		})
		if err != nil {
			return fmt.Errorf("GEMINI_MODEL: %w", err)
		}
		err = eval.Live{Gemini: client, Model: gemini.Model, Recordings: recordings, Pace: pace, Log: logs}.Run(ctx, cases)
		if err != nil {
			return err
		}
	}

	scores, err := eval.Score(cases, recordings, gemini.Model)
	if err != nil {
		return err
	}
	report := scores.Markdown()
	if _, err := io.WriteString(stdout, report); err != nil {
		return err
	}
	if *minAccuracy == 0 {
		fmt.Fprintln(logs, "No minimum category accuracy is set.")
	}
	err = scores.Check(*minAccuracy)
	if *practice {
		return err
	}
	results := filepath.Join(*dir, "results.md")
	if live || update {
		return errors.Join(err, os.WriteFile(results, []byte(report), 0o644))
	}
	if published, readErr := os.ReadFile(results); readErr != nil || string(published) != report {
		err = errors.Join(err, fmt.Errorf("%s does not show these scores: write it again with replay -update", results))
	}
	return err
}
