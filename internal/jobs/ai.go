package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"cv-extractor/internal/db"
	"cv-extractor/internal/digest"
	"cv-extractor/internal/forms"
	"cv-extractor/internal/openai"

	"github.com/google/uuid"
)

var ErrAIUnavailable = errors.New("OpenAI is not configured")

type AIService struct {
	client *openai.Client
	budget *db.LLMBudgetRepo
}

func NewAIService(client *openai.Client, budget *db.LLMBudgetRepo) *AIService {
	return &AIService{client: client, budget: budget}
}

func (s *AIService) GenerateProfile(ctx context.Context, text string) (digest.CVProfile, error) {
	return callAI(ctx, s, db.LLMCall{Operation: db.LLMOperationCV}, func(ctx context.Context) (digest.CVProfile, openai.Usage, error) {
		return s.client.GenerateProfile(ctx, text)
	})
}

func (s *AIService) generateJobContext(ctx context.Context, runID uuid.UUID, source, text string) (digest.JobContext, error) {
	return callAI(ctx, s, db.LLMCall{Operation: db.LLMOperationSearch, RunID: &runID, Source: source}, func(ctx context.Context) (digest.JobContext, openai.Usage, error) {
		return s.client.GenerateJobContext(ctx, text)
	})
}

func (s *AIService) generateAnswers(ctx context.Context, pairID uuid.UUID, profile digest.CVProfile, job digest.JobContext, fields []forms.Field) ([]digest.FormAnswer, error) {
	return callAI(ctx, s, db.LLMCall{Operation: db.LLMOperationDraft, PairID: &pairID}, func(ctx context.Context) ([]digest.FormAnswer, openai.Usage, error) {
		return s.client.GenerateAnswers(ctx, profile, job, fields)
	})
}

func callAI[T any](ctx context.Context, service *AIService, call db.LLMCall, invoke func(context.Context) (T, openai.Usage, error)) (T, error) {
	var zero T
	if service == nil || service.client == nil || !service.client.Configured() || service.budget == nil {
		return zero, ErrAIUnavailable
	}
	call.Model = service.client.Model()
	id, err := service.budget.Reserve(ctx, call)
	if err != nil {
		return zero, err
	}
	start := time.Now()
	value, usage, callErr := invoke(ctx)
	result := db.LLMCallResult{Outcome: "completed", LatencyMS: time.Since(start).Milliseconds()}
	var apiErr *openai.Error
	switch {
	case errors.As(callErr, &apiErr):
		result.Outcome = string(apiErr.Kind)
	case callErr != nil:
		result.Outcome = "interrupted"
	}
	if usage.Reported {
		input, cached := int64(usage.InputTokens), int64(usage.CachedInputTokens)
		output, reasoning, total := int64(usage.OutputTokens), int64(usage.ReasoningOutputTokens), int64(usage.TotalTokens)
		result.InputTokens, result.CachedInputTokens, result.OutputTokens = &input, &cached, &output
		result.ReasoningOutputTokens, result.TotalTokens = &reasoning, &total
		result.CostUSD = openAICost(call.Model, input, cached, output)
	}

	// A cancelled request still consumed a reservation. Persist its outcome independently.
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := service.budget.Complete(recordCtx, id, result); err != nil {
		slog.Warn("could not record OpenAI call outcome", "call_id", id, "operation", call.Operation)
	}
	slog.Info("OpenAI attempt finished", "call_id", id, "operation", call.Operation, "model", call.Model,
		"run_id", call.RunID, "pair_id", call.PairID, "source", call.Source, "outcome", result.Outcome,
		"latency_ms", result.LatencyMS, "usage_reported", usage.Reported, "input_tokens", loggedInt(result.InputTokens),
		"cached_input_tokens", loggedInt(result.CachedInputTokens), "output_tokens", loggedInt(result.OutputTokens),
		"reasoning_output_tokens", loggedInt(result.ReasoningOutputTokens), "total_tokens", loggedInt(result.TotalTokens),
		"cost_usd", loggedCost(result.CostUSD))

	return value, callErr
}

// OpenAI standard on-demand text prices in USD per million tokens, verified 2026-12-02.
// https://developers.openai.com/api/docs/models/gpt-6-luna
func openAICost(model string, input, cached, output int64) *float64 {
	if model != openai.DefaultModel {
		return nil
	}
	inputRate, cachedRate, outputRate := 0.10, 0.01, 0.50
	if input > 272_000 {
		inputRate, cachedRate, outputRate = 0.20, 0.02, 0.75
	}
	cost := (float64(input-cached)*inputRate + float64(cached)*cachedRate + float64(output)*outputRate) / 1_000_000
	return &cost
}

func loggedInt(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func loggedCost(value *float64) any {
	if value == nil {
		return nil
	}
	return *value
}

func aiRetryAt(err error) time.Time {
	var apiErr *openai.Error
	if errors.As(err, &apiErr) && apiErr.RetryAfter > 0 {
		return time.Now().Add(apiErr.RetryAfter)
	}
	return time.Time{}
}

func permanentAIError(err error) bool {
	if errors.Is(err, db.ErrLLMBudgetExhausted) || errors.Is(err, ErrAIUnavailable) {
		return true
	}
	var apiErr *openai.Error
	return errors.As(err, &apiErr) && !openai.IsRetryable(err)
}
