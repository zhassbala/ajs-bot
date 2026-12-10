package jobs

import (
	"fmt"

	"cv-extractor/internal/db"
	"cv-extractor/internal/providers"
	"cv-extractor/internal/storage"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	tele "gopkg.in/telebot.v3"
)

const (
	QueueScoring  = "scoring"
	QueueDelivery = "delivery"
)

type WorkerDeps struct {
	Pool                  *pgxpool.Pool
	Users                 *db.UsersRepo
	CVs                   *db.CVsRepo
	Vacancies             *db.VacanciesRepo
	Matches               *db.MatchesRepo
	Hidden                *db.HiddenCompaniesRepo
	Store                 *storage.Store
	Bot                   *tele.Bot
	Providers             []providers.Provider
	FormFetch             providers.FormFetcher
	AI                    *AIService
	AllowedUsername       string
	PeriodicSearchEnabled bool
	ShadowEnabled         bool
}

func NewRiverClient(pool *pgxpool.Pool, workers *river.Workers) (*river.Client[pgx.Tx], error) {
	return river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 2},
			QueueScoring:       {MaxWorkers: 4},
			QueueDelivery:      {MaxWorkers: 2},
			QueueShadow:        {MaxWorkers: 1},
		},
		Workers: workers,
	})
}

func RegisterDigestWorker(workers *river.Workers, deps WorkerDeps) {
	river.AddWorker(workers, &DigestWorker{
		CVs:             deps.CVs,
		Users:           deps.Users,
		Store:           deps.Store,
		AllowedUsername: deps.AllowedUsername,
		Bot:             deps.Bot,
		AI:              deps.AI,
	})
}

type SearchWorkerSet struct {
	Search   *SearchWorker
	Periodic *PeriodicSearchWorker
	Deliver  *DeliverWorker
}

// RegisterSearchWorkers registers the job-search workers and returns the set so
// the caller can set their enqueuers after the River client is created.
func RegisterSearchWorkers(workers *river.Workers, deps WorkerDeps) *SearchWorkerSet {
	searchWorker := &SearchWorker{
		CVs:             deps.CVs,
		Vacancies:       deps.Vacancies,
		Hidden:          deps.Hidden,
		Runs:            db.NewSearchRunsRepo(deps.Pool),
		Providers:       deps.Providers,
		CaptureShadow:   deps.ShadowEnabled,
		Users:           deps.Users,
		AllowedUsername: deps.AllowedUsername,
	}
	periodicWorker := &PeriodicSearchWorker{
		CVs:             deps.CVs,
		Enabled:         deps.PeriodicSearchEnabled,
		AllowedUsername: deps.AllowedUsername,
	}
	river.AddWorker(workers, searchWorker)
	river.AddWorker(workers, periodicWorker)
	river.AddWorker(workers, &ExtractVacancyWorker{
		Runs: db.NewSearchRunsRepo(deps.Pool), Vacancies: deps.Vacancies,
		Matches:         deps.Matches,
		CVs:             deps.CVs,
		Users:           deps.Users,
		AI:              deps.AI,
		AllowedUsername: deps.AllowedUsername,
	})
	deliveryWorker := &DeliverWorker{
		Users:           deps.Users,
		CVs:             deps.CVs,
		Matches:         deps.Matches,
		Runs:            db.NewSearchRunsRepo(deps.Pool),
		Bot:             deps.Bot,
		AllowedUsername: deps.AllowedUsername,
	}
	river.AddWorker(workers, deliveryWorker)
	river.AddWorker(workers, &PrepareAnswersWorker{
		Users:           deps.Users,
		CVs:             deps.CVs,
		Vacancies:       deps.Vacancies,
		Matches:         deps.Matches,
		FormFetch:       deps.FormFetch,
		AllowedUsername: deps.AllowedUsername,
		AI:              deps.AI,
		Bot:             deps.Bot,
	})
	river.AddWorker(workers, &ShadowWorker{Repo: db.NewShadowRepo(deps.Pool), CVs: deps.CVs,
		Vacancies: deps.Vacancies, AI: deps.AI, Enabled: deps.ShadowEnabled})
	river.AddWorker(workers, &PruneSearchRunsWorker{Runs: db.NewSearchRunsRepo(deps.Pool)})
	return &SearchWorkerSet{Search: searchWorker, Periodic: periodicWorker, Deliver: deliveryWorker}
}

func NewInsertOnlyClient(pool *pgxpool.Pool) (*river.Client[pgx.Tx], error) {
	// River requires every insertable kind to be registered in Workers,
	// even for producer-only clients that never call Start().
	workers := river.NewWorkers()
	river.AddWorker(workers, &DigestWorker{})
	river.AddWorker(workers, &SearchWorker{})
	river.AddWorker(workers, &PeriodicSearchWorker{})
	river.AddWorker(workers, &ExtractVacancyWorker{})
	river.AddWorker(workers, &DeliverWorker{})
	river.AddWorker(workers, &PrepareAnswersWorker{})
	river.AddWorker(workers, &ShadowWorker{})
	river.AddWorker(workers, &PruneSearchRunsWorker{})

	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 1},
			QueueScoring:       {MaxWorkers: 1},
			QueueDelivery:      {MaxWorkers: 1},
			QueueShadow:        {MaxWorkers: 1},
		},
		Workers: workers,
	})
	if err != nil {
		return nil, fmt.Errorf("river insert client: %w", err)
	}
	return client, nil
}
