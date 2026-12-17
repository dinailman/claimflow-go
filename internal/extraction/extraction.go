// Package extraction reads exception reports. An extractor only passes on what a model
// says; the triage package checks it, so every extractor gets the same checks.
package extraction

import (
	"context"

	"github.com/dinailman/claimflow-go/internal/triage"
)

// Extractor asks a model what an exception report says. It is called only for cases that
// have a report, possibly from several goroutines, and outside any transaction.
//
// It returns the model's claims as they came, without judging them. An error sends the
// case to manual review. Errors are logged, so they must not contain secrets or the report.
type Extractor interface {
	Extract(ctx context.Context, report string) (triage.Claims, error)
}
