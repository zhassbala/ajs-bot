package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"cv-extractor/internal/models"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type SearchRun struct {
	ID                uuid.UUID
	UserID            uuid.UUID
	Status            string
	ProgressChatID    int64
	ProgressMessageID int
	CreatedAt         time.Time
	DeadlineAt        time.Time
	ReadyAt           *time.Time
	PlannedAt         *time.Time
	FinishedAt        *time.Time
	Fetched           int
	NewMatches        int
	SourceErrors      int
	UnfinishedMatches int
	Partial           bool
}

type SearchRunsRepo struct {
	pool *pgxpool.Pool
}

func NewSearchRunsRepo(pool *pgxpool.Pool) *SearchRunsRepo {
	return &SearchRunsRepo{pool: pool}
}

const searchRunColumns = `id, user_id, status, progress_chat_id, progress_message_id,
	created_at, deadline_at, ready_at, planned_at, finished_at, fetched, new_matches,
	source_errors, unfinished_matches, partial`

func scanSearchRun(row pgx.Row) (*SearchRun, error) {
	var run SearchRun
	err := row.Scan(&run.ID, &run.UserID, &run.Status, &run.ProgressChatID, &run.ProgressMessageID,
		&run.CreatedAt, &run.DeadlineAt, &run.ReadyAt, &run.PlannedAt, &run.FinishedAt,
		&run.Fetched, &run.NewMatches, &run.SourceErrors, &run.UnfinishedMatches, &run.Partial)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &run, nil
}

// Start creates a run and its River jobs in one transaction, or returns the active run.
func (r *SearchRunsRepo) Start(ctx context.Context, userID uuid.UUID, chatID int64, messageID int, enqueue func(pgx.Tx, SearchRun) error) (*SearchRun, bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))

	// Lock per user so simultaneous commands return one committed result.
	var owner uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id = $1 FOR NO KEY UPDATE`, userID).Scan(&owner); err != nil {
		return nil, false, fmt.Errorf("lock search owner: %w", err)
	}
	query := `SELECT ` + searchRunColumns + ` FROM search_runs WHERE user_id = $1 AND finished_at IS NULL`
	active, err := scanSearchRun(tx.QueryRow(ctx, query, userID))
	if err != nil || active != nil {
		return active, false, err
	}
	query = `INSERT INTO search_runs (user_id, progress_chat_id, progress_message_id)
		VALUES ($1, $2, $3) RETURNING ` + searchRunColumns
	run, err := scanSearchRun(tx.QueryRow(ctx, query, userID, chatID, messageID))
	if err != nil {
		return nil, false, fmt.Errorf("insert search run: %w", err)
	}
	if err := enqueue(tx, *run); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, false, fmt.Errorf("commit search run: %w", err)
	}
	return run, true, nil
}

func (r *SearchRunsRepo) GetByID(ctx context.Context, runID uuid.UUID) (*SearchRun, error) {
	return scanSearchRun(r.pool.QueryRow(ctx, `SELECT `+searchRunColumns+` FROM search_runs WHERE id = $1`, runID))
}

func (r *SearchRunsRepo) CallRecorded(ctx context.Context, runID uuid.UUID, source, queryKey string) (bool, error) {
	var exists bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM search_run_calls
		WHERE run_id = $1 AND source = $2 AND query_key = $3)`, runID, source, queryKey).Scan(&exists)
	return exists, err
}

type SearchCall struct {
	Fetched          int
	NewVacancies     int
	UpdatedVacancies int
	NewMatches       int
	Failed           bool
}

