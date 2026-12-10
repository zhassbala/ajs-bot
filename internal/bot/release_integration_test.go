package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cv-extractor/internal/db"
	"cv-extractor/internal/jobs"
	"cv-extractor/internal/openai"
	"cv-extractor/internal/providers"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/riverqueue/river/rivertype"
	tele "gopkg.in/telebot.v3"
)

const releaseTelegramID = 641101

func releaseDatabase(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	ctx, pool := openReleaseDatabase(t)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate integration database: %v", err)
	}
	return ctx, pool
}

func openReleaseDatabase(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("AJS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set AJS_TEST_DATABASE_URL to run with a disposable PostgreSQL database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	admin, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to integration database: %v", err)
	}
	schema := pgx.Identifier{"ajs_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatalf("create isolated integration schema: %v", err)
	}
	t.Cleanup(func() {
		defer admin.Close()
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Exec(cleanupCtx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("drop isolated integration schema: %v", err)
		}
	})
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse integration database config: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("open integration database pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return ctx, pool
}

func seedReleaseUser(t *testing.T, ctx context.Context, pool *pgxpool.Pool) (uuid.UUID, uuid.UUID) {
	t.Helper()
	var userID, cvID uuid.UUID
	err := pool.QueryRow(ctx, `INSERT INTO users
		(telegram_id, onboarding_step, first_name, last_name, email, linkedin_url)
		VALUES ($1, 'done', 'Casey', 'Example', 'casey@example.invalid', 'https://www.linkedin.com/in/synthetic-casey')
		RETURNING id`, releaseTelegramID).Scan(&userID)
	if err != nil {
		t.Fatalf("seed synthetic user: %v", err)
	}
	err = pool.QueryRow(ctx, `INSERT INTO cvs (user_id, title, storage_path, status, context)
		VALUES ($1, 'Synthetic Go CV', 'synthetic.txt', 'ready', $2) RETURNING id`, userID, `{
			"candidate":{"primary_role":{"value":"Go Developer","confidence":1},"skills":{"languages":[{"name":"go","confidence":1}]}},
			"search":{"queries":["go developer","backend engineer"],"must_have":["go"],"minimum_match_score":40},
			"contact":{"email":"casey@example.invalid","linkedin":"https://www.linkedin.com/in/synthetic-casey"}
		}`).Scan(&cvID)
	if err != nil {
		t.Fatalf("seed synthetic CV: %v", err)
	}
	return userID, cvID
}

func releaseExec(t *testing.T, ctx context.Context, pool *pgxpool.Pool, query string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(ctx, query, args...); err != nil {
		t.Fatalf("execute integration fixture SQL: %v", err)
	}
}

func releaseCount(t *testing.T, ctx context.Context, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var count int
	if err := pool.QueryRow(ctx, query, args...).Scan(&count); err != nil {
		t.Fatalf("count integration records: %v", err)
	}
	return count
}

func releaseEnqueuer(t *testing.T, pool *pgxpool.Pool) *jobs.RiverEnqueuer {
	t.Helper()
	client, err := jobs.NewInsertOnlyClient(pool)
	if err != nil {
		t.Fatal(err)
	}
	return &jobs.RiverEnqueuer{Client: client, Runs: db.NewSearchRunsRepo(pool)}
}

func releaseJob[T river.JobArgs](t *testing.T, ctx context.Context, pool *pgxpool.Pool, kind string) *river.Job[T] {
	t.Helper()
	job := &river.Job[T]{JobRow: &rivertype.JobRow{Attempt: 1}}
	var encoded []byte
	err := pool.QueryRow(ctx, `SELECT id, args, max_attempts FROM river_job WHERE kind = $1 ORDER BY id LIMIT 1`, kind).
		Scan(&job.ID, &encoded, &job.MaxAttempts)
	if err != nil {
		t.Fatalf("read enqueued %s job: %v", kind, err)
	}
	if err := json.Unmarshal(encoded, &job.Args); err != nil {
		t.Fatalf("decode %s job: %v", kind, err)
	}
	return job
}

type releaseTransport func(*http.Request) (*http.Response, error)

