package worker

import (
	"context"

	"github.com/dinailman/claimflow-go/internal/store"
)

// triageCase gathers the evidence, assesses it and saves the result. No transaction is
// open in between, so slow work here does not hold a database connection.
func (p *Pool) triageCase(ctx context.Context, job store.Job) error {
	in, err := p.store.TriageInput(ctx, job.CaseID)
	if err != nil {
		return err
	}
	if in.ExceptionReport != "" {
		claims, err := p.extractor.Extract(ctx, in.ExceptionReport)
		if ctx.Err() != nil {
			return ctx.Err() // The lease is over, so nothing could be saved.
		}
		if err != nil {
			p.log.Warn("extraction failed", "case_id", job.CaseID, "error", err)
			in.ExtractionFailure = "The extractor returned an error."
		} else {
			in.Claims = &claims
		}
	}
	return p.store.SaveTriage(ctx, job, p.rules.Assess(in))
}
