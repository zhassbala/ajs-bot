package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"

	"cv-extractor/internal/db"
	"cv-extractor/internal/jobs"
	"cv-extractor/internal/openai"
	"cv-extractor/internal/providers"
	"cv-extractor/internal/storage"

	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"
)

func TestReleaseSmoke(t *testing.T) {
	ctx, pool := releaseDatabase(t)
	fixture := &releaseTelegram{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path.Base(r.URL.Path) {
		case "getFile":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":true,"result":{"file_id":"synthetic-cv","file_path":"cv.pdf"}}`)
		case "cv.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = io.WriteString(w, releasePDF())
		default:
			resp, err := fixture.request(r)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			defer resp.Body.Close()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(resp.StatusCode)
			_, _ = io.Copy(w, resp.Body)
		}
	}))
	t.Cleanup(server.Close)
	telegram, err := tele.NewBot(tele.Settings{Offline: true, Token: "synthetic-token", URL: server.URL, Client: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	var requested []string
	client := openai.NewClient("synthetic-key",
		openai.WithEndpoint("https://openai.example.invalid/v1/responses"),
		openai.WithHTTPClient(&http.Client{Transport: releaseTransport(func(req *http.Request) (*http.Response, error) {
			defer req.Body.Close()
			var input struct {
				Input string
				Text  struct {
					Format struct{ Name string }
				}
			}
			if err := json.NewDecoder(req.Body).Decode(&input); err != nil {
				return nil, err
			}
			if strings.Contains(input.Input, "casey@example.invalid") {
				t.Error("synthetic email was included in model input")
			}
			name := input.Text.Format.Name
			requested = append(requested, name)
			if name == "cv_profile" && (!strings.Contains(input.Input, "Go developer") || !strings.Contains(input.Input, "[[CONTACT_EMAIL]]")) {
				t.Error("CV extraction input did not contain synthetic experience and a contact placeholder")
			}
			output, ok := releaseSmokeOutputs[name]
			if !ok {
				return nil, fmt.Errorf("unexpected fixture request %q", name)
			}
			return releaseResponse(http.StatusOK, fmt.Sprintf(`{"model":"gpt-6-luna","status":"completed",
				"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":%q}]}],
				"usage":{"input_tokens":40,"output_tokens":10,"total_tokens":50}}`, output)), nil
		})}),
	)
	app := &App{
		Bot: telegram, Store: storage.New(t.TempDir()), Enqueuer: releaseEnqueuer(t, pool),
		Users: db.NewUsersRepo(pool), CVs: db.NewCVsRepo(pool),
		Vacancies: db.NewVacanciesRepo(pool), Matches: db.NewMatchesRepo(pool), cbSeen: make(map[string]seenCallback),
	}
	releaseExec(t, ctx, pool, `INSERT INTO users (telegram_id, first_name, last_name, onboarding_step)
		VALUES ($1, 'Casey', 'Example', 'await_cv')`, releaseTelegramID)
	ai := jobs.NewAIService(client, db.NewLLMBudgetRepo(pool))
	chat := &tele.Chat{ID: releaseTelegramID, Type: tele.ChatPrivate}
	sender := &tele.User{ID: releaseTelegramID}

	t.Log("upload PDF and digest CV through the queued worker")
	doc := &tele.Document{File: tele.File{FileID: "synthetic-cv"}, FileName: "synthetic-go.pdf", MIME: "application/pdf"}
	if err := app.handleDocument(telegram.NewContext(tele.Update{Message: &tele.Message{ID: 1, Chat: chat, Sender: sender, Document: doc}})); err != nil {
		t.Fatalf("upload synthetic CV: %v", err)
	}
	digestJob := releaseJob[jobs.DigestCVArgs](t, ctx, pool, "digest_cv")
	digestWorker := &jobs.DigestWorker{CVs: app.CVs, Users: app.Users, Store: app.Store, Bot: telegram, AI: ai}
	if err := digestWorker.Work(ctx, digestJob); err != nil {
		t.Fatalf("digest synthetic CV: %v", err)
	}
	if got := releaseCount(t, ctx, pool, `SELECT count(*) FROM cvs WHERE status = 'ready' AND context->'contact'->>'email' = 'casey@example.invalid'`); got != 1 {
		t.Fatalf("ready CVs with locally extracted contact = %d", got)
	}
	t.Log("CV is ready and the email was extracted locally")

	t.Log("run /search, score a Workable vacancy with Go rules, and deliver a card")
	if err := app.handleSearch(telegram.NewContext(tele.Update{Message: &tele.Message{ID: 2, Chat: chat, Sender: sender, Text: "/search"}})); err != nil {
		t.Fatalf("enqueue /search: %v", err)
	}
	runs := db.NewSearchRunsRepo(pool)
	searcher := &jobs.SearchWorker{CVs: app.CVs, Vacancies: app.Vacancies, Runs: runs, Enqueuer: releaseEnqueuer(t, pool),
		Providers: []providers.Provider{releaseWorkable(func(_ context.Context, search providers.SearchQuery) ([]providers.RawVacancy, error) {
			if search.Query != "go developer" {
				return nil, fmt.Errorf("unexpected smoke search query %q", search.Query)
			}
			vacancy := releaseRawVacancy("form-role", "Go Developer", "smoke-go")
			description := "Build Go services using PostgreSQL, Docker, Kubernetes and gRPC."
			vacancy.Description = &description
			return []providers.RawVacancy{vacancy}, nil
		})},
	}
	if err := searcher.Work(ctx, releaseJob[jobs.SearchJobsArgs](t, ctx, pool, "search_jobs")); err != nil {
		t.Fatalf("search fake Workable: %v", err)
	}
	scorer := &jobs.ExtractVacancyWorker{CVs: app.CVs, Users: app.Users, Vacancies: app.Vacancies, Matches: app.Matches, Runs: runs, AI: ai}
	if err := scorer.Work(ctx, releaseJob[jobs.ExtractVacancyArgs](t, ctx, pool, "extract_vacancy")); err != nil {
		t.Fatalf("score Workable vacancy: %v", err)
	}
	if err := releaseDeliveryWorker(pool, telegram).Work(ctx, releaseJob[jobs.DeliverArgs](t, ctx, pool, "deliver_digest")); err != nil {
		t.Fatalf("deliver scored vacancy: %v", err)
	}
	var matchID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM matches WHERE status = 'sent' AND score >= 75`).Scan(&matchID); err != nil {
		t.Fatalf("load delivered match: %v", err)
	}
	t.Log("Go Developer vacancy was scored and delivered")

	t.Log("tap Prepare answers and read the form draft")
	callback := &tele.Callback{ID: "synthetic-prepare", Sender: sender, Data: "\fjob_answers|" + matchID.String(),
		Message: &tele.Message{ID: 3, Chat: chat, Sender: sender}}
	if err := app.handleCallback(telegram.NewContext(tele.Update{Callback: callback})); err != nil {
		t.Fatalf("prepare callback: %v", err)
	}
	fetcher := &releaseFormFetcher{}
	draft := &jobs.PrepareAnswersWorker{Users: app.Users, CVs: app.CVs, Vacancies: app.Vacancies, Matches: app.Matches,
		FormFetch: fetcher, AI: ai, Bot: telegram}
	if err := draft.Work(ctx, releaseJob[jobs.PrepareAnswersArgs](t, ctx, pool, "prepare_answers")); err != nil {
		t.Fatalf("prepare draft from Workable form: %v", err)
	}
	if got := strings.Join(requested, ","); got != "cv_profile,job_context,form_answers" || fetcher.calls != 1 {
		t.Fatalf("requested schemas = %q, form fetches = %d", got, fetcher.calls)
	}
	messages := strings.Join(fixture.texts("sendMessage", true), "\n")
	if !strings.Contains(messages, "Go Developer</b> at Synthetic Labs") || !strings.Contains(messages, "Built Go services.") {
		t.Fatalf("Telegram did not receive the vacancy card and application draft: %q", messages)
	}
	t.Log("Telegram received a draft after the card action")
}

var releaseSmokeOutputs = map[string]string{
	"cv_profile": `{
		"candidate": {
			"primary_role":{"value":"Go Developer","confidence":1},
			"seniority":{"value":"Senior","confidence":1},
			"years_experience":{"value":5,"confidence":1},
			"skills": {
				"languages":[{"name":"go","confidence":1}],
				"frameworks":[{"name":"grpc","confidence":1}],
				"databases":[{"name":"postgresql","confidence":1}],
				"devops":[{"name":"docker","confidence":1},{"name":"kubernetes","confidence":1}],
				"cloud":[],"testing":[],"tools":[]
			},"domains":[]
		},
		"search":{"queries":["go developer"],"must_have":["go"],"nice_to_have":[],"exclude_keywords":[],"minimum_match_score":75},
		"preferences":{"spoken_languages":[],"region":{"value":"","confidence":0},"timezone":{"value":"","confidence":0},"preferred_industries":[]}
	}`,
	"job_context": `{
		"required_stack":["go","grpc","postgresql","docker","kubernetes"],"nice_stack":[],"seniority":"senior","role":"go developer",
		"industry":[],"sensitive_categories":[],"required_languages":[],"eligible_regions":[],
		"timezone_requirement":"unknown","visa_sponsorship":"unknown","relocation_support":"unknown",
		"salary_min":0,"salary_max":0,"salary_currency":"","salary_period":""
	}`,
	"form_answers": `{"answers":[{"field_id":"experience","answer":"Built Go services.","selected_options":[],"kind":"answered"}]}`,
}

func releasePDF() string {
	const content = "BT /F1 12 Tf 18 TL 50 750 Td (Senior Go developer with five years of experience) Tj\n" +
		"T* (Built Go services with PostgreSQL, Docker, Kubernetes and gRPC) Tj\n" +
		"T* (casey@example.invalid) Tj ET\n"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content),
	}
	var pdf strings.Builder
	pdf.WriteString("%PDF-1.4\n")
	offsets := make([]int, 0, len(objects))
	for i, object := range objects {
		offsets = append(offsets, pdf.Len())
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := pdf.Len()
	fmt.Fprintf(&pdf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return pdf.String()
}
