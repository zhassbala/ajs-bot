package bot

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"cv-extractor/internal/db"
	"cv-extractor/internal/jobs"
	"cv-extractor/internal/openai"
	"cv-extractor/internal/providers"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	tele "gopkg.in/telebot.v3"
)

func TestReleasePrivateAllowlist(t *testing.T) {
	bot, fixture := newReleaseTelegram(t)
	app := &App{Bot: bot, AllowedUsername: "@Release_Owner"}
	check := func(label string, update tele.Update, want bool) {
		t.Helper()
		called := false
		h := app.allowPrivateOwner(func(tele.Context) error { called = true; return nil })
		if err := h(bot.NewContext(update)); err != nil || called != want {
			t.Errorf("%s: next handler called %v, want %v, error %v", label, called, want, err)
		}
	}

	owner := &tele.User{ID: releaseTelegramID, Username: "release_owner"}
	private := &tele.Chat{Type: tele.ChatPrivate, ID: owner.ID}
	ownMessage := &tele.Message{Chat: private, Sender: owner}
	check("allowed private message", tele.Update{Message: ownMessage}, true)
	check("allowed callback", tele.Update{Callback: &tele.Callback{Sender: owner, Message: ownMessage}}, true)
	check("foreign callback", tele.Update{Callback: &tele.Callback{Sender: &tele.User{ID: 99, Username: "someone"}, Message: ownMessage}}, false)
	check("inline callback outside chat", tele.Update{Callback: &tele.Callback{Sender: owner}}, false)
	check("document from group", tele.Update{Message: &tele.Message{
		Chat: &tele.Chat{Type: tele.ChatGroup, ID: -101}, Sender: owner, Document: &tele.Document{},
	}}, false)

	app.AllowedUsername = ""
	check("identify does not run the app", tele.Update{Message: &tele.Message{
		Chat: private, Sender: owner, Text: "/start",
	}}, false)
	texts := fixture.texts("sendMessage", true)
	if len(texts) != 1 || !strings.Contains(texts[0], "641101") || !strings.Contains(texts[0], "@release_owner") {
		t.Fatalf("identity reply = %#v", texts)
	}
}