func (f releaseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func releaseResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

type releaseMessage struct {
	method string
	text   string
	ok     bool
}

type releaseTelegram struct {
	mu       sync.Mutex
	messages []releaseMessage
	failSend func(string) bool
}

func newReleaseTelegram(t *testing.T) (*tele.Bot, *releaseTelegram) {
	t.Helper()
	fixture := &releaseTelegram{}
	bot, err := tele.NewBot(tele.Settings{
		Offline: true,
		Token:   "synthetic-token",
		URL:     "https://telegram.example.invalid",
		Client:  &http.Client{Transport: releaseTransport(fixture.request)},
	})
	if err != nil {
		t.Fatal(err)
	}
	return bot, fixture
}

func (f *releaseTelegram) request(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	var payload struct{ Text string }
	if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
		return nil, err
	}
	method := path.Base(req.URL.Path)
	if method == "setMyCommands" {
		return releaseResponse(http.StatusOK, `{"ok":true,"result":true}`), nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	failed := method == "sendMessage" && f.failSend != nil && f.failSend(payload.Text)
	f.messages = append(f.messages, releaseMessage{method: method, text: payload.Text, ok: !failed})
	if failed {
		return releaseResponse(http.StatusTooManyRequests, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 1","parameters":{"retry_after":1}}`), nil
	}
	message := fmt.Sprintf(`{"ok":true,"result":{"message_id":%d,"chat":{"id":%d,"type":"private"}}}`, len(f.messages), releaseTelegramID)
	return releaseResponse(http.StatusOK, message), nil
}

func (f *releaseTelegram) texts(method string, ok bool) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var texts []string
	for _, entry := range f.messages {
		if entry.method == method && entry.ok == ok {
			texts = append(texts, entry.text)
		}
	}
	return texts
}

func TestReleaseSearchEnqueueRollsBack(t *testing.T) {
	ctx, pool := releaseDatabase(t)
	userID, _ := seedReleaseUser(t, ctx, pool)
	enqueuer := releaseEnqueuer(t, pool)

	// Reject the second River insert, after both the run and search job were created.
	releaseExec(t, ctx, pool, `ALTER TABLE river_job ADD CONSTRAINT reject_integration_delivery CHECK (kind <> 'deliver_digest')`)
	if err := enqueuer.EnqueueSearchJobs(ctx, userID, nil); err == nil {
		t.Fatal("expected River insert failure")
	}
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM search_runs`); got != 0 {
		t.Fatalf("search runs left after rollback: %d", got)
	}
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM river_job`); got != 0 {
		t.Fatalf("River jobs left after rollback: %d", got)
	}

	releaseExec(t, ctx, pool, `ALTER TABLE river_job DROP CONSTRAINT reject_integration_delivery`)
	if err := enqueuer.EnqueueSearchJobs(ctx, userID, nil); err != nil {
		t.Fatalf("retry search after rollback: %v", err)
	}
	job := releaseJob[jobs.SearchJobsArgs](t, ctx, pool, "search_jobs")
	if job.Args.RunID == "" || job.Args.UserID != userID.String() {
		t.Fatalf("job arguments after successful retry = %+v", job.Args)
	}
	delivery := releaseJob[jobs.DeliverArgs](t, ctx, pool, "deliver_digest")
	if delivery.Args.RunID != job.Args.RunID {
		t.Fatalf("delivery run %q differs from search run %q", delivery.Args.RunID, job.Args.RunID)
	}
}

