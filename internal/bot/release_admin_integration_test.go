package bot

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"cv-extractor/internal/admin"
	"cv-extractor/internal/db"
	"cv-extractor/internal/jobs"
	"cv-extractor/internal/models"
	"cv-extractor/internal/openai"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestReleaseAdminReports(t *testing.T) {
	ctx, pool := releaseDatabase(t)
	userID, cvID := seedReleaseUser(t, ctx, pool)
	since := time.Now().Add(-time.Hour)
	score := 90
	matchID := seedReleaseMatch(t, ctx, pool, cvID, "metrics-role", "Go Metrics", "Worldwide", "metrics-role", "sent", &score)
	var vacancyID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT vacancy_id FROM matches WHERE id = $1`, matchID).Scan(&vacancyID); err != nil {
		t.Fatal(err)
	}
	var runID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO search_runs (user_id, status, fetched, new_matches, finished_at)
		VALUES ($1, 'complete', 1, 1, clock_timestamp()) RETURNING id`, userID).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	releaseExec(t, ctx, pool, `INSERT INTO search_run_matches (run_id, match_id, minimum_score) VALUES ($1, $2, 75)`, runID, matchID)
	releaseExec(t, ctx, pool, `INSERT INTO search_run_vacancies (run_id, source, vacancy_id) VALUES ($1, 'workable', $2)`, runID, vacancyID)
	releaseExec(t, ctx, pool, `INSERT INTO search_run_calls (run_id, source, query_key, fetched, new_vacancies, updated_vacancies, failed) VALUES
		($1,'workable','observed',1,0,1,false), ($1,'workable','failed',0,0,0,true)`, runID)
	releaseExec(t, ctx, pool, `INSERT INTO search_run_deliveries (run_id, cluster_key, match_id, position, status, telegram_message_id)
		VALUES ($1, 'metrics-role', $2, 0, 'confirmed', 21)`, runID, matchID)
	shadow := db.NewShadowRepo(pool)
	var pairID uuid.UUID
	if err := shadow.Schedule(ctx, runID, openai.DefaultModel, jobs.ShadowRubricVersion, func(_ pgx.Tx, id uuid.UUID) error {
		pairID = id
		return nil
	}); err != nil || pairID == uuid.Nil {
		t.Fatalf("schedule one reportable shadow pair: %v", err)
	}
	divergence := []string{"go_eligible_shadow_below_threshold"}
	if err := shadow.Complete(ctx, pairID, "synthetic-cache-key", "complete", db.ShadowResult{
		Score: 55, RequiredUnknown: true, Geography: "unknown", WorkAuthorization: "unknown", Evidence: json.RawMessage(`[]`),
	}, divergence); err != nil {
		t.Fatal(err)
	}
	budget := db.NewLLMBudgetRepo(pool)
	call, err := budget.Reserve(ctx, db.LLMCall{Operation: db.LLMOperationShadow, Model: openai.DefaultModel, Source: "workable", RunID: &runID, PairID: &pairID})
	if err != nil {
		t.Fatal(err)
	}
	tokens, cost := int64(50), 0.00005
	if err := budget.Complete(ctx, call, db.LLMCallResult{Outcome: "completed", LatencyMS: 23, TotalTokens: &tokens, CostUSD: &cost}); err != nil {
		t.Fatal(err)
	}
	if err := db.NewMatchesRepo(pool).SetClusterStatusWithAction(ctx, userID, "metrics-role",
		models.MatchStatusSaved, []string{string(models.MatchStatusSent)}, matchID, "save"); err != nil {
		t.Fatal(err)
	}

	store := admin.New(pool)
	if err := store.LabelEvaluation(ctx, pairID, "borderline"); err != nil {
		t.Fatalf("label synthetic evaluation: %v", err)
	}
	var rows []admin.EvaluationRow
	if err := store.Evaluations(ctx, since, func(row admin.EvaluationRow) error {
		rows = append(rows, row)
		return nil
	}); err != nil || len(rows) != 1 {
		t.Fatalf("evaluation report returned %d rows: %v", len(rows), err)
	}
	row := rows[0]
	if row.ID != pairID || row.GoScore == nil || *row.GoScore != score || row.ShadowScore == nil || *row.ShadowScore != 55 ||
		row.ManualLabel == nil || *row.ManualLabel != "borderline" || !slices.Equal(row.Divergence, divergence) ||
		row.RequiredUnknown == nil || !*row.RequiredUnknown || row.Saves != 1 || row.Skips != 0 {
		t.Fatalf("unexpected evaluation row: %+v", row)
	}
	if row.Attempts != 1 || row.TotalTokens == nil || *row.TotalTokens != tokens || row.LatencyMS == nil || *row.LatencyMS != 23 ||
		row.CostUSD == nil || *row.CostUSD != cost || row.UnknownUsage != 0 || row.UnknownCost != 0 {
		t.Fatalf("unexpected evaluation usage: %+v", row)
	}
	stats, err := store.SourceStats(ctx, since)
	if err != nil {
		t.Fatalf("read source report: %v", err)
	}
	want := admin.SourceStats{Source: "workable", Received: 1, Updated: 1, Unique: 1, Retained: 1, Delivered: 1,
		Incremental: 1, Useful: 1, Saves: 1, FailedQueries: 1, OpenAICost: cost}
	if len(stats) != 1 || stats[0] != want {
		t.Fatalf("source reports = %+v, want %+v", stats, want)
	}
	progress, err := store.SearchProgress(ctx)
	if err != nil || len(progress) != 1 || progress[0].ID != runID || progress[0].Status != "complete" ||
		progress[0].Fetched != 1 || progress[0].New != 1 || progress[0].DeadlineAt.IsZero() {
		t.Fatalf("search progress = %+v, error = %v", progress, err)
	}
}
