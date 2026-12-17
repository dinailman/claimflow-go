package config

import (
	"log/slog"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadServer(t *testing.T) {
	cfg, err := LoadServer(env(map[string]string{"DATABASE_URL": "postgres://x", "PORT": "10000", "LOG_LEVEL": "debug"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 10000 || cfg.LogLevel != slog.LevelDebug || cfg.TriageWorkers != 4 || cfg.ReportMaxChars != 2000 || cfg.OverchargeToleranceBPS != 200 || cfg.TriageLease != time.Minute {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestLoadServerReportsEveryProblem(t *testing.T) {
	_, err := LoadServer(env(map[string]string{"PORT": "99999", "LOG_LEVEL": "loud", "TRIAGE_WORKERS": "-1", "CLIENT_IP_HEADER": "x-forwarded-for",
		"TRIAGE_LEASE": "60", "TRIAGE_MAX_ATTEMPTS": "0", "TRIAGE_RETRY_DELAY": "-1s", "SHUTDOWN_TIMEOUT": "soon",
		"REPORT_MAX_CHARS": "0", "OVERCHARGE_TOLERANCE_BPS": "2%"}))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"DATABASE_URL", "PORT", "LOG_LEVEL", "TRIAGE_WORKERS", "CLIENT_IP_HEADER",
		"TRIAGE_LEASE", "TRIAGE_MAX_ATTEMPTS", "TRIAGE_RETRY_DELAY", "SHUTDOWN_TIMEOUT",
		"REPORT_MAX_CHARS", "OVERCHARGE_TOLERANCE_BPS"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s: %v", want, err)
		}
	}
}

func TestLoadMigrationNeedsBothConnections(t *testing.T) {
	if _, err := LoadMigration(env(map[string]string{"DATABASE_URL": "postgres://x"})); err == nil {
		t.Fatal("expected an error without OWNER_DATABASE_URL")
	}
}
