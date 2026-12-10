package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"cv-extractor/internal/config"
	"cv-extractor/internal/db"
	"cv-extractor/internal/jobs"
	"cv-extractor/internal/openai"
	"cv-extractor/internal/providers"
	"cv-extractor/internal/storage"

	"github.com/google/uuid"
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
		Client:    &http.Client{Timeout: 15 * time.Second},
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
	openAIClient := openai.NewClient(cfg.OpenAIKey, openai.WithModel(cfg.OpenAIModel))
	ai := jobs.NewAIService(openAIClient, db.NewLLMBudgetRepo(pool))
	deps := jobs.WorkerDeps{
		Pool: pool, Users: users, CVs: cvs, Vacancies: vacancies, Matches: matches, Hidden: hidden,
		Providers: []providers.Provider{workable}, FormFetch: workable, Store: store, Bot: tgBot, AI: ai,
		PeriodicSearchEnabled: cfg.PeriodicSearch, AllowedUsername: cfg.TelegramAllowedUsername,
		ShadowEnabled: cfg.ShadowEvaluation,
	}
	jobs.RegisterDigestWorker(workers, deps)
	searchSet := jobs.RegisterSearchWorkers(workers, deps)

	client, err := jobs.NewRiverClient(pool, workers)
	if err != nil {
		slog.Error("river client", "err", err)
		os.Exit(1)
	}

	enqueuer := &jobs.RiverEnqueuer{Client: client, Runs: db.NewSearchRunsRepo(pool)}
	searchSet.Search.Enqueuer = enqueuer
	searchSet.Periodic.Enqueuer = enqueuer
	if cfg.ShadowEvaluation {
		shadow := db.NewShadowRepo(pool)
		searchSet.Deliver.ShadowAfterDelivery = func(ctx context.Context, runID uuid.UUID) error {
			return jobs.ScheduleShadow(ctx, shadow, client, openAIClient.Model(), runID)
		}
	}
	if cfg.PeriodicSearch {
		client.PeriodicJobs().Add(river.NewPeriodicJob(
			river.PeriodicInterval(12*time.Hour),
			func() (river.JobArgs, *river.InsertOpts) {
				return jobs.PeriodicSearchArgs{}, nil
			},
			&river.PeriodicJobOpts{},
		))
	}
	client.PeriodicJobs().Add(river.NewPeriodicJob(
		river.PeriodicInterval(24*time.Hour),
		func() (river.JobArgs, *river.InsertOpts) {
			return jobs.PruneSearchRunsArgs{}, nil
		},
		&river.PeriodicJobOpts{RunOnStart: true},
	))

	if err := client.Start(ctx); err != nil {
		slog.Error("river start", "err", err)
		os.Exit(1)
	}
	slog.Info("worker started", "periodic_search", cfg.PeriodicSearch, "shadow_evaluation", cfg.ShadowEvaluation)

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
