package jobs

import (
	"context"
	"log/slog"
	"time"

	"cv-extractor/internal/db"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
)

// PeriodicSearchArgs triggers a per-user search sweep.
type PeriodicSearchArgs struct{}

func (PeriodicSearchArgs) Kind() string { return "periodic_search" }

// PeriodicSearchWorker enqueues search_jobs for every user with an active ready CV.
type PeriodicSearchWorker struct {
	river.WorkerDefaults[PeriodicSearchArgs]
	CVs      *db.CVsRepo
	Enqueuer JobEnqueuer
}

func (w *PeriodicSearchWorker) Timeout(*river.Job[PeriodicSearchArgs]) time.Duration {
	return 5 * time.Minute
}

func (w *PeriodicSearchWorker) Work(ctx context.Context, job *river.Job[PeriodicSearchArgs]) error {
	rows, err := w.CVs.Pool().Query(ctx, `
		SELECT DISTINCT c.user_id::text
		FROM cvs c
		WHERE c.is_active = TRUE AND c.status = 'ready'`)
	if err != nil {
		return err
	}
	defer rows.Close()

	var userIDs []uuid.UUID
	for rows.Next() {
		var userID string
		if err := rows.Scan(&userID); err != nil {
			slog.Warn("periodic search: scan user_id", "err", err)
			continue
		}
		uid, err := uuid.Parse(userID)
		if err != nil {
			continue
		}
		userIDs = append(userIDs, uid)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, uid := range userIDs {
		if err := w.Enqueuer.EnqueueSearchJobs(ctx, uid, &SearchJobsArgs{DayRange: 7}); err != nil {
			slog.Error("periodic search: enqueue", "user_id", uid, "err", err)
		}
	}
	return nil
}
