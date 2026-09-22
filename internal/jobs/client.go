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

const QueueScoring = "scoring"

type WorkerDeps struct {
	Pool      *pgxpool.Pool
	Users     *db.UsersRepo
	CVs       *db.CVsRepo
	Vacancies *db.VacanciesRepo
	Matches   *db.MatchesRepo
	Hidden    *db.HiddenCompaniesRepo
	Store     *storage.Store
	Bot       *tele.Bot
	Providers []providers.Provider
	FormFetch providers.FormFetcher
	OllamaURL string
	Model     string
}

func NewRiverClient(pool *pgxpool.Pool, workers *river.Workers) (*river.Client[pgx.Tx], error) {
	return river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 2},
			QueueScoring:       {MaxWorkers: 1},
		},
		Workers: workers,
	})
}

func RegisterDigestWorker(workers *river.Workers, deps WorkerDeps) {
	river.AddWorker(workers, &DigestWorker{
		CVs:       deps.CVs,
		Users:     deps.Users,
		Store:     deps.Store,
		Bot:       deps.Bot,
		OllamaURL: deps.OllamaURL,
		Model:     deps.Model,
	})
}

type SearchWorkerSet struct {
	Search   *SearchWorker
	Periodic *PeriodicSearchWorker
}

// RegisterSearchWorkers registers the job-search workers and returns the set so
// the caller can set their enqueuers after the River client is created.
func RegisterSearchWorkers(workers *river.Workers, deps WorkerDeps) *SearchWorkerSet {
	searchWorker := &SearchWorker{
		CVs:       deps.CVs,
		Vacancies: deps.Vacancies,
		Matches:   deps.Matches,
		Hidden:    deps.Hidden,
		Providers: deps.Providers,
		Bot:       deps.Bot,
	}
	periodicWorker := &PeriodicSearchWorker{
		CVs: deps.CVs,
	}
	river.AddWorker(workers, searchWorker)
	river.AddWorker(workers, periodicWorker)
	river.AddWorker(workers, &ExtractVacancyWorker{
		Vacancies: deps.Vacancies,
		Matches:   deps.Matches,
		CVs:       deps.CVs,
		Users:     deps.Users,
		OllamaURL: deps.OllamaURL,
		Model:     deps.Model,
	})
	river.AddWorker(workers, &DeliverWorker{
		Users:      deps.Users,
		CVs:        deps.CVs,
		Matches:    deps.Matches,
		Bot:        deps.Bot,
		MaxSnoozes: 30,
	})
	river.AddWorker(workers, &PrepareAnswersWorker{
		Users:     deps.Users,
		CVs:       deps.CVs,
		Vacancies: deps.Vacancies,
		Matches:   deps.Matches,
		FormFetch: deps.FormFetch,
		OllamaURL: deps.OllamaURL,
		Model:     deps.Model,
		Bot:       deps.Bot,
	})
	return &SearchWorkerSet{Search: searchWorker, Periodic: periodicWorker}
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

	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 1},
			QueueScoring:       {MaxWorkers: 1},
		},
		Workers: workers,
	})
	if err != nil {
		return nil, fmt.Errorf("river insert client: %w", err)
	}
	return client, nil
}
