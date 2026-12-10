package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	LLMOperationCV     = "cv"
	LLMOperationSearch = "search"
	LLMOperationDraft  = "draft"
	LLMOperationShadow = "shadow"

	LLMDailyLimit  = 100
	LLMSearchLimit = 70
)

var ErrLLMBudgetExhausted = errors.New("daily OpenAI budget exhausted")

type LLMCall struct {
	Operation string
	Model     string
	Source    string
	RunID     *uuid.UUID
	PairID    *uuid.UUID
}

type LLMCallResult struct {
	Outcome               string
	LatencyMS             int64
	InputTokens           *int64
	CachedInputTokens     *int64
	OutputTokens          *int64
	ReasoningOutputTokens *int64
	TotalTokens           *int64
	CostUSD               *float64
}

type LLMBudgetRepo struct {
	pool *pgxpool.Pool
}

func NewLLMBudgetRepo(pool *pgxpool.Pool) *LLMBudgetRepo {
	return &LLMBudgetRepo{pool: pool}
}

// Reserve increments the daily counters and records an attempt in the same statement.
func (r *LLMBudgetRepo) Reserve(ctx context.Context, call LLMCall) (int64, error) {
	var id int64
	err := r.pool.QueryRow(ctx, `
		WITH reserved AS (
			INSERT INTO llm_daily_budget (day, total_attempts, search_attempts)
			VALUES ((clock_timestamp() AT TIME ZONE 'Asia/Almaty')::date, 1, ($1 = 'search')::int)
			ON CONFLICT (day) DO UPDATE
			SET total_attempts = llm_daily_budget.total_attempts + 1,
				search_attempts = llm_daily_budget.search_attempts + EXCLUDED.search_attempts
			WHERE llm_daily_budget.total_attempts < $6
				AND llm_daily_budget.search_attempts + EXCLUDED.search_attempts <= $7
			RETURNING day
		)
		INSERT INTO llm_calls (day, operation, model, run_id, pair_id, source)
		SELECT day, $1, $2, $3, $4, NULLIF($5, '') FROM reserved
		RETURNING id`, call.Operation, call.Model, call.RunID, call.PairID, call.Source, LLMDailyLimit, LLMSearchLimit).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrLLMBudgetExhausted
	}
	if err != nil {
		return 0, fmt.Errorf("reserve OpenAI call: %w", err)
	}
	return id, nil
}

func (r *LLMBudgetRepo) Complete(ctx context.Context, id int64, result LLMCallResult) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE llm_calls SET finished_at = clock_timestamp(), outcome = $2, latency_ms = $3,
			input_tokens = $4, cached_input_tokens = $5, output_tokens = $6,
			reasoning_output_tokens = $7, total_tokens = $8, cost_usd = $9
		WHERE id = $1 AND finished_at IS NULL`, id, result.Outcome, result.LatencyMS,
		result.InputTokens, result.CachedInputTokens, result.OutputTokens, result.ReasoningOutputTokens, result.TotalTokens, result.CostUSD)
	if err != nil {
		return fmt.Errorf("record OpenAI result: %w", err)
	}
	return nil
}

func (r *LLMBudgetRepo) Today(ctx context.Context) (total, search int, err error) {
	err = r.pool.QueryRow(ctx, `
		SELECT total_attempts, search_attempts FROM llm_daily_budget
		WHERE day = (clock_timestamp() AT TIME ZONE 'Asia/Almaty')::date`).Scan(&total, &search)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return total, search, err
}