func TestReleaseMigratesWithLegacyJobs(t *testing.T) {
	ctx, pool := openReleaseDatabase(t)
	sqlDB := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = sqlDB.Close() })
	app, err := goose.NewProvider(goose.DialectPostgres, sqlDB, os.DirFS("../db/migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.UpTo(ctx, 7); err != nil {
		t.Fatalf("build pre-release app schema: %v", err)
	}
	riverDB, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := riverDB.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		t.Fatalf("build pre-release River schema: %v", err)
	}
	userID, cvID := seedReleaseUser(t, ctx, pool)
	score := 75
	matchID := seedReleaseMatch(t, ctx, pool, cvID, "legacy", "Legacy Go Role", "Worldwide", "legacy-go", "saved", &score)
	releaseExec(t, ctx, pool, `INSERT INTO river_job (kind, queue, max_attempts, args) VALUES
		('search_jobs', 'default', 3, jsonb_build_object('user_id', $1::text)),
		('prepare_answers', 'scoring', 3, jsonb_build_object('match_id', $2::text, 'page', -1))`, userID.String(), matchID.String())
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("apply release migrations with older queued jobs: %v", err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("apply release migrations again: %v", err)
	}
	search := releaseJob[jobs.SearchJobsArgs](t, ctx, pool, "search_jobs")
	form := releaseJob[jobs.PrepareAnswersArgs](t, ctx, pool, "prepare_answers")
	if search.Args.UserID != userID.String() || search.Args.RunID != "" || form.Args.MatchID != matchID.String() || form.Args.UserID != "" {
		t.Fatalf("legacy jobs after migration: search=%+v form=%+v", search.Args, form.Args)
	}
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM matches WHERE id=$1 AND status='saved' AND score=75`, matchID); got != 1 {
		t.Fatalf("preserved legacy saved matches = %d, want 1", got)
	}
}

func TestReleaseConcurrentSearchCommands(t *testing.T) {
	ctx, pool := releaseDatabase(t)
	userID, _ := seedReleaseUser(t, ctx, pool)
	telegram, fixture := newReleaseTelegram(t)
	app := &App{Bot: telegram, Users: db.NewUsersRepo(pool), CVs: db.NewCVsRepo(pool), Enqueuer: releaseEnqueuer(t, pool)}
	start := make(chan struct{})
	errs := make(chan error, 2)
	for i := 1; i <= 2; i++ {
		go func(id int) {
			<-start
			update := tele.Update{ID: id, Message: &tele.Message{
				ID:     id,
				Text:   "/search",
				Sender: &tele.User{ID: releaseTelegramID},
				Chat:   &tele.Chat{ID: releaseTelegramID, Type: tele.ChatPrivate},
			}}
			errs <- app.handleSearch(telegram.NewContext(update))
		}(i)
	}
	close(start)
	for range 2 {
		if err := <-errs; err != nil {
			t.Errorf("concurrent /search: %v", err)
		}
	}
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM search_runs WHERE user_id = $1`, userID); got != 1 {
		t.Fatalf("search commands created %d runs", got)
	}
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM river_job WHERE kind = 'search_jobs'`); got != 1 {
		t.Fatalf("search commands enqueued %d jobs", got)
	}
	all := append(fixture.texts("sendMessage", true), fixture.texts("editMessageText", true)...)
	if !strings.Contains(strings.ToLower(strings.Join(all, "\n")), "already") {
		t.Fatalf("missing active-search feedback in Telegram messages: %q", all)
	}
}

type releaseWorkable func(context.Context, providers.SearchQuery) ([]providers.RawVacancy, error)

func (releaseWorkable) Name() string { return "workable" }

func (f releaseWorkable) Search(ctx context.Context, query providers.SearchQuery) ([]providers.RawVacancy, error) {
	return f(ctx, query)
}

func releaseRawVacancy(id, title, fingerprint string) providers.RawVacancy {
	company := "Synthetic Labs"
	description := "Build Go software"
	location := "Worldwide"
	workplace := "remote"
	url := "https://apply.workable.com/synthetic/j/" + id + "/"
	return providers.RawVacancy{ExternalID: id, URL: &url, Company: &company, Title: &title,
		Description: &description, Location: &location, Workplace: &workplace, Fingerprint: fingerprint}
}

func releaseDeliveryWorker(pool *pgxpool.Pool, bot *tele.Bot) *jobs.DeliverWorker {
	return &jobs.DeliverWorker{
		Users: db.NewUsersRepo(pool), CVs: db.NewCVsRepo(pool), Matches: db.NewMatchesRepo(pool),
		Runs: db.NewSearchRunsRepo(pool), Bot: bot,
	}
}

func TestReleaseSearchDeadline(t *testing.T) {
	ctx, pool := releaseDatabase(t)
	userID, cvID := seedReleaseUser(t, ctx, pool)
	score := 85
	seedReleaseMatch(t, ctx, pool, cvID, "READY", "Go Ready", "Worldwide", "go-ready", "scored", &score)
	telegram, fixture := newReleaseTelegram(t)
	enqueuer := releaseEnqueuer(t, pool)
	if err := enqueuer.EnqueueSearchJobs(ctx, userID, &jobs.SearchJobsArgs{ProgressChatID: releaseTelegramID, ProgressMessageID: 101}); err != nil {
		t.Fatal(err)
	}
	job := releaseJob[jobs.SearchJobsArgs](t, ctx, pool, "search_jobs")
	runID := uuid.MustParse(job.Args.RunID)
	runs := db.NewSearchRunsRepo(pool)
	run, err := runs.GetByID(ctx, runID)
	if err != nil || run == nil {
		t.Fatalf("read search run: %v", err)
	}
	if got := run.DeadlineAt.Sub(run.CreatedAt); got != 15*time.Minute {
		t.Fatalf("run deadline offset = %s, want 15m", got)
	}
	queries := 0
	worker := &jobs.SearchWorker{
		CVs: db.NewCVsRepo(pool), Vacancies: db.NewVacanciesRepo(pool), Runs: runs, Enqueuer: enqueuer,
		Providers: []providers.Provider{releaseWorkable(func(queryCtx context.Context, _ providers.SearchQuery) ([]providers.RawVacancy, error) {
			queries++
			if queries == 1 {
				return []providers.RawVacancy{releaseRawVacancy("READY", "Go Ready", "go-ready"), releaseRawVacancy("PENDING", "Go Pending", "go-pending")}, nil
			}
			<-queryCtx.Done()
			return nil, queryCtx.Err()
		})},
	}
	legacyJob := &river.Job[jobs.SearchJobsArgs]{JobRow: &rivertype.JobRow{Attempt: 1}, Args: jobs.SearchJobsArgs{UserID: userID.String()}}
	_ = worker.Work(ctx, legacyJob)
	if queries != 0 {
		t.Fatal("legacy search without a run started external work")
	}
	releaseExec(t, ctx, pool, `UPDATE search_runs SET deadline_at = clock_timestamp() + INTERVAL '2 seconds' WHERE id = $1`, runID)
	if err := worker.Work(ctx, job); err != nil {
		t.Errorf("search at deadline: %v", err)
	}
	if queries != 2 {
		t.Fatalf("fake Workable received %d queries, want 2", queries)
	}
	delivery := releaseJob[jobs.DeliverArgs](t, ctx, pool, "deliver_digest")
	if err := releaseDeliveryWorker(pool, telegram).Work(ctx, delivery); err != nil {
		t.Fatalf("deliver deadline results: %v", err)
	}
	run, err = runs.GetByID(ctx, runID)
	if err != nil || run == nil || run.FinishedAt == nil || !run.Partial || run.Fetched != 2 || run.UnfinishedMatches != 1 {
		t.Fatalf("deadline after delivery = %+v, error = %v", run, err)
	}
	if got := fixture.texts("sendMessage", true); len(got) != 1 || !strings.Contains(got[0], "Go Ready") {
		t.Fatalf("deadline cards = %q, want only the ready vacancy", got)
	}
}

func TestReleaseDeliveryResumes(t *testing.T) {
	ctx, pool := releaseDatabase(t)
	userID, cvID := seedReleaseUser(t, ctx, pool)
	releaseExec(t, ctx, pool, `UPDATE users SET preferences = '{"location":{"region":{"value":"Kazakhstan"}}}' WHERE id = $1`, userID)
	var strictCVID uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO cvs (user_id, title, storage_path, status, context)
		VALUES ($1, 'Strict synthetic CV', 'strict.txt', 'ready', '{"search":{"minimum_match_score":70}}') RETURNING id`, userID).Scan(&strictCVID); err != nil {
		t.Fatal(err)
	}
	worldScore, localScore, laterScore := 85, 69, 52
	worldID := seedReleaseMatch(t, ctx, pool, cvID, "world", "Go World", "Worldwide", "same-role", "scored", &worldScore)
	localID := seedReleaseMatch(t, ctx, pool, strictCVID, "local", "Go Local", "Kazakhstan", "same-role", "scored", &localScore)
	laterID := seedReleaseMatch(t, ctx, pool, cvID, "later", "Go Later", "Worldwide", "retry-role", "scored", &laterScore)
	enqueuer := releaseEnqueuer(t, pool)
	if err := enqueuer.EnqueueSearchJobs(ctx, userID, &jobs.SearchJobsArgs{ProgressChatID: releaseTelegramID, ProgressMessageID: 102}); err != nil {
		t.Fatal(err)
	}
	job := releaseJob[jobs.SearchJobsArgs](t, ctx, pool, "search_jobs")
	runID := uuid.MustParse(job.Args.RunID)
	releaseExec(t, ctx, pool, `UPDATE search_runs SET ready_at = clock_timestamp(), status = 'scoring' WHERE id = $1`, runID)
	releaseExec(t, ctx, pool, `INSERT INTO search_run_matches (run_id, match_id, minimum_score)
		VALUES ($1,$2,40), ($1,$3,70), ($1,$4,40)`, runID, worldID, localID, laterID)
	telegram, fixture := newReleaseTelegram(t)
	fixture.failSend = func(text string) bool { return strings.Contains(text, "Go Later") }
	delivery := releaseJob[jobs.DeliverArgs](t, ctx, pool, "deliver_digest")
	deliver := releaseDeliveryWorker(pool, telegram)
	if err := deliver.Work(ctx, delivery); err == nil {
		t.Fatal("expected Telegram rejection to schedule delivery retry")
	}
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM search_run_deliveries
		WHERE run_id = $1 AND status = 'confirmed' AND match_id = $2 AND telegram_message_id > 0`, runID, worldID); got != 1 {
		t.Fatalf("confirmed worldwide card rows after first delivery = %d", got)
	}
	if got := fixture.texts("sendMessage", false); len(got) != 1 || !strings.Contains(got[0], "Go Later") {
		t.Fatalf("failed Telegram requests = %q, want one Go Later card", got)
	}
	fixture.failSend = nil
	delivery.Attempt++
	if err := deliver.Work(ctx, delivery); err != nil {
		t.Fatalf("resume Telegram delivery: %v", err)
	}
	if err := deliver.Work(ctx, delivery); err != nil {
		t.Fatalf("repeat finished Telegram delivery: %v", err)
	}
	got := fixture.texts("sendMessage", true)
	if len(got) != 2 || !strings.Contains(got[0], "Go World") || !strings.Contains(got[1], "Go Later") {
		t.Fatalf("confirmed cards = %q, want worldwide card then later card once each", got)
	}
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM search_run_delivery_attempts
		WHERE run_id = $1 AND status = 'failed' AND telegram_error_code = 429`, runID); got != 1 {
		t.Fatalf("recorded Telegram 429 attempts after successful restart = %d", got)
	}
}

