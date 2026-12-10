package jobs

import (
	"context"
	"log/slog"
	"time"

	"cv-extractor/internal/db"

	"github.com/riverqueue/river"
)

// PruneSearchRunsArgs deletes journal rows of search runs finished more than 30 days ago.
type PruneSearchRunsArgs struct{}

func (PruneSearchRunsArgs) Kind() string { return "prune_search_runs" }

// PruneSearchRunsWorker keeps confirmed and ambiguous deliveries and the run row.
type PruneSearchRunsWorker struct {
	river.WorkerDefaults[PruneSearchRunsArgs]
	Runs *db.SearchRunsRepo
}

func (w *PruneSearchRunsWorker) Timeout(*river.Job[PruneSearchRunsArgs]) time.Duration {
	return 2 * time.Minute
}

func (w *PruneSearchRunsWorker) Work(ctx context.Context, _ *river.Job[PruneSearchRunsArgs]) error {
	pruned, err := w.Runs.PruneFinished(ctx, time.Now().AddDate(0, 0, -30))
	if err != nil {
		return err
	}
	if pruned > 0 {
		slog.Info("pruned finished search runs", "runs", pruned)
	}
	return nil
}
