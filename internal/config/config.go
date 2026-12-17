// Package config reads settings from the environment and rejects bad ones at startup.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
)

// Server configures the running service. It deliberately has no owner connection:
// the process that serves traffic cannot change the schema.
type Server struct {
	DatabaseURL string
	Port        int
	LogLevel    slog.Level
}

// Migration configures the migrate and seed commands.
type Migration struct {
	OwnerDatabaseURL string
	// DatabaseURL names the restricted role and the password to give it.
	DatabaseURL string
}

// LoadServer reports every problem at once rather than the first.
func LoadServer(getenv func(string) string) (Server, error) {
	cfg := Server{DatabaseURL: getenv("DATABASE_URL"), Port: 8090}
	var errs []error
	if cfg.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if v := getenv("PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 || p > 65535 {
			errs = append(errs, fmt.Errorf("PORT must be 1-65535, got %q", v))
		}
		cfg.Port = p
	}
	if v := getenv("LOG_LEVEL"); v != "" {
		if err := cfg.LogLevel.UnmarshalText([]byte(v)); err != nil {
			errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
		}
	}
	return cfg, errors.Join(errs...)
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