func seedReleaseMatch(t *testing.T, ctx context.Context, pool *pgxpool.Pool, cvID uuid.UUID, externalID, title, location, fingerprint, status string, score *int) uuid.UUID {
	t.Helper()
	var vacancyID, matchID uuid.UUID
	err := pool.QueryRow(ctx, `INSERT INTO vacancies
		(provider, external_id, url, company, title, description, location, workplace, fingerprint, job_context)
		VALUES ('workable', $1, $2, 'Synthetic Labs', $3, 'Build Go software', $4, 'remote', $5, '{"role":"Go Developer"}')
		RETURNING id`, externalID, "https://example.invalid/jobs/"+externalID, title, location, fingerprint).Scan(&vacancyID)
	if err != nil {
		t.Fatalf("seed synthetic vacancy: %v", err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO matches (cv_id, vacancy_id, status, score) VALUES ($1, $2, $3, $4) RETURNING id`,
		cvID, vacancyID, status, score).Scan(&matchID); err != nil {
		t.Fatalf("seed synthetic match: %v", err)
	}
	return matchID
}

type releaseFormFetcher struct {
	calls int
}

func (f *releaseFormFetcher) FetchForm(_ context.Context, externalID string) (json.RawMessage, error) {
	f.calls++
	if externalID != "form-role" {
		return nil, fmt.Errorf("unexpected external ID %q", externalID)
	}
	return json.RawMessage(`[{"name":"application","fields":[
		{"id":"experience","label":"What is your experience?","type":"paragraph","required":true},
		{"id":"linkedin","label":"LinkedIn profile","type":"text","required":false},
		{"id":"email","label":"Email","type":"email","required":true}
	]}]`), nil
}

func TestReleaseFormFirstAndCached(t *testing.T) {
	testReleaseForm(t, false)
}

func TestReleaseFormRateLimit(t *testing.T) {
	testReleaseForm(t, true)
}

func testReleaseForm(t *testing.T, rateLimited bool) {
	t.Helper()
	ctx, pool := releaseDatabase(t)
	userID, cvID := seedReleaseUser(t, ctx, pool)
	score := 75
	matchID := seedReleaseMatch(t, ctx, pool, cvID, "form-role", "Form Role", "Worldwide", "form-role", "sent", &score)
	telegram, messages := newReleaseTelegram(t)
	fetcher := &releaseFormFetcher{}
	requests := 0
	client := openai.NewClient("synthetic-key",
		openai.WithEndpoint("https://openai.example.invalid/v1/responses"),
		openai.WithHTTPClient(&http.Client{Transport: releaseTransport(func(req *http.Request) (*http.Response, error) {
			requests++
			defer req.Body.Close()
			body, err := io.ReadAll(req.Body)
			if err != nil {
				return nil, err
			}
			if strings.Contains(string(body), "casey@example.invalid") || strings.Contains(string(body), "synthetic-casey") {
				t.Error("synthetic contact sent to OpenAI")
			}
			if rateLimited && requests == 1 {
				resp := releaseResponse(http.StatusTooManyRequests, `{"error":{"code":"rate_limit_exceeded"}}`)
				resp.Header.Set("Retry-After", "31")
				return resp, nil
			}
			const generated = `{"status":"completed","model":"gpt-6-luna","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"{\"answers\":[{\"field_id\":\"experience\",\"answer\":\"Built Go services.\",\"selected_options\":[],\"kind\":\"answered\"}]}"}]}],"usage":{"input_tokens":30,"output_tokens":12,"total_tokens":42}}`
			return releaseResponse(http.StatusOK, generated), nil
		})}),
	)
	worker := &jobs.PrepareAnswersWorker{
		Users: db.NewUsersRepo(pool), CVs: db.NewCVsRepo(pool), Vacancies: db.NewVacanciesRepo(pool), Matches: db.NewMatchesRepo(pool),
		FormFetch: fetcher, Bot: telegram, AI: jobs.NewAIService(client, db.NewLLMBudgetRepo(pool)),
	}
	enqueuer := releaseEnqueuer(t, pool)
	if err := enqueuer.EnqueuePrepareAnswers(ctx, matchID, &jobs.PrepareAnswersOpts{UserID: userID, Page: -1}); err != nil {
		t.Fatalf("queue application draft: %v", err)
	}
	job := releaseJob[jobs.PrepareAnswersArgs](t, ctx, pool, "prepare_answers")
	if job.Args.UserID != userID.String() {
		t.Fatalf("enqueued draft owner = %q, want %q", job.Args.UserID, userID)
	}
	// This is the JSON shape of a queued form job from before ownership was recorded.
	legacy := *job
	legacy.Args.UserID = ""
	_ = worker.Work(ctx, &legacy)
	legacy.Args.UserID = uuid.NewString()
	_ = worker.Work(ctx, &legacy)
	if requests != 0 || fetcher.calls != 0 || len(messages.texts("sendMessage", true)) != 0 {
		t.Fatal("legacy or wrong-owner form job reached external work")
	}
	if rateLimited {
		before := time.Now()
		err := worker.Work(ctx, job)
		var limited *openai.Error
		if !errors.As(err, &limited) || limited.Kind != openai.ErrorRateLimited || limited.RetryAfter != 31*time.Second {
			t.Fatalf("429 must report a rate limit with the 31-second delay, got %v", err)
		}
		if requests != 1 || fetcher.calls != 1 {
			t.Fatalf("first 429 made %d OpenAI requests and %d form fetches", requests, fetcher.calls)
		}
		retry := worker.NextRetry(job)
		if retry.Before(before.Add(31*time.Second)) || retry.After(time.Now().Add(31*time.Second)) {
			t.Fatalf("River retry at %s does not honor the 31-second delay", retry)
		}
		if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM llm_calls WHERE operation = 'draft' AND outcome = 'rate_limited'`); got != 1 {
			t.Fatalf("persisted 429 attempts = %d", got)
		}
		job.Attempt++
	}
	if err := worker.Work(ctx, job); err != nil {
		t.Fatalf("prepare first draft: %v", err)
	}
	if err := worker.Work(ctx, job); err != nil {
		t.Fatalf("prepare cached draft: %v", err)
	}
	expectedRequests := 1
	if rateLimited {
		expectedRequests++
	}
	if requests != expectedRequests || fetcher.calls != 1 {
		t.Fatalf("prepare made %d OpenAI requests and %d form fetches, want %d and 1", requests, fetcher.calls, expectedRequests)
	}
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM llm_calls WHERE operation = 'draft' AND total_tokens = 42`); got != 1 {
		t.Fatalf("persisted reports with usage = %d", got)
	}
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM matches WHERE id = $1 AND (form_answers->>'version')::int >= 1`, matchID); got != 1 {
		t.Fatalf("versioned draft cache rows = %d", got)
	}
	var drafts []string
	for _, message := range messages.texts("sendMessage", true) {
		if strings.Contains(message, "Built Go services.") {
			drafts = append(drafts, message)
		}
	}
	if len(drafts) != 2 {
		t.Fatalf("first and cached runs should both render a draft, got %q", drafts)
	}
	for _, draft := range drafts {
		if !strings.Contains(draft, "What is your experience?") || !strings.Contains(draft, "https://www.linkedin.com/in/synthetic-casey") {
			t.Errorf("draft has no form label or local LinkedIn value: %q", draft)
		}
	}
}

