package main

import (
	"context"
	"fmt"
	"os"

	"cv-extractor/internal/admin"
	"cv-extractor/internal/config"
	"cv-extractor/internal/db"

	"github.com/joho/godotenv"
)

func main() {
	_ = godotenv.Load()

	if len(os.Args) < 2 || os.Args[1] == "-h" || os.Args[1] == "--help" || os.Args[1] == "help" {
		printUsage()
		os.Exit(0)
	}

	cfg, err := config.LoadAdmin()
	if err != nil {
		fatal(err)
	}

	ctx := context.Background()
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		fatal(err)
	}
	defer pool.Close()

	store := admin.New(pool)
	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "status":
		runStatus(ctx, store, args)
	case "jobs":
		runJobs(ctx, store, args)
	case "cvs":
		runCVs(ctx, store, args)
	case "stuck":
		runStuck(ctx, store, args)
	case "show":
		runShow(ctx, store, args)
	case "requeue":
		runRequeue(ctx, pool, store, args)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `admin — inspect River workers and CV digest jobs

Usage:
  go run ./cmd/admin <command> [flags]

Commands:
  status                 Worker liveness + CV/job counts + alerts
  jobs [--state S] [--kind K] [--limit N]
                         List River jobs (default limit 20)
  cvs [--status S] [--limit N]
                         List CVs by digest status
  stuck [--older Dur] [--limit N]
                         CVs stuck in pending/processing (default older 15m)
  show <cv-uuid|job-id>  Detail for a CV or River job (includes errors)
  requeue <cv-uuid>      Reset CV to pending and enqueue a new digest job

Examples:
  go run ./cmd/admin status
  go run ./cmd/admin jobs --state retryable
  go run ./cmd/admin stuck --older 5m
  go run ./cmd/admin show 3fa85f64-5717-4562-b3fc-2c963f66afa6
  go run ./cmd/admin requeue 3fa85f64-5717-4562-b3fc-2c963f66afa6
`)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "error: %v\n", err)
	os.Exit(1)
}
