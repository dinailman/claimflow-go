// Command claimflow serves the API and manages its database.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/dinailman/claimflow-go/internal/app"
	"github.com/dinailman/claimflow-go/internal/auth"
	"github.com/dinailman/claimflow-go/internal/config"
	"github.com/dinailman/claimflow-go/internal/extraction"
	"github.com/dinailman/claimflow-go/internal/store"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdin, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "claimflow:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, logs io.Writer) error {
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
	case "create-reviewer":
		ownerURL, err := config.LoadOwner(getenv)
		if err != nil {
			return err
		}
		// A password given as an argument would be visible in shell history and to other
		// users of the machine, so it is refused rather than ignored.
		if len(args) != 2 {
			return errors.New("usage: claimflow create-reviewer USERNAME, with the password in REVIEWER_PASSWORD or on stdin")
		}
		password := getenv("REVIEWER_PASSWORD")
		if password == "" {
			line, err := bufio.NewReader(stdin).ReadString('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return fmt.Errorf("read password: %w", err)
			}
			password = strings.TrimRight(line, "\r\n")
		}
		return auth.CreateReviewer(ctx, ownerURL, args[1], password)
	default:
		return fmt.Errorf("unknown command %q (want serve, migrate, seed or create-reviewer)", command)
	}
}