func TestReleaseBudgetSurvivesRestart(t *testing.T) {
	ctx, pool := releaseDatabase(t)
	budget := db.NewLLMBudgetRepo(pool)
	reserveConcurrently := func(budget *db.LLMBudgetRepo, operation string, size, expected int) {
		t.Helper()
		var accepted atomic.Int32
		var group sync.WaitGroup
		for range size {
			group.Go(func() {
				_, err := budget.Reserve(ctx, db.LLMCall{Operation: operation, Model: openai.DefaultModel})
				if err == nil {
					accepted.Add(1)
				} else if !errors.Is(err, db.ErrLLMBudgetExhausted) {
					t.Errorf("reserve %s attempt: %v", operation, err)
				}
			})
		}
		group.Wait()
		if got := int(accepted.Load()); got != expected {
			t.Fatalf("accepted %d concurrent %s attempts, want %d", got, operation, expected)
		}
	}
	reserveConcurrently(budget, db.LLMOperationSearch, 74, 70)
	cfg := pool.Config()
	pool.Close()
	restartedPool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("reopen database pool: %v", err)
	}
	t.Cleanup(restartedPool.Close)
	budget = db.NewLLMBudgetRepo(restartedPool)
	reserveConcurrently(budget, db.LLMOperationSearch, 1, 0)
	reserveConcurrently(budget, db.LLMOperationShadow, 35, 30)
	reserveConcurrently(budget, db.LLMOperationDraft, 1, 0)
	total, search, err := budget.Today(ctx)
	if err != nil || total != 100 || search != 70 {
		t.Fatalf("daily budget after restart = (%d, %d, %v), want (100, 70, nil)", total, search, err)
	}
	if got := releaseCount(t, ctx, restartedPool, `SELECT count(*) FROM llm_calls WHERE day = (clock_timestamp() AT TIME ZONE 'Asia/Almaty')::date`); got != 100 {
		t.Fatalf("persisted attempts for Almaty date = %d, want 100", got)
	}
}