// RecordCall checkpoints completed provider queries and all durable effects of their import.
func (r *SearchRunsRepo) RecordCall(ctx context.Context, runID uuid.UUID, source, queryKey string, record func(pgx.Tx) (SearchCall, error)) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))

	var active bool
	err = tx.QueryRow(ctx, `SELECT ready_at IS NULL AND planned_at IS NULL AND deadline_at > clock_timestamp()
		FROM search_runs WHERE id = $1 FOR UPDATE`, runID).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !active {
		return nil
	}
	if err != nil {
		return err
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM search_run_calls
		WHERE run_id = $1 AND source = $2 AND query_key = $3)`, runID, source, queryKey).Scan(&exists); err != nil || exists {
		return err
	}
	call, err := record(tx)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO search_run_calls
		(run_id, source, query_key, fetched, new_vacancies, updated_vacancies, failed)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, runID, source, queryKey, call.Fetched, call.NewVacancies, call.UpdatedVacancies, call.Failed); err != nil {
		return err
	}
	sourceErrors := 0
	if call.Failed {
		sourceErrors = 1
	}
	if _, err := tx.Exec(ctx, `UPDATE search_runs SET fetched = fetched + $2,
		new_matches = new_matches + $3, source_errors = source_errors + $4 WHERE id = $1`,
		runID, call.Fetched, call.NewMatches, sourceErrors); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *SearchRunsRepo) TrackVacancies(ctx context.Context, tx pgx.Tx, runID uuid.UUID, source string, vacancyIDs []uuid.UUID) error {
	_, err := tx.Exec(ctx, `INSERT INTO search_run_vacancies (run_id, source, vacancy_id)
		SELECT $1, $2, id FROM unnest($3::uuid[]) imported(id)
		ON CONFLICT DO NOTHING`, runID, source, vacancyIDs)
	return err
}

func (r *SearchRunsRepo) TrackMatch(ctx context.Context, tx pgx.Tx, runID, cvID, vacancyID uuid.UUID, minimumScore int) (created, needsScoring bool, err error) {
	tag, err := tx.Exec(ctx, `INSERT INTO matches (cv_id, vacancy_id) VALUES ($1, $2)
		ON CONFLICT (cv_id, vacancy_id) DO NOTHING`, cvID, vacancyID)
	if err != nil {
		return false, false, err
	}
	var matchID uuid.UUID
	var status models.MatchStatus
	if err := tx.QueryRow(ctx, `SELECT id, status FROM matches WHERE cv_id = $1 AND vacancy_id = $2`, cvID, vacancyID).Scan(&matchID, &status); err != nil {
		return false, false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO search_run_matches (run_id, match_id, minimum_score)
		VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, runID, matchID, minimumScore); err != nil {
		return false, false, err
	}
	return tag.RowsAffected() > 0, status == models.MatchStatusNew, nil
}

func (r *SearchRunsRepo) QueueScoring(ctx context.Context, tx pgx.Tx, runID, vacancyID uuid.UUID) (bool, error) {
	tag, err := tx.Exec(ctx, `INSERT INTO search_run_scoring (run_id, vacancy_id)
		VALUES ($1, $2) ON CONFLICT DO NOTHING`, runID, vacancyID)
	return tag.RowsAffected() > 0, err
}

func (r *SearchRunsRepo) MarkReady(ctx context.Context, runID uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `UPDATE search_runs SET ready_at = clock_timestamp(), status = 'scoring'
		WHERE id = $1 AND ready_at IS NULL AND planned_at IS NULL AND deadline_at > clock_timestamp()`, runID)
	return err
}

func (r *SearchRunsRepo) ListNewMatchesForVacancy(ctx context.Context, runID, vacancyID uuid.UUID) ([]models.Match, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+matchColumns+` FROM matches m
		JOIN search_run_matches rm ON rm.match_id = m.id
		WHERE rm.run_id = $1 AND m.vacancy_id = $2 AND m.status = 'new' ORDER BY m.id`, runID, vacancyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var matches []models.Match
	for rows.Next() {
		m, err := scanMatch(rows)
		if err != nil {
			return nil, err
		}
		matches = append(matches, *m)
	}
	return matches, rows.Err()
}

func (r *SearchRunsRepo) FinishScoring(ctx context.Context, runID, vacancyID uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `UPDATE search_run_scoring SET finished_at = clock_timestamp()
		WHERE run_id = $1 AND vacancy_id = $2 AND finished_at IS NULL`, runID, vacancyID)
	return err
}

const pruneFinishedSearchRunBatch = 500

// PruneFinished drops journal rows the bot no longer reads for runs finished
// before the cutoff. The run row stays, and confirmed or ambiguous deliveries
// stay so a later search does not send the same role again.
func (r *SearchRunsRepo) PruneFinished(ctx context.Context, finishedBefore time.Time) (int, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))

	rows, err := tx.Query(ctx, `
		SELECT id FROM search_runs
		WHERE finished_at IS NOT NULL AND finished_at < $1
		  AND (
			EXISTS (SELECT 1 FROM search_run_vacancies v WHERE v.run_id = search_runs.id)
			OR EXISTS (SELECT 1 FROM search_run_calls c WHERE c.run_id = search_runs.id)
			OR EXISTS (SELECT 1 FROM search_run_scoring s WHERE s.run_id = search_runs.id)
			OR EXISTS (SELECT 1 FROM search_run_prefiltered p WHERE p.run_id = search_runs.id)
			OR EXISTS (SELECT 1 FROM search_run_matches m WHERE m.run_id = search_runs.id)
			OR EXISTS (SELECT 1 FROM search_run_delivery_attempts a WHERE a.run_id = search_runs.id)
			OR EXISTS (
				SELECT 1 FROM search_run_deliveries d
				WHERE d.run_id = search_runs.id AND d.status NOT IN ('confirmed', 'ambiguous')
			)
		  )
		ORDER BY finished_at
		LIMIT $2
		FOR UPDATE`, finishedBefore, pruneFinishedSearchRunBatch)
	if err != nil {
		return 0, fmt.Errorf("select finished search runs: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return 0, fmt.Errorf("select finished search runs: %w", err)
	}
	if len(ids) == 0 {
		return 0, tx.Commit(ctx)
	}

	statements := []string{
		`DELETE FROM search_run_delivery_attempts WHERE run_id = ANY($1)`,
		`DELETE FROM search_run_deliveries WHERE run_id = ANY($1) AND status NOT IN ('confirmed', 'ambiguous')`,
		`DELETE FROM search_run_vacancies WHERE run_id = ANY($1)`,
		`DELETE FROM search_run_calls WHERE run_id = ANY($1)`,
		`DELETE FROM search_run_scoring WHERE run_id = ANY($1)`,
		`DELETE FROM search_run_prefiltered WHERE run_id = ANY($1)`,
		`DELETE FROM search_run_matches WHERE run_id = ANY($1)`,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(ctx, statement, ids); err != nil {
			return 0, fmt.Errorf("prune finished search runs: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("prune finished search runs: %w", err)
	}
	return len(ids), nil
}
