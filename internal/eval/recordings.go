package eval

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dinailman/claimflow-go/internal/extraction"
	"github.com/dinailman/claimflow-go/internal/triage"
)

// ErrNoRecordings means that the model was never asked, so there is nothing to score.
var ErrNoRecordings = errors.New("there are no recordings of the model to replay: a live run is needed first (make evals-live, with a key)")

// Recordings is a directory with one recorded response per case.
type Recordings string

func (r Recordings) path(c Case) string { return filepath.Join(string(r), c.ID+".json") }

// replayed is a recorded response after the service's own decoding. failure is set when the
// model did not give a usable answer.
type replayed struct {
	recording extraction.Recording
	claims    triage.Claims
	call      extraction.Call
	failure   *extraction.Failure
}

// replay returns an error if the case has no recording, or one that is damaged or out of
// date. An answer that the service cannot use is a result and not an error.
func (r Recordings) replay(c Case, model string) (replayed, error) {
	b, err := os.ReadFile(r.path(c))
	if errors.Is(err, fs.ErrNotExist) {
		return replayed{}, fmt.Errorf("%s: the model has not been asked about this case", c.ID)
	}
	if err != nil {
		return replayed{}, fmt.Errorf("%s: %w", c.ID, err)
	}
	var got replayed
	if err := json.Unmarshal(b, &got.recording); err != nil {
		return replayed{}, fmt.Errorf("%s: the recording is damaged: %w", c.ID, err)
	}
	got.claims, got.call, err = got.recording.Replay(model, string(c.Report))
	var isFailure bool
	if got.failure, isFailure = errors.AsType[*extraction.Failure](err); err != nil && !isFailure {
		return replayed{}, fmt.Errorf("%s: %w", c.ID, err)
	}
	return got, nil
}

// save replaces the file in one step, so that an interruption cannot leave half of it.
func (r Recordings) save(c Case, recording extraction.Recording) error {
	b, err := json.MarshalIndent(recording, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(string(r), 0o755); err != nil {
		return err
	}
	unfinished := r.path(c) + ".tmp"
	if err := os.WriteFile(unfinished, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(unfinished, r.path(c))
}

// ids lists the cases that have a recording file.
func (r Recordings) ids() ([]string, error) {
	files, err := os.ReadDir(string(r))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var ids []string
	for _, f := range files {
		if id, ok := strings.CutSuffix(f.Name(), ".json"); ok {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// Score replays every case. It returns an error naming each case that cannot be replayed,
// because a score over the rest would look better or worse than it is.
func Score(cases []Case, recordings Recordings, model string) (Scores, error) {
	ids, err := recordings.ids()
	if err != nil {
		return Scores{}, err
	}
	if len(ids) == 0 {
		return Scores{}, ErrNoRecordings
	}
	var errs []error
	for _, id := range ids {
		if !slices.ContainsFunc(cases, func(c Case) bool { return c.ID == id }) {
			errs = append(errs, fmt.Errorf("%s: there is a recording but no such case, so delete the recording", id))
		}
	}
	scores := Scores{Model: model, Fingerprint: extraction.Fingerprint(model)}
	for _, c := range cases {
		got, err := recordings.replay(c, model)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		scores.Results = append(scores.Results, newResult(c, got))
	}
	if err := errors.Join(errs...); err != nil {
		return Scores{}, fmt.Errorf("the recordings cannot be scored:\n%w", err)
	}
	return scores, nil
}
