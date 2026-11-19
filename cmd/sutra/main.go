// Command sutra is the one Sutra binary.
//
//	sutra server    run the server (applies migrations first)
//	sutra migrate   apply database migrations and exit
//	sutra version
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	_ "time/tzdata" // timezone data for schedules, so the binary works on images without tzdata

	"github.com/debrajrout/sutra/internal/config"
	"github.com/debrajrout/sutra/internal/server"
	"github.com/debrajrout/sutra/internal/store"
)

var version = "dev"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(2)
	}
	log := newLogger(cfg.LogLevel)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch os.Args[1] {
	case "server":
		err = server.Run(ctx, cfg, log)
	case "migrate":
		err = migrate(ctx, cfg, log)
	case "version":
		fmt.Println(version)
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		log.Error("exit", "error", err)
		os.Exit(1)
	}
}

func migrate(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	db, err := store.Open(ctx, cfg.DatabaseURL, 2)
	if err != nil {
		return err
	}
	defer db.Close()
	applied, err := db.Migrate(ctx)
	log.Info("migrations applied", "count", len(applied), "versions", applied)
	return err
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	_ = l.UnmarshalText([]byte(level))
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: sutra server | migrate | version")
}
