package jobs

import (
	"fmt"

	"cv-extractor/internal/db"
	"cv-extractor/internal/storage"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	tele "gopkg.in/telebot.v3"
)

type WorkerDeps struct {
	Pool      *pgxpool.Pool
	CVs       *db.CVsRepo
	Users     *db.UsersRepo
	Store     *storage.Store
	Bot       *tele.Bot
	OllamaURL string
	Model     string
}

func NewRiverClient(pool *pgxpool.Pool, workers *river.Workers) (*river.Client[pgx.Tx], error) {
	return river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 2},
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

func NewInsertOnlyClient(pool *pgxpool.Pool) (*river.Client[pgx.Tx], error) {
	// River requires every insertable kind to be registered in Workers,
	// even for producer-only clients that never call Start().
	workers := river.NewWorkers()
	river.AddWorker(workers, &DigestWorker{})

	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 1},
		},
		Workers: workers,
	})
	if err != nil {
		return nil, fmt.Errorf("river insert client: %w", err)
	}
	return client, nil
}
