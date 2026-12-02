package db

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func (*SearchRunsRepo) TrackPrefiltered(ctx context.Context, tx pgx.Tx, runID, cvID, vacancyID uuid.UUID, minimum int) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO search_run_prefiltered (run_id, cv_id, vacancy_id, minimum_score)
		VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, runID, cvID, vacancyID, minimum)
	return err
}

type ShadowRepo struct {
	pool *pgxpool.Pool
}

func NewShadowRepo(pool *pgxpool.Pool) *ShadowRepo { return &ShadowRepo{pool: pool} }

type ShadowPair struct {
	ID, RunID, CVID, VacancyID uuid.UUID
	MinimumScore               int
	GoDecision, State          string
}

type ShadowResult struct {
	Score             int
	RequiredUnknown   bool
	Geography         string
	WorkAuthorization string
	Evidence          json.RawMessage
}

func (r *ShadowRepo) Schedule(ctx context.Context, runID uuid.UUID, model, rubric string, enqueue func(pgx.Tx, uuid.UUID) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	rows, err := tx.Query(ctx, `
		WITH candidates AS (
			SELECT m.id AS match_id, m.cv_id, m.vacancy_id, rm.minimum_score, m.score,
				CASE
					WHEN m.status = 'excluded' THEN 'excluded'
					WHEN m.score >= rm.minimum_score THEN 'eligible'
					ELSE 'below_threshold'
				END AS decision,
				CASE
					WHEN m.status = 'excluded' THEN 'weak'
					WHEN m.score >= LEAST(100, rm.minimum_score + 10) THEN 'strong'
					WHEN abs(m.score - rm.minimum_score) <= 10 THEN 'borderline'
					ELSE 'weak'
				END AS sample
			FROM search_run_matches rm JOIN matches m ON m.id = rm.match_id
			WHERE rm.run_id = $1 AND (m.score IS NOT NULL OR m.status = 'excluded')
			UNION ALL
			SELECT NULL::uuid, filtered.cv_id, filtered.vacancy_id, filtered.minimum_score, NULL::integer,
				'prefiltered', 'weak'
			FROM search_run_prefiltered filtered
			WHERE filtered.run_id = $1 AND NOT EXISTS (
				SELECT 1 FROM search_run_matches rm JOIN matches m ON m.id = rm.match_id
				WHERE rm.run_id = $1 AND m.cv_id = filtered.cv_id AND m.vacancy_id = filtered.vacancy_id
			)
		), samples AS (
			SELECT DISTINCT ON (sample) *
			FROM candidates
			ORDER BY sample,
				CASE
					WHEN sample = 'strong' THEN -score
					WHEN sample = 'borderline' THEN abs(score - minimum_score)
					WHEN decision = 'prefiltered' THEN -2
					WHEN decision = 'excluded' THEN -1
					ELSE score
				END, cv_id, vacancy_id
		)
		INSERT INTO match_evaluations (run_id, match_id, cv_id, vacancy_id, source, sample, minimum_score,
			go_score, go_decision, model, rubric_version)
		SELECT $1, s.match_id, s.cv_id, s.vacancy_id, v.provider, s.sample, s.minimum_score,
			s.score, s.decision, $2, $3
		FROM samples s JOIN vacancies v ON v.id = s.vacancy_id
		JOIN search_runs run ON run.id = $1 AND run.finished_at IS NOT NULL
		ON CONFLICT DO NOTHING RETURNING id`, runID, model, rubric)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := enqueue(tx, id); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (r *ShadowRepo) Get(ctx context.Context, id uuid.UUID) (*ShadowPair, error) {
	var pair ShadowPair
	err := r.pool.QueryRow(ctx, `
		SELECT id, run_id, cv_id, vacancy_id, minimum_score, go_decision, state
		FROM match_evaluations WHERE id = $1`, id).Scan(
		&pair.ID, &pair.RunID, &pair.CVID, &pair.VacancyID, &pair.MinimumScore, &pair.GoDecision, &pair.State)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &pair, err
}

func (r *ShadowRepo) FindCached(ctx context.Context, key string) (*ShadowResult, error) {
	var result ShadowResult
	err := r.pool.QueryRow(ctx, `
		SELECT score, required_unknown, geography, work_authorization, evidence FROM match_eval_cache WHERE cache_key = $1
	`, key).Scan(&result.Score, &result.RequiredUnknown, &result.Geography, &result.WorkAuthorization, &result.Evidence)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &result, err
}

func (r *ShadowRepo) Complete(ctx context.Context, id uuid.UUID, key, state string, result ShadowResult, divergence []string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if _, err := tx.Exec(ctx, `
		INSERT INTO match_eval_cache (cache_key, score, required_unknown, geography, work_authorization, evidence)
		VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING
	`, key, result.Score, result.RequiredUnknown, result.Geography, result.WorkAuthorization, result.Evidence); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE match_evaluations SET state = $2, cache_key = $3, divergence = $4
		WHERE id = $1 AND state = 'pending'`, id, state, key, divergence); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *ShadowRepo) Skip(ctx context.Context, id uuid.UUID, state string) error {
	_, err := r.pool.Exec(ctx, `UPDATE match_evaluations SET state = $2 WHERE id = $1 AND state = 'pending'`, id, state)
	return err
}
