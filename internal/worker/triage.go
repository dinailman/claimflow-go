package worker

import (
	"context"

	"github.com/dinailman/claimflow-go/internal/backoff"
	"github.com/dinailman/claimflow-go/internal/extraction"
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
		claims, err := p.extractor.Extract(ctx, extraction.Request{
			CaseID: job.CaseID, Attempt: job.Attempt, Report: in.ExceptionReport,
		})
		switch {
		case ctx.Err() != nil:
			return ctx.Err() // Out of time or shutting down, which says nothing about the report.
		case err == nil:
			in.Claims = &claims
		case job.Attempt < p.cfg.MaxAttempts && !backoff.IsPermanent(err):
			return err
		default:
			// Saving the reason here, rather than giving up on the case, keeps the whole policy
			// and tells the reviewer what went wrong.
			p.log.Warn("extraction failed", "case_id", job.CaseID, "attempt", job.Attempt, "error", err)
			in.ExtractionFailure = extraction.FailureReason(err)
		}
	}
	return p.store.SaveTriage(ctx, job, p.rules.Assess(in))
}
