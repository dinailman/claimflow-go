//go:build integration

package app_test

import (
	"net/http"
	"testing"

	"github.com/dinailman/claimflow-go/internal/apptest"
)

type refusal struct {
	Error  string            `json:"error"`
	Fields map[string]string `json:"fields"`
}

type accepted struct {
	ID string `json:"id"`
}

func TestSubmissionWithoutIdempotencyKeyIsRefused(t *testing.T) {
	app := apptest.Start(t, nil)

	var refused refusal
	status := app.Post("", apptest.CleanInvoice(), &refused)

	if status != http.StatusBadRequest || refused.Fields["Idempotency-Key"] == "" {
		t.Errorf("want 400 naming Idempotency-Key, got %d %+v", status, refused)
	}
	if cases := app.Cases(); len(cases) != 0 {
		t.Errorf("want no case, got %+v", cases)
	}
}

func TestRetryWithSameKeyAndContentReturnsOriginalCase(t *testing.T) {
	app := apptest.Start(t, nil)
	var first, retry accepted

	s1 := app.Post("key-1", apptest.CleanInvoice(), &first)
	s2 := app.Post("key-1", apptest.CleanInvoice(), &retry)

	if s1 != http.StatusAccepted || s2 != http.StatusAccepted || first.ID == "" || retry.ID != first.ID {
		t.Fatalf("want 202 with one case ID twice, got %d %q then %d %q", s1, first.ID, s2, retry.ID)
	}
	if cases := app.Cases(); len(cases) != 1 {
		t.Errorf("want one case, got %+v", cases)
	}
}