func TestReleaseShadowSamplingBudgetAndCache(t *testing.T) {
	ctx, pool := releaseDatabase(t)
	userID, cvID := seedReleaseUser(t, ctx, pool)
	strong, borderline := 90, 74
	strongMatch := seedReleaseMatch(t, ctx, pool, cvID, "shadow-strong", "Go and Rust", "Worldwide", "shadow-strong", "sent", &strong)
	borderMatch := seedReleaseMatch(t, ctx, pool, cvID, "shadow-border", "Go Engineer", "Worldwide", "shadow-border", "scored", &borderline)
	weakMatch := seedReleaseMatch(t, ctx, pool, cvID, "shadow-weak", "Systems Engineer", "Worldwide", "shadow-weak", "excluded", nil)
	releaseExec(t, ctx, pool, `UPDATE vacancies SET job_context =
		'{"required_stack":["go","rust"],"seniority":"senior","nice_stack":["docker"],"eligible_regions":["worldwide"]}'`)

	enqueue := releaseEnqueuer(t, pool)
	repo := db.NewShadowRepo(pool)
	schedule := func() (uuid.UUID, map[string]uuid.UUID) {
		t.Helper()
		var runID uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO search_runs (user_id, status, finished_at)
			VALUES ($1,'complete',clock_timestamp()) RETURNING id`, userID).Scan(&runID); err != nil {
			t.Fatal(err)
		}
		for _, id := range []uuid.UUID{strongMatch, borderMatch, weakMatch} {
			releaseExec(t, ctx, pool, `INSERT INTO search_run_matches VALUES ($1,$2,75)`, runID, id)
		}
		for i := 0; i < 2; i++ {
			if err := jobs.ScheduleShadow(ctx, repo, enqueue.Client, openai.DefaultModel, runID); err != nil {
				t.Fatal(err)
			}
		}
		rows, err := pool.Query(ctx, `SELECT id, sample FROM match_evaluations WHERE run_id = $1`, runID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		selection := map[string]uuid.UUID{}
		for rows.Next() {
			var id uuid.UUID
			var sample string
			if err := rows.Scan(&id, &sample); err != nil {
				t.Fatal(err)
			}
			selection[sample] = id
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if len(selection) != 3 || selection["strong"] == uuid.Nil || selection["borderline"] == uuid.Nil || selection["weak"] == uuid.Nil {
			t.Fatalf("unexpected shadow sections: %v", selection)
		}
		return runID, selection
	}
	run, selection := schedule()
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM river_job WHERE queue='shadow' AND kind='shadow_match'`); got != 3 {
		t.Fatalf("shadow enqueued %d jobs after scheduling twice", got)
	}

	var calls atomic.Int64
	client := openai.NewClient("synthetic-key", openai.WithHTTPClient(&http.Client{Transport: releaseTransport(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		calls.Add(1)
		var payload struct {
			Input string `json:"input"`
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			return nil, err
		}
		var prompt openai.AssessmentInput
		if err := json.Unmarshal([]byte(payload.Input), &prompt); err != nil {
			return nil, err
		}
		if strings.Contains(payload.Input, "casey") || strings.Contains(payload.Input, "go_score") ||
			len(prompt.Requirements) != 4 || len(prompt.Facts) < 2 {
			return nil, fmt.Errorf("unexpected or sensitive data in synthetic shadow prompt")
		}
		evaluations := []openai.RequirementAssessment{
			{RequirementID: "r1", Status: openai.AssessmentSupported, FactIDs: []string{"f2"}},
			{RequirementID: "r2", Status: openai.AssessmentUnknown, FactIDs: []string{}},
			{RequirementID: "r3", Status: openai.AssessmentPartial, FactIDs: []string{"f1"}},
			{RequirementID: "r4", Status: openai.AssessmentContradicted, FactIDs: []string{"f2"}},
		}
		return releaseOpenAIResponse(t, map[string]any{"assessments": evaluations}), nil
	})}))

	budget := db.NewLLMBudgetRepo(pool)
	worker := &jobs.ShadowWorker{Repo: repo, CVs: db.NewCVsRepo(pool), Vacancies: db.NewVacanciesRepo(pool),
		AI: jobs.NewAIService(client, budget), Enabled: true}
	work := func(id uuid.UUID) {
		t.Helper()
		job := &river.Job[jobs.ShadowArgs]{Args: jobs.ShadowArgs{PairID: id.String()}, JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: 3}}
		if err := worker.Work(ctx, job); err != nil {
			t.Fatal(err)
		}
	}
	work(selection["strong"])
	var score int
	var unknown bool
	var evidence []byte
	var codes []string
	err := pool.QueryRow(ctx, `SELECT c.score,c.required_unknown,c.evidence,e.divergence
		FROM match_evaluations e JOIN match_eval_cache c USING (cache_key) WHERE e.id=$1`, selection["strong"]).
		Scan(&score, &unknown, &evidence, &codes)
	if err != nil || score != 45 || !unknown || !slices.Contains(codes, "required_unknown") ||
		!strings.Contains(string(evidence), "contradicted") || !strings.Contains(string(evidence), "unknown") {
		t.Fatalf("shadow rubric score=%d unknown=%v codes=%v, err=%v", score, unknown, codes, err)
	}
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM matches WHERE (id=$1 AND score=90 AND status='sent')
		OR (id=$2 AND score=74 AND status='scored') OR (id=$3 AND status='excluded')`, strongMatch, borderMatch, weakMatch); got != 3 {
		t.Fatalf("shadow changed Go scoring: %d original pairs", got)
	}
	_, repeated := schedule()
	work(repeated["strong"])
	if calls.Load() != 1 || releaseCount(t, ctx, pool, `SELECT COUNT(*) FROM match_evaluations WHERE id=$1 AND state='cache_hit'`, repeated["strong"]) != 1 {
		t.Fatalf("shadow should reuse stored assessments, calls=%d", calls.Load())
	}
	for i := 1; i < db.LLMDailyLimit; i++ {
		if _, err := budget.Reserve(ctx, db.LLMCall{Operation: db.LLMOperationCV, Model: openai.DefaultModel}); err != nil {
			t.Fatal(err)
		}
	}
	work(selection["borderline"])
	if calls.Load() != 1 || releaseCount(t, ctx, pool, `SELECT COUNT(*) FROM match_evaluations WHERE run_id=$1 AND state='budget_skipped'`, run) != 1 {
		t.Fatalf("shadow should skip when exhausted, calls=%d", calls.Load())
	}
}

func releaseOpenAIResponse(t *testing.T, payload any) *http.Response {
	t.Helper()
	text, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{
		"status": "completed",
		"model":  openai.DefaultModel,
		"usage": map[string]any{
			"input_tokens": 20, "output_tokens": 10, "total_tokens": 30,
			"input_tokens_details":  map[string]int{"cached_tokens": 0},
			"output_tokens_details": map[string]int{"reasoning_tokens": 0},
		},
		"output": []any{map[string]any{
			"type": "message", "role": "assistant",
			"content": []map[string]string{{"type": "output_text", "text": string(text)}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return releaseResponse(http.StatusOK, string(body))
}

func TestReleaseImportReplayAndCanonicalDeduplication(t *testing.T) {
	ctx, pool := releaseDatabase(t)
	repo := db.NewVacanciesRepo(pool)
	firstURL, aliasURL := "https://Example.invalid/job?utm_medium=board", "https://example.invalid/job#apply"
	description := "Build    services"
	raw := []providers.RawVacancy{
		{ExternalID: " first ", URL: &firstURL, Description: &description, Fingerprint: "role"},
		{ExternalID: "alias", URL: &aliasURL, Description: &description, Fingerprint: "role"},
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ImportBatchTx(ctx, tx, " Workable ", raw); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if got := releaseCount(t, ctx, pool, "SELECT COUNT(*) FROM vacancies"); got != 0 {
		t.Fatalf("rollback left %d vacancies", got)
	}
	result, err := repo.ImportBatch(ctx, " Workable ", raw)
	if err != nil || len(result.IDs) != 2 || result.New != 1 || result.IDs["first"] != result.IDs["alias"] {
		t.Fatalf("first import %+v, %v", result, err)
	}
	changed := "Build APIs and services"
	raw[0].Description, raw[1].Description = &changed, &changed
	for i, want := range []int{1, 0} {
		next, err := repo.ImportBatch(ctx, "workable", raw)
		if err != nil || next.New != 0 || next.Updated != want || next.IDs["first"] != result.IDs["first"] {
			t.Fatalf("replay %d: %+v, %v", i, next, err)
		}
	}
	row, err := repo.GetByID(ctx, result.IDs["first"])
	if err != nil || row.CanonicalURL == nil || *row.CanonicalURL != "https://example.invalid/job" ||
		row.Description == nil || *row.Description != changed || row.LastSeen.IsZero() {
		t.Fatalf("normalized vacancy %+v, %v", row, err)
	}
}
