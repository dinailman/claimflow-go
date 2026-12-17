// Command claimflow serves the API and manages its database.
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/dinailman/claimflow-go/internal/app"
	"github.com/dinailman/claimflow-go/internal/config"
	"github.com/dinailman/claimflow-go/internal/extraction"
	"github.com/dinailman/claimflow-go/internal/store"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Getenv, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "claimflow:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, logs io.Writer) error {
	command := "serve"
	if len(args) > 0 {
		command = args[0]
	}
	switch command {
	case "serve":
		cfg, err := config.LoadServer(getenv)
		if err != nil {
			return err
		}
		ln, err := net.Listen("tcp", ":"+strconv.Itoa(cfg.Port))
		if err != nil {
			return err
		}
		return app.Serve(ctx, cfg, slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: cfg.LogLevel})), ln, extraction.Fake{})
	case "migrate", "seed":
		cfg, err := config.LoadMigration(getenv)
		if err != nil {
			return err
		}
		if command == "seed" {
			return store.Seed(ctx, cfg.OwnerDatabaseURL)
		}
		return store.Migrate(ctx, cfg.OwnerDatabaseURL, cfg.DatabaseURL)
	default:
		return fmt.Errorf("unknown command %q (want serve, migrate or seed)", command)
	}
}
