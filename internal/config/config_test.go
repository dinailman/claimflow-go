package config

import (
	"log/slog"
	"os"
	"regexp"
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
		"REPORT_MAX_CHARS": "0", "OVERCHARGE_TOLERANCE_BPS": "2%", "EXTRACTOR": "gpt", "LLM_TIMEOUT": "15", "LLM_DAILY_BUDGET_CENTS": "0.5"}))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"DATABASE_URL", "PORT", "LOG_LEVEL", "TRIAGE_WORKERS", "CLIENT_IP_HEADER",
		"TRIAGE_LEASE", "TRIAGE_MAX_ATTEMPTS", "TRIAGE_RETRY_DELAY", "SHUTDOWN_TIMEOUT",
		"REPORT_MAX_CHARS", "OVERCHARGE_TOLERANCE_BPS", "EXTRACTOR", "LLM_TIMEOUT", "LLM_DAILY_BUDGET_CENTS"} {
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

func TestLoadServerWithGemini(t *testing.T) {
	const key = "secret-key"
	load := func(change map[string]string) (Server, error) {
		m := map[string]string{"DATABASE_URL": "postgres://x", "EXTRACTOR": "gemini", "GEMINI_API_KEY": key}
		for k, v := range change {
			m[k] = v
		}
		return LoadServer(env(m))
	}
	cfg, err := load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.GeminiModel != "gemini-3.5-flash-lite" || cfg.GeminiAPIKey != key || cfg.LLMTimeout != 15*time.Second ||
		cfg.LLMDailyBudgetCents != 50 || cfg.GeminiBaseURL != "https://generativelanguage.googleapis.com" {
		t.Error("unexpected defaults")
	}
	if _, err := load(map[string]string{"GEMINI_BASE_URL": "http://127.0.0.1:9999/"}); err != nil {
		t.Errorf("want a local stub allowed, got %v", err)
	}
	for name, tt := range map[string]struct {
		change map[string]string
		want   string
	}{
		"no key":                       {map[string]string{"GEMINI_API_KEY": " "}, "GEMINI_API_KEY"},
		"key sent in clear text":       {map[string]string{"GEMINI_BASE_URL": "http://example.com"}, "GEMINI_BASE_URL"},
		"timeout too long for a lease": {map[string]string{"TRIAGE_LEASE": "29s"}, "LLM_TIMEOUT"},
	} {
		_, err := load(tt.change)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: want an error about %s, got %v", name, tt.want, err)
		} else if strings.Contains(err.Error(), key) {
			t.Errorf("%s: the error repeats the key", name)
		}
	}
}

// Every setting the service reads must be documented, and `make up` must pass it on:
// otherwise changing it does nothing, without a word.
func TestEverySettingIsDocumentedAndReachesTheContainer(t *testing.T) {
	read := map[string]bool{}
	_, _ = LoadServer(func(name string) string { read[name] = true; return "" })
	if len(read) < 10 {
		t.Fatalf("want the settings listed, got %v", read)
	}
	example, err := os.ReadFile("../../.env.example")
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile("../../docker-compose.yml")
	if err != nil {
		t.Fatal(err)
	}
	_, app, _ := strings.Cut(string(compose), "\n  app:\n")
	for name := range read {
		if !regexp.MustCompile(`(?m)^(# )?` + name + `=`).Match(example) {
			t.Errorf(".env.example does not list %s", name)
		}
		if !regexp.MustCompile(`(?m)^ +` + name + `:`).MatchString(app) {
			t.Errorf("docker-compose.yml does not pass on %s", name)
		}
	}
}

func TestDemoModeIsOffByDefaultAndNeedsNoKey(t *testing.T) {
	cfg, err := LoadServer(env(map[string]string{"DATABASE_URL": "postgres://x"}))
	if err != nil || cfg.DemoMode {
		t.Fatalf("want demo mode off, got %v and %+v", err, cfg)
	}

	// The live site keeps EXTRACTOR as it was; demo mode decides what reads reports.
	cfg, err = LoadServer(env(map[string]string{"DATABASE_URL": "postgres://x", "DEMO_MODE": "true", "EXTRACTOR": "gemini"}))
	if err != nil {
		t.Fatalf("want demo mode to need no API key, got %v", err)
	}
	if !cfg.DemoMode || cfg.DemoSamplesPerHour != 10 || cfg.DemoSamplesPerDay != 200 {
		t.Errorf("unexpected demo defaults: %+v", cfg)
	}
}

func TestDemoModeSettingsAreChecked(t *testing.T) {
	for name, change := range map[string]map[string]string{
		"DEMO_MODE":             {"DEMO_MODE": "yes"},
		"DEMO_SAMPLES_PER_HOUR": {"DEMO_SAMPLES_PER_HOUR": "0"},
		"DEMO_SAMPLES_PER_DAY":  {"DEMO_SAMPLES_PER_DAY": "many"},
		"DEMO_REVIEWER_":        {"DEMO_MODE": "true", "DEMO_REVIEWER_USERNAME": "demo"},
	} {
		m := map[string]string{"DATABASE_URL": "postgres://x"}
		for k, v := range change {
			m[k] = v
		}
		if _, err := LoadServer(env(m)); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("want an error about %s, got %v", name, err)
		}
	}
}

func TestDemoModeReadsTheDemoAccountAndLimits(t *testing.T) {
	cfg, err := LoadServer(env(map[string]string{"DATABASE_URL": "postgres://x", "DEMO_MODE": "true",
		"DEMO_SAMPLES_PER_HOUR": "3", "DEMO_SAMPLES_PER_DAY": "40",
		"DEMO_REVIEWER_USERNAME": "demo", "DEMO_REVIEWER_PASSWORD": "a published password"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DemoSamplesPerHour != 3 || cfg.DemoSamplesPerDay != 40 || cfg.DemoReviewerUsername != "demo" || cfg.DemoReviewerPassword != "a published password" {
		t.Errorf("unexpected config: %+v", cfg)
	}
}
