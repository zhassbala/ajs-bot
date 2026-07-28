package admin

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const jobSelectSQL = `
		SELECT id, state::text, kind, attempt, max_attempts,
			args->>'cv_id', COALESCE(to_json(errors), '[]'::json),
			created_at, scheduled_at, attempted_at, finalized_at,
			attempted_by, args
		FROM river_job`

func (s *Store) ListJobs(ctx context.Context, state, kind string, limit int) ([]JobRow, error) {
	if limit <= 0 {
		limit = 20
	}
	var (
		conds []string
		args  []any
		n     = 1
	)
	if state != "" {
		conds = append(conds, fmt.Sprintf("state = $%d::river_job_state", n))
		args = append(args, state)
		n++
	}
	if kind != "" {
		conds = append(conds, fmt.Sprintf("kind = $%d", n))
		args = append(args, kind)
		n++
	}
	q := jobSelectSQL
	if len(conds) > 0 {
		q += ` WHERE ` + strings.Join(conds, " AND ")
	}
	q += fmt.Sprintf(` ORDER BY id DESC LIMIT $%d`, n)
	args = append(args, limit)

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanJobs(rows)
}

func (s *Store) ListActiveJobs(ctx context.Context, kind string, limit int) ([]JobRow, error) {
	if limit <= 0 {
		limit = 20
	}
	q := jobSelectSQL + `
		WHERE state IN ('available', 'running', 'retryable', 'scheduled', 'pending')`
	args := []any{}
	n := 1
	if kind != "" {
		q += fmt.Sprintf(` AND kind = $%d`, n)
		args = append(args, kind)
		n++
	}
	q += fmt.Sprintf(` ORDER BY
		CASE state
			WHEN 'running' THEN 0
			WHEN 'available' THEN 1
			WHEN 'retryable' THEN 2
			WHEN 'scheduled' THEN 3
			ELSE 4
		END,
		id ASC
		LIMIT $%d`, n)
	args = append(args, limit)

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanJobs(rows)
}

func (s *Store) ListJobsForCV(ctx context.Context, cvID uuid.UUID, limit int) ([]JobRow, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, jobSelectSQL+`
		WHERE args->>'cv_id' = $1
		ORDER BY id DESC
		LIMIT $2`, cvID.String(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanJobs(rows)
}

func (s *Store) GetJob(ctx context.Context, id int64) (*JobRow, error) {
	row := s.pool.QueryRow(ctx, jobSelectSQL+` WHERE id = $1`, id)
	j, err := scanJob(row)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return j, nil
}

func scanJobs(rows pgx.Rows) ([]JobRow, error) {
	var out []JobRow
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

func scanJob(row pgx.Row) (*JobRow, error) {
	var j JobRow
	err := row.Scan(
		&j.ID, &j.State, &j.Kind, &j.Attempt, &j.MaxAttempts,
		&j.CVID, &j.Errors, &j.CreatedAt, &j.ScheduledAt, &j.AttemptedAt, &j.FinalizedAt,
		&j.AttemptedBy, &j.Args,
	)
	if err != nil {
		return nil, err
	}
	return &j, nil
}
