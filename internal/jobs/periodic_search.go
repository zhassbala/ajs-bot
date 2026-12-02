package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"cv-extractor/internal/config"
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
	CVs             *db.CVsRepo
	Enqueuer        JobEnqueuer
	Enabled         bool
	AllowedUsername string
}

func (w *PeriodicSearchWorker) Timeout(*river.Job[PeriodicSearchArgs]) time.Duration {
	return 5 * time.Minute
}

func (w *PeriodicSearchWorker) Work(ctx context.Context, job *river.Job[PeriodicSearchArgs]) error {
	if !w.Enabled {
		return nil
	}
	query := `
		SELECT DISTINCT c.user_id::text
		FROM cvs c
		JOIN users u ON u.id = c.user_id
		WHERE c.is_active = TRUE AND c.status = 'ready'`
	var args []any
	if allowed := config.NormalizeTelegramUsername(w.AllowedUsername); allowed != "" {
		query += ` AND u.telegram_username = $1`
		args = append(args, allowed)
	}
	rows, err := w.CVs.Pool().Query(ctx, query, args...)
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
	rows.Close()

	for _, uid := range userIDs {
		if err := w.Enqueuer.EnqueueSearchJobs(ctx, uid, &SearchJobsArgs{DayRange: defaultPeriodicDayRange}); err != nil && !errors.Is(err, ErrSearchActive) {
			slog.Error("periodic search: enqueue", "user_id", uid, "err", err)
		}
	}
	return nil
}
