// Package app wires the service together. The command and the integration tests both
// start it here, so tests exercise the real thing.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dinailman/claimflow-go/internal/api"
	"github.com/dinailman/claimflow-go/internal/auth"
	"github.com/dinailman/claimflow-go/internal/config"
	"github.com/dinailman/claimflow-go/internal/demo"
	"github.com/dinailman/claimflow-go/internal/extraction"
	"github.com/dinailman/claimflow-go/internal/store"
	"github.com/dinailman/claimflow-go/internal/triage"
	"github.com/dinailman/claimflow-go/internal/worker"
)

// Serve runs the API and the triage workers until ctx is cancelled, then gives requests
// and triage already in progress cfg.ShutdownTimeout to finish. It closes ln.
func Serve(ctx context.Context, cfg config.Server, log *slog.Logger, ln net.Listener) error {
	defer ln.Close()
	db, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer db.Close()
	if err := db.Ping(ctx); err != nil {
		return fmt.Errorf("database: %w", err)
	}

	st := store.New(db)
	// The workers are made after the extractor, and the demo needs both to wake them.
	var workers *worker.Pool
	var public *demo.Demo
	var extractor extraction.Extractor
	if cfg.DemoMode {
		public, err = demo.New(demo.Config{
			Model:          cfg.GeminiModel,
			SamplesPerHour: cfg.DemoSamplesPerHour, SamplesPerDay: cfg.DemoSamplesPerDay,
			Username: cfg.DemoReviewerUsername, Password: cfg.DemoReviewerPassword,
		}, st, func() { workers.Wake() }, log)
		if err != nil {
			return fmt.Errorf("demo mode: %w", err)
		}
		extractor = public.Extractor()
		log.Info("demo mode: reports are read from recordings and no model is called", "extractor_setting_ignored", cfg.Extractor)
	} else if extractor, err = configuredExtractor(cfg, st, log); err != nil {
		return err
	}
	rules := triage.Rules{OverchargeToleranceBPS: int64(cfg.OverchargeToleranceBPS)}
	workers = worker.NewPool(st, log, worker.Config{
		Workers: cfg.TriageWorkers, Lease: cfg.TriageLease,
		MaxAttempts: cfg.TriageMaxAttempts, RetryDelay: cfg.TriageRetryDelay, Shutdown: cfg.ShutdownTimeout,
	}, rules, extractor)
	workersDone := make(chan struct{})
	workersCtx, stopWorkers := context.WithCancel(ctx)
	go func() {
		defer close(workersDone)
		workers.Run(workersCtx)
	}()
	// Runs before db.Close, which would otherwise pull the connection from under a worker.
	defer func() {
		stopWorkers()
		<-workersDone
	}()

	srv := &http.Server{
		Handler: (&api.API{
			Store: st, Wake: workers.Wake, Log: log,
			MaxReportChars: cfg.ReportMaxChars,
			Auth:           auth.New(st, cfg.ClientIPHeader),
			ClientIPHeader: cfg.ClientIPHeader,
			Demo:           public,
		}).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	log.Info("listening", "addr", ln.Addr().String())

	select {
	case err := <-failed:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close() // cancels the requests still running, which db.Close would wait for
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-failed; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func configuredExtractor(cfg config.Server, st *store.Store, log *slog.Logger) (extraction.Extractor, error) {
	if cfg.Extractor != config.ExtractorGemini {
		return extraction.Fake{}, nil
	}
	gemini, err := extraction.NewGemini(extraction.GeminiConfig{
		APIKey: cfg.GeminiAPIKey, BaseURL: cfg.GeminiBaseURL, Model: cfg.GeminiModel, Timeout: cfg.LLMTimeout,
	})
	if err != nil {
		return nil, fmt.Errorf("GEMINI_MODEL: %w", err)
	}
	const microUSDPerCent = 10_000
	return extraction.Metered{
		Gemini: gemini, Store: st, Log: log,
		DailyLimitMicroUSD: int64(cfg.LLMDailyBudgetCents) * microUSDPerCent,
	}, nil
}
