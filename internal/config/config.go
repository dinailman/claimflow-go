// Package config reads settings from the environment and rejects bad ones at startup.
package config

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Server configures the running service. It deliberately has no owner connection:
// the process that serves traffic cannot change the schema.
type Server struct {
	DatabaseURL string
	Port        int
	LogLevel    slog.Level
	// TriageWorkers is how many cases are triaged at once. With 0 the service accepts
	// cases and leaves them pending.
	TriageWorkers int
	// TriageLease is how long a worker may hold a job before another one takes it over.
	TriageLease time.Duration
	// TriageMaxAttempts is how often a case is tried before it goes to manual review.
	TriageMaxAttempts int
	// TriageRetryDelay is the first delay after a failure. Later ones double.
	TriageRetryDelay time.Duration
	// ShutdownTimeout must be shorter than the host waits before it kills the process.
	ShutdownTimeout time.Duration
	// ClientIPHeader names the header in which a trusted proxy states the client's
	// address. Empty means that clients connect directly.
	ClientIPHeader string
	// ReportMaxChars is the longest exception report a submission may carry.
	ReportMaxChars int
	// OverchargeToleranceBPS is how far above the agreed rate an invoice may go before
	// it is flagged, in basis points: 200 is 2%.
	OverchargeToleranceBPS int
	// Extractor is what reads exception reports: ExtractorFake or ExtractorGemini. The
	// settings below only matter for Gemini.
	Extractor     string
	GeminiAPIKey  string // a secret, so never log this struct
	GeminiModel   string
	GeminiBaseURL string
	// LLMTimeout is how long one model call may take.
	LLMTimeout time.Duration
	// LLMDailyBudgetCents is the most that may be spent on model calls in one UTC day, at
	// list prices.
	LLMDailyBudgetCents int

	// DemoMode turns the service into the public demo: visitors run recorded samples
	// instead of submitting their own invoices, nothing calls a live model, and decisions
	// give a reason from a fixed list. The settings below only matter in demo mode.
	DemoMode bool
	// DemoSamplesPerHour is how many samples one visitor may run in an hour, and
	// DemoSamplesPerDay how many all visitors together may run in a UTC day.
	DemoSamplesPerHour int
	DemoSamplesPerDay  int
	// The demo account is shown on the login page, so its password is not a secret. The
	// operator creates it with create-reviewer. Both are empty when there is none.
	DemoReviewerUsername string
	DemoReviewerPassword string
}

// The values of Server.Extractor.
const (
	ExtractorFake   = "fake"
	ExtractorGemini = "gemini"
)

// DefaultOverchargeToleranceBPS and DefaultLLMTimeout are shared with the evals, so that
// they measure the service as it runs by default.
const (
	DefaultOverchargeToleranceBPS = 200
	DefaultLLMTimeout             = 15 * time.Second
)

// Gemini is how to reach the model, for the service and the evals alike.
type Gemini struct {
	APIKey  string // a secret, so never log this struct
	Model   string
	BaseURL string
}

// LoadGemini reads the settings without judging them, because a fake or recorded run needs
// no key. Call Check before asking the model.
func LoadGemini(getenv func(string) string) Gemini {
	return Gemini{
		APIKey:  strings.TrimSpace(getenv("GEMINI_API_KEY")),
		Model:   cmp.Or(getenv("GEMINI_MODEL"), "gemini-3.5-flash-lite"),
		BaseURL: strings.TrimRight(cmp.Or(getenv("GEMINI_BASE_URL"), "https://generativelanguage.googleapis.com"), "/"),
	}
}

// Check reports whether the model can be asked, and without exposing the key.
func (g Gemini) Check() error {
	var errs []error
	if g.APIKey == "" {
		errs = append(errs, errors.New("GEMINI_API_KEY is required to use Gemini"))
	}
	if !safeForKey(g.BaseURL) {
		errs = append(errs, errors.New("GEMINI_BASE_URL must be an https URL, because the API key is sent to it"))
	}
	return errors.Join(errs...)
}

// Migration configures the migrate command.
type Migration struct {
	OwnerDatabaseURL string
	// DatabaseURL names the restricted role and the password to give it.
	DatabaseURL string
}

