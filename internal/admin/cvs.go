package admin

import (
	"context"
	"fmt"
	"time"

	"cv-extractor/internal/models"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Store) GetLeader(ctx context.Context) (*Leader, error) {
	var l Leader
	err := s.pool.QueryRow(ctx, `
		SELECT name, leader_id, elected_at, expires_at, expires_at > NOW()
		FROM river_leader
		LIMIT 1`).Scan(&l.Name, &l.LeaderID, &l.ElectedAt, &l.ExpiresAt, &l.Alive)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("river_leader: %w", err)
	}
	return &l, nil
}

func (s *Store) CVCounts(ctx context.Context) ([]Count, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT status::text, count(*) FROM cvs GROUP BY status ORDER BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCounts(rows)
}

func (s *Store) JobCounts(ctx context.Context) ([]Count, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT state::text, count(*) FROM river_job GROUP BY state ORDER BY state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCounts(rows)
}

func scanCounts(rows pgx.Rows) ([]Count, error) {
	var out []Count
	for rows.Next() {
		var c Count
		if err := rows.Scan(&c.Key, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ListCVs(ctx context.Context, status string, limit int) ([]CVRow, error) {
	if limit <= 0 {
		limit = 20
	}
	q := `
		SELECT id, user_id, title, status::text, error_message, created_at, updated_at,
			NOW() - updated_at
		FROM cvs`
	args := []any{}
	if status != "" {
		q += ` WHERE status = $1`
		args = append(args, status)
		q += ` ORDER BY updated_at DESC LIMIT $2`
		args = append(args, limit)
	} else {
		q += ` ORDER BY updated_at DESC LIMIT $1`
		args = append(args, limit)
	}
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCVs(rows)
}

func (s *Store) ListStuckCVs(ctx context.Context, olderThan time.Duration, limit int) ([]CVRow, error) {
	if limit <= 0 {
		limit = 50
	}
	if olderThan <= 0 {
		olderThan = 15 * time.Minute
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, user_id, title, status::text, error_message, created_at, updated_at,
			NOW() - updated_at
		FROM cvs
		WHERE status IN ('pending', 'processing')
		  AND updated_at < NOW() - $1::interval
		ORDER BY updated_at ASC
		LIMIT $2`, olderThan.String(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanCVs(rows)
}

func scanCVs(rows pgx.Rows) ([]CVRow, error) {
	var out []CVRow
	for rows.Next() {
		var r CVRow
		var status string
		if err := rows.Scan(&r.ID, &r.UserID, &r.Title, &status, &r.ErrorMessage,
			&r.CreatedAt, &r.UpdatedAt, &r.Age); err != nil {
			return nil, err
		}
		r.Status = models.CVStatus(status)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetCV(ctx context.Context, id uuid.UUID) (*CVRow, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT id, user_id, title, status::text, error_message, created_at, updated_at,
			NOW() - updated_at
		FROM cvs WHERE id = $1`, id)
	var r CVRow
	var status string
	err := row.Scan(&r.ID, &r.UserID, &r.Title, &status, &r.ErrorMessage,
		&r.CreatedAt, &r.UpdatedAt, &r.Age)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	r.Status = models.CVStatus(status)
	return &r, nil
}

// ResetCVForRequeue sets CV back to pending and clears the error.
func (s *Store) ResetCVForRequeue(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE cvs SET status = 'pending', error_message = NULL, updated_at = NOW()
		WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (s *Store) OldestAvailableAge(ctx context.Context) (*time.Duration, error) {
	var age *time.Duration
	err := s.pool.QueryRow(ctx, `
		SELECT NOW() - MIN(created_at)
		FROM river_job
		WHERE state = 'available'`).Scan(&age)
	if err != nil {
		return nil, err
	}
	return age, nil
}

func (s *Store) Overview(ctx context.Context, stuckOlderThan time.Duration) (*Overview, error) {
	ov := &Overview{}
	var err error

	ov.Leader, err = s.GetLeader(ctx)
	if err != nil {
		return nil, err
	}
	ov.CVCounts, err = s.CVCounts(ctx)
	if err != nil {
		return nil, err
	}
	ov.JobCounts, err = s.JobCounts(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range ov.JobCounts {
		if c.Key == "running" {
			ov.RunningCount = c.Count
		}
	}
	ov.StuckCVs, err = s.ListStuckCVs(ctx, stuckOlderThan, 10)
	if err != nil {
		return nil, err
	}
	ov.ActiveJobs, err = s.ListActiveJobs(ctx, "digest_cv", 10)
	if err != nil {
		return nil, err
	}

	ov.OldestAvail, err = s.OldestAvailableAge(ctx)
	if err != nil {
		return nil, err
	}
	return ov, nil
}
