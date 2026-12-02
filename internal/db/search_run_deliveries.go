package db

import (
	"context"
	"errors"
	"time"

	"cv-extractor/internal/match"
	"cv-extractor/internal/models"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	DeliveryPending   = "pending"
	DeliverySending   = "sending"
	DeliveryConfirmed = "confirmed"
	DeliveryFailed    = "failed"
	DeliveryAmbiguous = "ambiguous"
	DeliverySkipped   = "skipped"
)

// Keep the SQL cluster key aligned with match.GroupKey, including legacy whitespace.
const runClusterKeyExpr = "COALESCE(NULLIF(BTRIM(v.fingerprint), ''), v.id::text)"

type SearchDelivery struct {
	ClusterKey string
	MatchID    *uuid.UUID
	Extra      int
	Status     string
}

type SearchDeliveryStats struct {
	Confirmed int
	Failed    int
	Ambiguous int
	Pending   int
}

// PlanDelivery freezes the top qualified cards as soon as tracked scoring completes
// or the run reaches its deadline, whichever comes first.
func (r *SearchRunsRepo) PlanDelivery(ctx context.Context, runID uuid.UUID, region string) (*SearchRun, time.Duration, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))

	run, err := scanSearchRun(tx.QueryRow(ctx, `SELECT `+searchRunColumns+` FROM search_runs WHERE id = $1 FOR UPDATE`, runID))
	if err != nil || run == nil || run.PlannedAt != nil || run.FinishedAt != nil {
		return run, 0, err
	}
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return nil, 0, err
	}
	untilDeadline := run.DeadlineAt.Sub(now)
	if untilDeadline > 0 && run.ReadyAt == nil {
		return run, untilDeadline, nil
	}

	var unfinished, retrying int
	err = tx.QueryRow(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE sc.vacancy_id IS NOT NULL AND sc.finished_at IS NULL)
		FROM search_run_matches rm JOIN matches m ON m.id = rm.match_id
		LEFT JOIN search_run_scoring sc ON sc.run_id = rm.run_id AND sc.vacancy_id = m.vacancy_id
		WHERE rm.run_id = $1 AND m.status = 'new'`, runID).Scan(&unfinished, &retrying)
	if err != nil {
		return nil, 0, err
	}
	if untilDeadline > 0 && retrying > 0 {
		return run, untilDeadline, nil
	}

	cards, err := loadSearchRunCards(ctx, tx, runID, region)
	if err != nil {
		return nil, 0, err
	}
	for position, card := range cards {
		if _, err := tx.Exec(ctx, `INSERT INTO search_run_deliveries (run_id, cluster_key, match_id, position, extra)
			VALUES ($1, $2, $3, $4, $5)`, runID, card.Key, card.Primary.ID, position, card.Extra); err != nil {
			return nil, 0, err
		}
	}
	partial := run.ReadyAt == nil || unfinished > 0 || run.SourceErrors > 0
	run, err = scanSearchRun(tx.QueryRow(ctx, `UPDATE search_runs
		SET planned_at = clock_timestamp(), status = 'delivering', partial = $2, unfinished_matches = $3
		WHERE id = $1 RETURNING `+searchRunColumns, runID, partial, unfinished))
	if err != nil {
		return nil, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, 0, err
	}
	return run, 0, nil
}

func loadSearchRunCards(ctx context.Context, tx pgx.Tx, runID uuid.UUID, region string) ([]match.Cluster, error) {
	rows, err := tx.Query(ctx, `
		WITH eligible AS (
			SELECT m.id, m.score, m.created_at, `+runClusterKeyExpr+` AS cluster_key
			FROM search_run_matches rm JOIN matches m ON m.id = rm.match_id
			JOIN cvs c ON c.id = m.cv_id JOIN vacancies v ON v.id = m.vacancy_id
			WHERE rm.run_id = $1 AND c.status = 'ready' AND c.is_active
			  AND m.status = 'scored' AND m.score >= rm.minimum_score
			  AND `+notHiddenCompanySQL+`
			  AND NOT EXISTS (
				SELECT 1 FROM search_run_deliveries d JOIN search_runs r ON r.id = d.run_id
				WHERE r.user_id = c.user_id AND d.cluster_key = `+runClusterKeyExpr+`
				  AND d.status IN ('confirmed', 'ambiguous')
			  )
		), top AS (
			SELECT cluster_key, MAX(score) AS top_score, MAX(created_at) AS newest
			FROM eligible GROUP BY cluster_key
			ORDER BY top_score DESC, newest DESC, cluster_key LIMIT 7
		)
		SELECT `+matchVacancyColumns+`
		FROM eligible e JOIN top t ON t.cluster_key = e.cluster_key
		JOIN matches m ON m.id = e.id JOIN vacancies v ON v.id = m.vacancy_id
		ORDER BY t.top_score DESC, t.newest DESC, t.cluster_key, m.score DESC, m.created_at DESC, m.id`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var keys []string
	groups := map[string]map[uuid.UUID]struct{}{}
	var candidates []models.MatchWithVacancy
	for rows.Next() {
		mv, err := scanMatchWithVacancy(rows)
		if err != nil {
			return nil, err
		}
		key := match.GroupKey(mv.Vacancy)
		seen := groups[key]
		if seen == nil {
			keys = append(keys, key)
			seen = make(map[uuid.UUID]struct{})
			groups[key] = seen
		}
		seen[mv.VacancyID] = struct{}{}
		candidates = append(candidates, *mv)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	cards := match.AssembleClusters(keys, candidates, region)
	for i, card := range cards {
		cards[i].Extra = len(groups[card.Key]) - 1
	}
	return cards, nil
}

// RecoverDeliveries treats interrupted sends as ambiguous. Telegram cannot
// tell whether a message was accepted if the worker lost the response.
func (r *SearchRunsRepo) RecoverDeliveries(ctx context.Context, runID uuid.UUID, jobID int64, attempt int) error {
	_, err := r.pool.Exec(ctx, `WITH recovered AS (
		UPDATE search_run_deliveries SET status = 'ambiguous', updated_at = clock_timestamp()
		WHERE run_id = $1 AND status = 'sending' AND river_job_id = $2 AND river_attempt < $3
		RETURNING cluster_key, river_attempt
	)
	UPDATE search_run_delivery_attempts a SET status = 'ambiguous', finished_at = clock_timestamp()
	FROM recovered r WHERE a.run_id = $1 AND a.river_job_id = $2
	  AND a.cluster_key = r.cluster_key AND a.river_attempt = r.river_attempt`, runID, jobID, attempt)
	return err
}

func (r *SearchRunsRepo) ListDeliveries(ctx context.Context, runID uuid.UUID) ([]SearchDelivery, error) {
	rows, err := r.pool.Query(ctx, `SELECT cluster_key, match_id, extra, status FROM search_run_deliveries
		WHERE run_id = $1 ORDER BY position`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var deliveries []SearchDelivery
	for rows.Next() {
		var d SearchDelivery
		if err := rows.Scan(&d.ClusterKey, &d.MatchID, &d.Extra, &d.Status); err != nil {
			return nil, err
		}
		deliveries = append(deliveries, d)
	}
	return deliveries, rows.Err()
}

// ClaimDelivery records send intent before any network call. It also honours
// user actions and CV removals since the plan was created.
func (r *SearchRunsRepo) ClaimDelivery(ctx context.Context, runID uuid.UUID, key string, jobID int64, attempt int) (bool, error) {
	var status string
	err := r.pool.QueryRow(ctx, `WITH claimed AS (
		UPDATE search_run_deliveries d
		SET status = CASE WHEN EXISTS (
			SELECT 1 FROM matches m JOIN cvs c ON c.id = m.cv_id JOIN vacancies v ON v.id = m.vacancy_id
			WHERE m.id = d.match_id AND m.status = 'scored' AND c.is_active AND c.status = 'ready'
			  AND `+notHiddenCompanySQL+`
		) THEN 'sending' ELSE 'skipped' END,
		    river_job_id = $3, river_attempt = $4, updated_at = clock_timestamp()
		WHERE run_id = $1 AND cluster_key = $2 AND status IN ('pending', 'failed')
		RETURNING status
	), recorded AS (
		INSERT INTO search_run_delivery_attempts (run_id, cluster_key, river_job_id, river_attempt, status)
		SELECT $1, $2, $3, $4, status FROM claimed WHERE status = 'sending'
	)
	SELECT status FROM claimed`, runID, key, jobID, attempt).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return status == DeliverySending, err
}

func (r *SearchRunsRepo) RecordDelivery(ctx context.Context, run *SearchRun, key string, jobID int64, attempt int, outcome string, messageID, errorCode int) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))

	tag, err := tx.Exec(ctx, `UPDATE search_run_deliveries SET status = $5,
		telegram_message_id = NULLIF($6, 0), telegram_error_code = NULLIF($7, 0), updated_at = clock_timestamp()
		WHERE run_id = $1 AND cluster_key = $2 AND river_job_id = $3 AND river_attempt = $4 AND status = 'sending'`,
		run.ID, key, jobID, attempt, outcome, messageID, errorCode)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE search_run_delivery_attempts SET status = $5,
		telegram_message_id = NULLIF($6, 0), telegram_error_code = NULLIF($7, 0), finished_at = clock_timestamp()
		WHERE run_id = $1 AND cluster_key = $2 AND river_job_id = $3 AND river_attempt = $4`,
		run.ID, key, jobID, attempt, outcome, messageID, errorCode); err != nil {
		return err
	}
	if outcome == DeliveryConfirmed {
		// Preserve save and skip actions that arrived during the Telegram request.
		if _, err := tx.Exec(ctx, `UPDATE matches m SET status = 'sent' FROM vacancies v, cvs c
			WHERE m.vacancy_id = v.id AND m.cv_id = c.id AND c.user_id = $1 AND m.status = 'scored'
			  AND `+runClusterKeyExpr+` = $2`, run.UserID, key); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (r *SearchRunsRepo) DeliveryStats(ctx context.Context, runID uuid.UUID) (SearchDeliveryStats, error) {
	var stats SearchDeliveryStats
	err := r.pool.QueryRow(ctx, `SELECT COUNT(*) FILTER (WHERE status = 'confirmed'),
		COUNT(*) FILTER (WHERE status = 'failed'), COUNT(*) FILTER (WHERE status = 'ambiguous'),
		COUNT(*) FILTER (WHERE status IN ('pending', 'sending'))
		FROM search_run_deliveries WHERE run_id = $1`, runID).Scan(&stats.Confirmed, &stats.Failed, &stats.Ambiguous, &stats.Pending)
	return stats, err
}

func (r *SearchRunsRepo) FinishDelivery(ctx context.Context, runID uuid.UUID, partial bool) (*SearchRun, error) {
	_, err := r.pool.Exec(ctx, `UPDATE search_runs SET finished_at = clock_timestamp(),
		status = CASE WHEN partial OR $2 THEN 'partial' ELSE 'complete' END, partial = partial OR $2
		WHERE id = $1 AND finished_at IS NULL`, runID, partial)
	if err != nil {
		return nil, err
	}
	return r.GetByID(ctx, runID)
}
