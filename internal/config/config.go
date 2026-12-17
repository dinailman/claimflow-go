// Package config reads settings from the environment and rejects bad ones at startup.
package config

import (
	"errors"
	"fmt"
	"log/slog"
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
}

// Migration configures the migrate and seed commands.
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
	cfg := Server{
		DatabaseURL:            getenv("DATABASE_URL"),
		Port:                   number("PORT", 8090, 1, 65535),
		TriageWorkers:          number("TRIAGE_WORKERS", 4, 0, 32),
		TriageLease:            duration("TRIAGE_LEASE", time.Minute, time.Second, time.Hour),
		TriageMaxAttempts:      number("TRIAGE_MAX_ATTEMPTS", 5, 1, 20),
		TriageRetryDelay:       duration("TRIAGE_RETRY_DELAY", 5*time.Second, time.Millisecond, 5*time.Minute),
		ShutdownTimeout:        duration("SHUTDOWN_TIMEOUT", 20*time.Second, time.Second, 5*time.Minute),
		OverchargeToleranceBPS: number("OVERCHARGE_TOLERANCE_BPS", 200, 0, 10_000),
		// The upper bound keeps the report inside the request body limit.
		ReportMaxChars: number("REPORT_MAX_CHARS", 2000, 1, 10000),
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

// LoadOwner reads the connection for commands that only change data as the owner.
func LoadOwner(getenv func(string) string) (ownerDatabaseURL string, err error) {
	if v := getenv("OWNER_DATABASE_URL"); v != "" {
		return v, nil
	}
	return "", errors.New("OWNER_DATABASE_URL is required")
}

// LoadMigration reads the settings for the migrate and seed commands.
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
