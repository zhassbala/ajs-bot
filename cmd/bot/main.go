package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"cv-extractor/internal/bot"
	"cv-extractor/internal/config"
	"cv-extractor/internal/db"
	"cv-extractor/internal/jobs"
	"cv-extractor/internal/storage"

	"github.com/joho/godotenv"
)

func main() {
	_ = godotenv.Load()

	cfg, err := config.Load()
	if err != nil {
		slog.Error("config", "err", err)
		os.Exit(1)
	}

	ctx := context.Background()
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		slog.Error("db connect", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		slog.Error("migrate", "err", err)
		os.Exit(1)
	}

	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		slog.Error("data dir", "err", err)
		os.Exit(1)
	}

	riverClient, err := jobs.NewInsertOnlyClient(pool)
	if err != nil {
		slog.Error("river client", "err", err)
		os.Exit(1)
	}

	users := db.NewUsersRepo(pool)
	cvs := db.NewCVsRepo(pool)
	vacancies := db.NewVacanciesRepo(pool)
	matches := db.NewMatchesRepo(pool)
	hidden := db.NewHiddenCompaniesRepo(pool)
	if err := vacancies.BackfillCompanyKeys(ctx); err != nil {
		slog.Error("backfill company keys", "err", err)
		os.Exit(1)
	}
	store := storage.New(cfg.DataDir)
	enqueuer := &jobs.RiverEnqueuer{Client: riverClient, Runs: db.NewSearchRunsRepo(pool)}

	app, err := bot.New(cfg.TelegramBotToken, cfg.TelegramAllowedUsername, users, cvs, vacancies, matches, hidden, store, enqueuer)
	if err != nil {
		slog.Error("bot", "err", err)
		os.Exit(1)
	}

	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
		<-ch
		slog.Info("shutting down bot")
		app.Stop()
	}()

	app.Start()
}
