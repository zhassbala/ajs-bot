package bot

import (
	"context"
	"testing"

	"cv-extractor/internal/db"
	"cv-extractor/internal/jobs"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
)

func TestReleasePruneFinishedSearchRuns(t *testing.T) {
	ctx, pool := releaseDatabase(t)
	userID, cvID := seedReleaseUser(t, ctx, pool)
	score := 80
	matchID := seedReleaseMatch(t, ctx, pool, cvID, "prune-role", "Go Prune", "Worldwide", "prune-role", "scored", &score)
	var vacancyID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT vacancy_id FROM matches WHERE id = $1`, matchID).Scan(&vacancyID); err != nil {
		t.Fatal(err)
	}

	oldID := seedReleaseRun(t, ctx, pool, userID, "complete", "31 days")
	recentID := seedReleaseRun(t, ctx, pool, userID, "complete", "1 day")
	activeID := seedReleaseRun(t, ctx, pool, userID, "searching", "")
	outcomesID := seedReleaseRun(t, ctx, pool, userID, "complete", "40 days")

	seedReleaseRunJournal(t, ctx, pool, oldID, cvID, vacancyID, matchID)
	seedReleaseRunJournal(t, ctx, pool, recentID, cvID, vacancyID, matchID)
	seedReleaseRunJournal(t, ctx, pool, activeID, cvID, vacancyID, matchID)
	releaseExec(t, ctx, pool, `INSERT INTO search_run_deliveries (run_id, cluster_key, match_id, position, status)
		VALUES ($1, 'confirmed', $2, 1, 'confirmed'), ($1, 'ambiguous', $2, 2, 'ambiguous')`, oldID, matchID)
	releaseExec(t, ctx, pool, `INSERT INTO search_run_delivery_attempts
		(run_id, cluster_key, river_job_id, river_attempt, status)
		VALUES ($1, 'confirmed', 11, 1, 'confirmed')`, oldID)
	releaseExec(t, ctx, pool, `INSERT INTO search_run_deliveries (run_id, cluster_key, match_id, position, status)
		VALUES ($1, 'confirmed', $2, 0, 'confirmed')`, outcomesID, matchID)

	for _, name := range []string{"matches_cv_status", "matches_vacancy_open", "search_runs_finished"} {
		if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM pg_indexes
			WHERE schemaname = current_schema() AND indexname = $1`, name); got != 1 {
			t.Fatalf("index %s count = %d", name, got)
		}
	}
	for _, name := range []string{"idx_matches_status", "idx_matches_cv_id", "idx_vacancies_fingerprint"} {
		if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM pg_indexes
			WHERE schemaname = current_schema() AND indexname = $1`, name); got != 0 {
			t.Fatalf("dropped index %s still present", name)
		}
	}

	worker := &jobs.PruneSearchRunsWorker{Runs: db.NewSearchRunsRepo(pool)}
	if err := worker.Work(ctx, &river.Job[jobs.PruneSearchRunsArgs]{}); err != nil {
		t.Fatalf("prune finished search runs: %v", err)
	}

	assertReleaseRunJournal(t, ctx, pool, oldID, false)
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM search_run_deliveries
		WHERE run_id = $1 AND status = 'confirmed'`, oldID); got != 1 {
		t.Fatalf("old confirmed deliveries = %d", got)
	}
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM search_run_deliveries
		WHERE run_id = $1 AND status = 'ambiguous'`, oldID); got != 1 {
		t.Fatalf("old ambiguous deliveries = %d", got)
	}
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM search_run_deliveries
		WHERE run_id = $1 AND status = 'failed'`, oldID); got != 0 {
		t.Fatalf("old failed deliveries = %d", got)
	}
	assertReleaseRunJournal(t, ctx, pool, recentID, true)
	assertReleaseRunJournal(t, ctx, pool, activeID, true)
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM search_run_deliveries
		WHERE run_id = $1 AND status = 'confirmed'`, outcomesID); got != 1 {
		t.Fatalf("outcome-only deliveries = %d", got)
	}
	for _, id := range []uuid.UUID{oldID, recentID, activeID, outcomesID} {
		if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM search_runs WHERE id = $1`, id); got != 1 {
			t.Fatalf("search run %s count = %d", id, got)
		}
	}
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM matches WHERE id = $1`, matchID); got != 1 {
		t.Fatalf("match rows = %d", got)
	}
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM vacancies WHERE id = $1`, vacancyID); got != 1 {
		t.Fatalf("vacancy rows = %d", got)
	}

	if err := worker.Work(ctx, &river.Job[jobs.PruneSearchRunsArgs]{}); err != nil {
		t.Fatalf("repeat prune: %v", err)
	}
	assertReleaseRunJournal(t, ctx, pool, recentID, true)
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM search_run_deliveries
		WHERE run_id = $1 AND status IN ('confirmed', 'ambiguous')`, oldID); got != 2 {
		t.Fatalf("repeat prune changed kept deliveries to %d", got)
	}
}

func seedReleaseRun(t *testing.T, ctx context.Context, pool *pgxpool.Pool, userID uuid.UUID, status, age string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	var err error
	if age == "" {
		err = pool.QueryRow(ctx, `INSERT INTO search_runs (user_id, status) VALUES ($1, $2) RETURNING id`, userID, status).Scan(&id)
	} else {
		err = pool.QueryRow(ctx, `INSERT INTO search_runs (user_id, status, finished_at)
			VALUES ($1, $2, clock_timestamp() - $3::interval) RETURNING id`, userID, status, age).Scan(&id)
	}
	if err != nil {
		t.Fatalf("seed search run: %v", err)
	}
	return id
}

func seedReleaseRunJournal(t *testing.T, ctx context.Context, pool *pgxpool.Pool, runID, cvID, vacancyID, matchID uuid.UUID) {
	t.Helper()
	releaseExec(t, ctx, pool, `INSERT INTO search_run_vacancies (run_id, source, vacancy_id) VALUES ($1, 'workable', $2)`, runID, vacancyID)
	releaseExec(t, ctx, pool, `INSERT INTO search_run_calls
		(run_id, source, query_key, fetched, new_vacancies, updated_vacancies, failed)
		VALUES ($1, 'workable', 'q', 1, 1, 0, false)`, runID)
	releaseExec(t, ctx, pool, `INSERT INTO search_run_matches (run_id, match_id, minimum_score) VALUES ($1, $2, 60)`, runID, matchID)
	releaseExec(t, ctx, pool, `INSERT INTO search_run_scoring (run_id, vacancy_id) VALUES ($1, $2)`, runID, vacancyID)
	releaseExec(t, ctx, pool, `INSERT INTO search_run_prefiltered (run_id, cv_id, vacancy_id, minimum_score) VALUES ($1, $2, $3, 60)`, runID, cvID, vacancyID)
	releaseExec(t, ctx, pool, `INSERT INTO search_run_deliveries (run_id, cluster_key, match_id, position, status)
		VALUES ($1, 'failed', $2, 0, 'failed')`, runID, matchID)
	releaseExec(t, ctx, pool, `INSERT INTO search_run_delivery_attempts
		(run_id, cluster_key, river_job_id, river_attempt, status)
		VALUES ($1, 'failed', 7, 1, 'failed')`, runID)
}

func assertReleaseRunJournal(t *testing.T, ctx context.Context, pool *pgxpool.Pool, runID uuid.UUID, present bool) {
	t.Helper()
	want := 0
	if present {
		want = 1
	}
	tables := []string{
		"search_run_vacancies",
		"search_run_calls",
		"search_run_matches",
		"search_run_scoring",
		"search_run_prefiltered",
		"search_run_delivery_attempts",
	}
	for _, table := range tables {
		got := releaseCount(t, ctx, pool, `SELECT count(*) FROM `+table+` WHERE run_id = $1`, runID)
		if got != want {
			t.Fatalf("%s rows for %s = %d, want %d", table, runID, got, want)
		}
	}
}