// LoadServer reports every problem at once rather than the first.
func LoadServer(getenv func(string) string) (Server, error) {
	var errs []error
	number := func(name string, fallback, lowest, highest int) int {
		v := getenv(name)
		if v == "" {
			return fallback
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < lowest || n > highest {
			errs = append(errs, fmt.Errorf("%s must be %d-%d, got %q", name, lowest, highest, v))
		}
		return n
	}
	duration := func(name string, fallback, lowest, highest time.Duration) time.Duration {
		v := getenv(name)
		if v == "" {
			return fallback
		}
		d, err := time.ParseDuration(v)
		if err != nil || d < lowest || d > highest {
			errs = append(errs, fmt.Errorf("%s must be a duration from %v to %v, got %q", name, lowest, highest, v))
		}
		return d
	}
	demoMode := false
	switch v := getenv("DEMO_MODE"); v {
	case "", "false":
	case "true":
		demoMode = true
	default:
		errs = append(errs, fmt.Errorf("DEMO_MODE must be true or false, got %q", v))
	}
	gemini := LoadGemini(getenv)
	cfg := Server{
		DatabaseURL:            getenv("DATABASE_URL"),
		Port:                   number("PORT", 8090, 1, 65535),
		TriageWorkers:          number("TRIAGE_WORKERS", 4, 0, 32),
		TriageLease:            duration("TRIAGE_LEASE", time.Minute, time.Second, time.Hour),
		TriageMaxAttempts:      number("TRIAGE_MAX_ATTEMPTS", 5, 1, 20),
		TriageRetryDelay:       duration("TRIAGE_RETRY_DELAY", 5*time.Second, time.Millisecond, 5*time.Minute),
		ShutdownTimeout:        duration("SHUTDOWN_TIMEOUT", 20*time.Second, time.Second, 5*time.Minute),
		OverchargeToleranceBPS: number("OVERCHARGE_TOLERANCE_BPS", DefaultOverchargeToleranceBPS, 0, 10_000),
		// The upper bound keeps the report inside the request body limit.
		ReportMaxChars:      number("REPORT_MAX_CHARS", 2000, 1, 10000),
		Extractor:           cmp.Or(getenv("EXTRACTOR"), ExtractorFake),
		GeminiAPIKey:        gemini.APIKey,
		GeminiModel:         gemini.Model,
		GeminiBaseURL:       gemini.BaseURL,
		LLMTimeout:          duration("LLM_TIMEOUT", DefaultLLMTimeout, 100*time.Millisecond, 5*time.Minute),
		LLMDailyBudgetCents: number("LLM_DAILY_BUDGET_CENTS", 50, 0, 10_000),

		DemoMode:             demoMode,
		DemoSamplesPerHour:   number("DEMO_SAMPLES_PER_HOUR", 10, 1, 1000),
		DemoSamplesPerDay:    number("DEMO_SAMPLES_PER_DAY", 200, 1, 100_000),
		DemoReviewerUsername: getenv("DEMO_REVIEWER_USERNAME"),
		DemoReviewerPassword: getenv("DEMO_REVIEWER_PASSWORD"),
	}
	switch cfg.Extractor {
	case ExtractorFake:
	case ExtractorGemini:
		if cfg.DemoMode {
			break // the demo never asks a model, so it needs no key
		}
		errs = append(errs, gemini.Check()) // Join drops a nil
		// Triage may use three quarters of the lease. Stopping a call at half of it leaves time
		// to save what happened, so a slow model is reported as such.
		if cfg.LLMTimeout > cfg.TriageLease/2 {
			errs = append(errs, fmt.Errorf("LLM_TIMEOUT must be at most half of TRIAGE_LEASE, got %v and %v", cfg.LLMTimeout, cfg.TriageLease))
		}
	default:
		errs = append(errs, fmt.Errorf("EXTRACTOR must be %s or %s, got %q", ExtractorFake, ExtractorGemini, cfg.Extractor))
	}
	if cfg.DemoMode && (cfg.DemoReviewerUsername == "") != (cfg.DemoReviewerPassword == "") {
		errs = append(errs, errors.New("DEMO_REVIEWER_USERNAME and DEMO_REVIEWER_PASSWORD must be set together"))
	}
	if cfg.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	cfg.ClientIPHeader = getenv("CLIENT_IP_HEADER")
	if h := cfg.ClientIPHeader; strings.EqualFold(h, "X-Forwarded-For") || strings.EqualFold(h, "Forwarded") {
		errs = append(errs, fmt.Errorf("CLIENT_IP_HEADER cannot be %s: clients can add their own entries to it", h))
	}
	if v := getenv("LOG_LEVEL"); v != "" {
		if err := cfg.LogLevel.UnmarshalText([]byte(v)); err != nil {
			errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
		}
	}
	return cfg, errors.Join(errs...)
}

// safeForKey reports whether requests to the URL keep the API key private. Plain HTTP is
// only allowed to this machine, which is where a stub server runs.
func safeForKey(base string) bool {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return false
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	return u.Scheme == "https" || u.Scheme == "http" && ip.IsLoopback()
}

// LoadOwner reads the connection for the commands that only change data as the owner:
// seed and create-reviewer.
func LoadOwner(getenv func(string) string) (ownerDatabaseURL string, err error) {
	if v := getenv("OWNER_DATABASE_URL"); v != "" {
		return v, nil
	}
	return "", errors.New("OWNER_DATABASE_URL is required")
}

// LoadMigration reads the settings for the migrate command.
func LoadMigration(getenv func(string) string) (Migration, error) {
	cfg := Migration{OwnerDatabaseURL: getenv("OWNER_DATABASE_URL"), DatabaseURL: getenv("DATABASE_URL")}
	var errs []error
	if cfg.OwnerDatabaseURL == "" {
		errs = append(errs, errors.New("OWNER_DATABASE_URL is required"))
	}
	if cfg.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	return cfg, errors.Join(errs...)
}
