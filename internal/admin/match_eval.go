package admin

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type EvaluationRow struct {
	ID, RunID, CVID, VacancyID          uuid.UUID
	MatchID                             *uuid.UUID
	Source, Sample, GoDecision, State   string
	Model, Rubric                       string
	MinimumScore                        int
	GoScore, ShadowScore                *int
	RequiredUnknown                     *bool
	Geography, WorkAuthorization        *string
	Divergence                          []string
	ManualLabel                         *string
	Attempts, UnknownUsage, UnknownCost int64
	LatencyMS, InputTokens, CachedInput *int64
	OutputTokens, ReasoningOutputTokens *int64
	TotalTokens                         *int64
	CostUSD                             *float64
	Saves, Skips                        int64
}

func (s *Store) Evaluations(ctx context.Context, since time.Time, visit func(EvaluationRow) error) error {
	rows, err := s.pool.Query(ctx, `
		SELECT e.id, e.run_id, e.cv_id, e.vacancy_id, e.match_id, e.source, e.sample,
			e.go_decision, e.state, e.model, e.rubric_version, e.minimum_score, e.go_score,
			c.score, c.required_unknown, c.geography, c.work_authorization, e.divergence, e.manual_label,
			usage.attempt_count, usage.unknown_usage, usage.unknown_cost, usage.latency_ms, usage.input_tokens,
			usage.cached_input, usage.output_tokens, usage.reasoning_output, usage.total_tokens, usage.cost,
			actions.saves, actions.skips
		FROM match_evaluations e
		LEFT JOIN match_eval_cache c ON c.cache_key = e.cache_key
		LEFT JOIN LATERAL (
			SELECT COUNT(*) AS attempt_count, COUNT(*) FILTER (WHERE l.total_tokens IS NULL) AS unknown_usage,
				COUNT(*) FILTER (WHERE l.cost_usd IS NULL) AS unknown_cost, SUM(l.latency_ms) AS latency_ms,
				SUM(l.input_tokens) AS input_tokens, SUM(l.cached_input_tokens) AS cached_input,
				SUM(l.output_tokens) AS output_tokens, SUM(l.reasoning_output_tokens) AS reasoning_output,
				SUM(l.total_tokens) AS total_tokens, SUM(l.cost_usd)::float8 AS cost
			FROM llm_calls l WHERE l.run_id = e.run_id AND l.pair_id = e.id AND l.operation = 'shadow'
		) usage ON TRUE
		LEFT JOIN LATERAL (
			SELECT COUNT(*) FILTER (WHERE a.action = 'save') AS saves, COUNT(*) FILTER (WHERE a.action = 'skip') AS skips
			FROM vacancy_actions a WHERE a.vacancy_id = e.vacancy_id AND a.created_at >= e.created_at
		) actions ON TRUE
		WHERE e.created_at >= $1
		ORDER BY e.created_at, e.run_id, e.sample, e.id
	`, since)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var row EvaluationRow
		if err := rows.Scan(
			&row.ID, &row.RunID, &row.CVID, &row.VacancyID, &row.MatchID, &row.Source, &row.Sample,
			&row.GoDecision, &row.State, &row.Model, &row.Rubric, &row.MinimumScore, &row.GoScore,
			&row.ShadowScore, &row.RequiredUnknown, &row.Geography, &row.WorkAuthorization,
			&row.Divergence, &row.ManualLabel, &row.Attempts, &row.UnknownUsage, &row.UnknownCost,
			&row.LatencyMS, &row.InputTokens, &row.CachedInput, &row.OutputTokens, &row.ReasoningOutputTokens,
			&row.TotalTokens, &row.CostUSD, &row.Saves, &row.Skips,
		); err != nil {
			return err
		}
		if err := visit(row); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Store) LabelEvaluation(ctx context.Context, id uuid.UUID, label string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE match_evaluations SET manual_label = $2 WHERE id = $1`, id, label)
	if err == nil && tag.RowsAffected() == 0 {
		err = errors.New("evaluation pair not found")
	}
	return err
}

type SourceStats struct {
	Source                                           string
	Received, Updated, Unique, Retained, Delivered   int64
	Incremental, Useful, Saves, Skips, FailedQueries int64
	OpenAICost                                       float64
	UnknownCost                                      int64
}

func (s *Store) SourceStats(ctx context.Context, since time.Time) ([]SourceStats, error) {
	rows, err := s.pool.Query(ctx, `
		WITH observations AS (
			SELECT o.run_id, o.source, o.vacancy_id,
				COALESCE(NULLIF(v.canonical_url, ''), NULLIF(v.url, ''), v.id::text) AS listing,
				COALESCE(NULLIF(v.fingerprint, ''), v.id::text) AS cluster
			FROM search_run_vacancies o
			JOIN search_runs r ON r.id = o.run_id
			JOIN vacancies v ON v.id = o.vacancy_id
			WHERE r.created_at >= $1
		), attribution AS (
			SELECT listing, COUNT(DISTINCT source) AS sources FROM observations GROUP BY listing
		), received AS (
			SELECT o.source, COUNT(DISTINCT (o.run_id, o.listing)) AS received,
				COUNT(DISTINCT o.listing) AS unique_listings,
				COUNT(DISTINCT o.listing) FILTER (WHERE a.sources = 1) AS incremental,
				COUNT(DISTINCT o.listing) FILTER (WHERE EXISTS (
					SELECT 1 FROM search_run_matches rm JOIN matches m ON m.id = rm.match_id
					WHERE rm.run_id = o.run_id AND m.vacancy_id = o.vacancy_id AND m.score >= rm.minimum_score
				)) AS retained,
				COUNT(DISTINCT o.listing) FILTER (WHERE EXISTS (
					SELECT 1 FROM search_run_deliveries d JOIN matches m ON m.id = d.match_id
					WHERE d.run_id = o.run_id AND m.vacancy_id = o.vacancy_id AND d.status = 'confirmed'
				)) AS delivered
			FROM observations o JOIN attribution a ON a.listing = o.listing
			GROUP BY o.source
		), provider_calls AS (
			SELECT c.source, SUM(c.updated_vacancies) AS updated, COUNT(*) FILTER (WHERE c.failed) AS failed
			FROM search_run_calls c JOIN search_runs r ON r.id = c.run_id WHERE r.created_at >= $1
			GROUP BY c.source
		), actions AS (
			SELECT v.provider AS source, COUNT(DISTINCT a.cluster_key) FILTER (WHERE a.action = 'save') AS useful,
				COUNT(*) FILTER (WHERE a.action = 'save') AS saves,
				COUNT(*) FILTER (WHERE a.action = 'skip') AS skips
			FROM vacancy_actions a JOIN vacancies v ON v.id = a.vacancy_id WHERE a.created_at >= $1
			GROUP BY v.provider
		), spend AS (
			SELECT source, COALESCE(SUM(cost_usd)::float8, 0) AS cost,
				COUNT(*) FILTER (WHERE cost_usd IS NULL) AS unknown_cost
			FROM llm_calls WHERE reserved_at >= $1 AND source IS NOT NULL GROUP BY source
		)
		SELECT sources.source, COALESCE(r.received, 0), COALESCE(p.updated, 0), COALESCE(r.unique_listings, 0),
			COALESCE(r.retained, 0), COALESCE(r.delivered, 0), COALESCE(r.incremental, 0),
			COALESCE(a.useful, 0), COALESCE(a.saves, 0), COALESCE(a.skips, 0), COALESCE(p.failed, 0),
			COALESCE(s.cost, 0), COALESCE(s.unknown_cost, 0)
		FROM (SELECT source FROM received UNION SELECT source FROM provider_calls
			UNION SELECT source FROM actions UNION SELECT source FROM spend) sources
		LEFT JOIN received r USING (source) LEFT JOIN provider_calls p USING (source)
		LEFT JOIN actions a USING (source) LEFT JOIN spend s USING (source)
		ORDER BY sources.source
	`, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (SourceStats, error) {
		var stat SourceStats
		err := row.Scan(&stat.Source, &stat.Received, &stat.Updated, &stat.Unique, &stat.Retained, &stat.Delivered,
			&stat.Incremental, &stat.Useful, &stat.Saves, &stat.Skips, &stat.FailedQueries, &stat.OpenAICost, &stat.UnknownCost)
		return stat, err
	})
}

func (s *Store) FinishedSearchesSince(ctx context.Context, since time.Time) (int64, error) {
	var count int64
	err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM search_runs WHERE finished_at >= $1`, since).Scan(&count)
	return count, err
}

type SearchProgress struct {
	ID                       uuid.UUID
	Status                   string
	DeadlineAt               time.Time
	Fetched, New, Unfinished int
}

func (s *Store) SearchProgress(ctx context.Context) ([]SearchProgress, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, status, deadline_at, fetched, new_matches, unfinished_matches
		FROM search_runs ORDER BY (finished_at IS NULL) DESC, created_at DESC LIMIT 5`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (SearchProgress, error) {
		var run SearchProgress
		err := row.Scan(&run.ID, &run.Status, &run.DeadlineAt, &run.Fetched, &run.New, &run.Unfinished)
		return run, err
	})
}
