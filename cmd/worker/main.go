package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"cv-extractor/internal/config"
	"cv-extractor/internal/db"
	"cv-extractor/internal/jobs"
	"cv-extractor/internal/providers"
	"cv-extractor/internal/storage"

	"github.com/joho/godotenv"
	"github.com/riverqueue/river"
	tele "gopkg.in/telebot.v3"
)

func main() {
	_ = godotenv.Load()

	cfg, err := config.LoadWorker()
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

	tgBot, err := tele.NewBot(tele.Settings{
		Token:     cfg.TelegramBotToken,
		Poller:    nil,
		ParseMode: tele.ModeHTML,
	})
	if err != nil {
		slog.Error("telegram bot for notify", "err", err)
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
	workable := providers.NewWorkable()

	workers := river.NewWorkers()
	jobs.RegisterDigestWorker(workers, jobs.WorkerDeps{
		Pool:      pool,
		Users:     users,
		CVs:       cvs,
		Store:     store,
		Bot:       tgBot,
		OllamaURL: cfg.OllamaURL,
		Model:     cfg.OllamaModel,
	})
	searchSet := jobs.RegisterSearchWorkers(workers, jobs.WorkerDeps{
		Pool:      pool,
		Users:     users,
		CVs:       cvs,
		Vacancies: vacancies,
		Matches:   matches,
		Hidden:    hidden,
		Providers: []providers.Provider{workable},
		FormFetch: workable,
		Bot:       tgBot,
		OllamaURL: cfg.OllamaURL,
		Model:     cfg.OllamaModel,
	})

	client, err := jobs.NewRiverClient(pool, workers)
	if err != nil {
		slog.Error("river client", "err", err)
		os.Exit(1)
	}

	enqueuer := &jobs.RiverEnqueuer{Client: client}
	searchSet.Search.Enqueuer = enqueuer
	searchSet.Periodic.Enqueuer = enqueuer

	// Periodic 12h search for users with active ready CVs.
	client.PeriodicJobs().Add(river.NewPeriodicJob(
		river.PeriodicInterval(12*time.Hour),
		func() (river.JobArgs, *river.InsertOpts) {
			return jobs.PeriodicSearchArgs{}, nil
		},
		&river.PeriodicJobOpts{},
	))

	if err := client.Start(ctx); err != nil {
		slog.Error("river start", "err", err)
		os.Exit(1)
	}
	slog.Info("worker started", "model", cfg.OllamaModel)

	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
	<-ch

	slog.Info("shutting down worker")
	stopCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := client.Stop(stopCtx); err != nil {
		slog.Error("river stop", "err", err)
	}
}
