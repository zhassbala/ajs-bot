package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"time"

	"cv-extractor/internal/db"
	"cv-extractor/internal/digest"
	"cv-extractor/internal/forms"
	"cv-extractor/internal/match"
	"cv-extractor/internal/models"
	"cv-extractor/internal/providers"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	tele "gopkg.in/telebot.v3"
)

// ExtractVacancyArgs extracts LLM job context and scores pending matches for a vacancy.
type ExtractVacancyArgs struct {
	VacancyID string `json:"vacancy_id"`
}

func (ExtractVacancyArgs) Kind() string { return "extract_vacancy" }

// ExtractVacancyWorker extracts job context from a vacancy and scores all new matches.
type ExtractVacancyWorker struct {
	river.WorkerDefaults[ExtractVacancyArgs]
	CVs       *db.CVsRepo
	Users     *db.UsersRepo
	Vacancies *db.VacanciesRepo
	Matches   *db.MatchesRepo
	OllamaURL string
	Model     string
}

func (w *ExtractVacancyWorker) Timeout(*river.Job[ExtractVacancyArgs]) time.Duration {
	return 10 * time.Minute
}

func (w *ExtractVacancyWorker) Work(ctx context.Context, job *river.Job[ExtractVacancyArgs]) error {
	vacID, err := uuid.Parse(job.Args.VacancyID)
	if err != nil {
		return fmt.Errorf("invalid vacancy_id: %w", err)
	}

	vac, err := w.Vacancies.GetByID(ctx, vacID)
	if err != nil {
		return err
	}
	if vac == nil {
		slog.Info("extract vacancy: not found", "vacancy_id", vacID)
		return nil
	}
	var jobCtx digest.JobContext
	if len(vac.JobContext) > 0 {
		if err := json.Unmarshal(vac.JobContext, &jobCtx); err != nil {
			return fmt.Errorf("unmarshal existing job context: %w", err)
		}
	} else {
		raw := providers.RawVacancy{
			ExternalID:     vac.ExternalID,
			URL:            vac.URL,
			Company:        vac.Company,
			Title:          vac.Title,
			Description:    vac.Description,
			Location:       vac.Location,
			Workplace:      vac.Workplace,
			EmploymentType: vac.EmploymentType,
			PostedAt:       vac.PostedAt,
		}
		text := digest.VacancyText(raw)
		generated, rawCtx, err := digest.GenerateJobContext(text, w.Model, w.OllamaURL)
		if err != nil {
			return err
		}
		jobCtx = generated
		if err := w.Vacancies.SetJobContext(ctx, vacID, rawCtx); err != nil {
			return err
		}
	}

	newMatches, err := w.Matches.ListNewByVacancy(ctx, vacID)
	if err != nil {
		return err
	}
	for _, m := range newMatches {
		if err := w.scoreMatch(ctx, &m, *vac, jobCtx); err != nil {
			slog.Error("score match", "match_id", m.ID, "err", err)
		}
	}
	return nil
}

func (w *ExtractVacancyWorker) scoreMatch(ctx context.Context, m *models.Match, vac models.Vacancy, job digest.JobContext) error {
	cv, err := w.CVs.GetByID(ctx, m.CVID)
	if err != nil || cv == nil {
		return fmt.Errorf("load cv: %w", err)
	}
	var profile digest.CVProfile
	if err := json.Unmarshal(cv.Context, &profile); err != nil {
		return fmt.Errorf("unmarshal cv context: %w", err)
	}

	user, err := w.Users.GetByID(ctx, cv.UserID)
	if err != nil {
		return fmt.Errorf("load user: %w", err)
	}

	var prefs digest.UserPreferences
	if user != nil && len(user.Preferences) > 0 {
		if err := json.Unmarshal(user.Preferences, &prefs); err != nil {
			slog.Warn("unmarshal user preferences", "user_id", cv.UserID, "err", err)
		}
	}

	sig := match.EvaluatePreferences(prefs, vac, job)
	if ok, reason := match.EligibilityFilter(prefs, sig); !ok {
		bd := match.Breakdown{ExcludedReason: reason}
		return w.Matches.SetExcluded(ctx, m.ID, match.BreakdownJSON(bd))
	}

	score, breakdown := match.Score(profile, prefs, sig, vac, job)
	if err := w.Matches.SetScore(ctx, m.ID, score, match.BreakdownJSON(breakdown)); err != nil {
		return fmt.Errorf("set score: %w", err)
	}
	return nil
}

// DeliverArgs delivers the top scored matches to a user as Telegram cards.
type DeliverArgs struct {
	UserID            string `json:"user_id"`
	ProgressChatID    int64  `json:"progress_chat_id,omitempty"`
	ProgressMessageID int    `json:"progress_message_id,omitempty"`
	Fetched           int    `json:"fetched,omitempty"`
	NewMatches        int    `json:"new_matches,omitempty"`
	SourceErrors      int    `json:"source_errors,omitempty"`
}

func (DeliverArgs) Kind() string { return "deliver_digest" }

// DeliverWorker sends the top scored-unsent matches to the user.
type DeliverWorker struct {
	river.WorkerDefaults[DeliverArgs]
	Users      *db.UsersRepo
	CVs        *db.CVsRepo
	Matches    *db.MatchesRepo
	Bot        *tele.Bot
	MaxSnoozes int
}

func (w *DeliverWorker) Timeout(*river.Job[DeliverArgs]) time.Duration {
	return 5 * time.Minute
}

func (w *DeliverWorker) Work(ctx context.Context, job *river.Job[DeliverArgs]) error {
	userID, err := uuid.Parse(job.Args.UserID)
	if err != nil {
		return fmt.Errorf("invalid user_id: %w", err)
	}

	user, err := w.Users.GetByID(ctx, userID)
	if err != nil {
		return err
	}
	if user == nil {
		return nil
	}

	pending, err := w.Matches.CountPendingScoring(ctx, userID)
	if err != nil {
		w.updateProgress(job.Args, "Search failed while checking scoring progress. Retrying automatically…")
		return err
	}
	if pending > 0 {
		if w.MaxSnoozes <= 0 || job.Attempt < w.MaxSnoozes {
			w.updateProgress(job.Args, fmt.Sprintf(
				"Scoring matches… %d still queued or retrying.", pending,
			))
			return river.JobSnooze(30 * time.Second)
		}
	}

	minScore := 0
	if activeCVs, err := w.CVs.ListActiveReadyByUser(ctx, userID); err == nil && len(activeCVs) > 0 {
		for _, cv := range activeCVs {
			if len(cv.Context) == 0 {
				continue
			}
			var profile digest.CVProfile
			if err := json.Unmarshal(cv.Context, &profile); err == nil {
				if profile.Search.MinimumMatchScore > minScore {
					minScore = profile.Search.MinimumMatchScore
				}
			}
		}
	}
	if minScore <= 0 {
		minScore = 60
	}

	candidates, err := w.Matches.ListForDelivery(ctx, userID, minScore, 20)
	if err != nil {
		w.updateProgress(job.Args, "Search finished, but loading the digest failed. Retrying automatically…")
		return err
	}

	candidates = dedupeByFingerprint(candidates)
	if len(candidates) > 7 {
		candidates = candidates[:7]
	}
	if len(candidates) < 5 && len(candidates) > 0 {
		// keep at least what we have
	}
	if len(candidates) == 0 {
		slog.Info("deliver digest: no matches", "user_id", userID)
		text := fmt.Sprintf(
			"Search complete: no unsent matches scored %d or higher.\nFetched: %d · New matches: %d",
			minScore, job.Args.Fetched, job.Args.NewMatches,
		)
		if pending > 0 {
			text += fmt.Sprintf("\n%d matches are still retrying.", pending)
		}
		if job.Args.SourceErrors > 0 {
			text += fmt.Sprintf("\nSource errors: %d", job.Args.SourceErrors)
		}
		w.updateProgress(job.Args, text)
		return nil
	}

	sent := 0
	sendErrors := 0
	for _, mv := range candidates {
		if err := w.sendCard(ctx, user, mv); err != nil {
			sendErrors++
			slog.Error("send card", "match_id", mv.ID, "err", err)
			continue
		}
		sent++
	}
	text := fmt.Sprintf(
		"Search complete.\nFetched: %d · New matches: %d\nSent: %d best matches",
		job.Args.Fetched, job.Args.NewMatches, sent,
	)
	if pending > 0 {
		text += fmt.Sprintf("\n%d matches are still retrying; available results were delivered.", pending)
	}
	if job.Args.SourceErrors > 0 {
		text += fmt.Sprintf("\nSource errors: %d", job.Args.SourceErrors)
	}
	if sendErrors > 0 {
		text += fmt.Sprintf("\nDelivery errors: %d", sendErrors)
	}
	w.updateProgress(job.Args, text)
	return nil
}

func (w *DeliverWorker) updateProgress(args DeliverArgs, text string) {
	if w.Bot == nil || args.ProgressChatID == 0 || args.ProgressMessageID == 0 {
		return
	}
	msg := &tele.Message{
		ID:   args.ProgressMessageID,
		Chat: &tele.Chat{ID: args.ProgressChatID},
	}
	_, _ = w.Bot.Edit(msg, text)
}

func (w *DeliverWorker) sendCard(ctx context.Context, user *models.User, mv models.MatchWithVacancy) error {
	text := formatDigestCard(mv)
	m := &tele.ReplyMarkup{}
	sid := mv.ID.String()
	urlBtn := m.URL("Apply ↗", safeURL(mv.Vacancy.URL))
	m.Inline(
		m.Row(urlBtn),
		m.Row(
			m.Data("📝 Prepare answers", "job_answers", sid),
			m.Data("⭐ Save", "job_save", sid),
			m.Data("👎 Skip", "job_skip", sid),
		),
	)
	_, err := w.Bot.Send(&tele.User{ID: user.TelegramID}, text, m, tele.ModeHTML)
	if err != nil {
		return err
	}
	return w.Matches.SetStatus(ctx, mv.ID, models.MatchStatusSent)
}

func formatDigestCard(mv models.MatchWithVacancy) string {
	var b strings.Builder
	title := "Untitled"
	if mv.Vacancy.Title != nil && *mv.Vacancy.Title != "" {
		title = *mv.Vacancy.Title
	}
	company := "Unknown company"
	if mv.Vacancy.Company != nil && *mv.Vacancy.Company != "" {
		company = *mv.Vacancy.Company
	}
	fmt.Fprintf(&b, "<b>%s</b> at %s\n", esc(title), esc(company))
	if mv.Score != nil {
		fmt.Fprintf(&b, "Score: <b>%d</b>/100\n", *mv.Score)
	}
	if mv.Vacancy.Location != nil && *mv.Vacancy.Location != "" {
		fmt.Fprintf(&b, "📍 %s\n", esc(*mv.Vacancy.Location))
	}
	if mv.Vacancy.Workplace != nil && *mv.Vacancy.Workplace != "" {
		fmt.Fprintf(&b, "🏠 %s", esc(*mv.Vacancy.Workplace))
		if mv.Vacancy.EmploymentType != nil && *mv.Vacancy.EmploymentType != "" {
			fmt.Fprintf(&b, " · %s", esc(*mv.Vacancy.EmploymentType))
		}
		b.WriteString("\n")
	} else if mv.Vacancy.EmploymentType != nil && *mv.Vacancy.EmploymentType != "" {
		fmt.Fprintf(&b, "💼 %s\n", esc(*mv.Vacancy.EmploymentType))
	}

	if len(mv.Vacancy.JobContext) > 0 {
		var jobCtx digest.JobContext
		if err := json.Unmarshal(mv.Vacancy.JobContext, &jobCtx); err == nil && len(jobCtx.Industry) > 0 {
			fmt.Fprintf(&b, "Industry: %s\n", codeList(jobCtx.Industry))
		}
	}

	if len(mv.ScoreBreakdown) > 0 {
		var bd match.Breakdown
		if err := json.Unmarshal(mv.ScoreBreakdown, &bd); err == nil {
			if len(bd.RequiredMatches) > 0 {
				fmt.Fprintf(&b, "\nMatched: %s", codeList(bd.RequiredMatches))
			}
			if len(bd.RequiredMisses) > 0 {
				fmt.Fprintf(&b, "\nMissing: %s", codeList(bd.RequiredMisses))
			}
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func safeURL(u *string) string {
	if u == nil || *u == "" {
		return "https://jobs.workable.com"
	}
	return *u
}

func dedupeByFingerprint(in []models.MatchWithVacancy) []models.MatchWithVacancy {
	seen := make(map[string]struct{})
	var out []models.MatchWithVacancy
	for _, mv := range in {
		fp := ""
		if mv.Vacancy.Fingerprint != nil {
			fp = *mv.Vacancy.Fingerprint
		}
		if fp == "" {
			out = append(out, mv)
			continue
		}
		if _, ok := seen[fp]; ok {
			continue
		}
		seen[fp] = struct{}{}
		out = append(out, mv)
	}
	return out
}

func codeList(items []string) string {
	parts := make([]string, 0, len(items))
	for _, s := range items {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		parts = append(parts, "<code>"+esc(s)+"</code>")
	}
	return strings.Join(parts, " · ")
}

func esc(s string) string {
	return html.EscapeString(s)
}

// PrepareAnswersArgs generates and delivers pre-filled application form answers.
type PrepareAnswersArgs struct {
	MatchID string `json:"match_id"`
}

func (PrepareAnswersArgs) Kind() string { return "prepare_answers" }

// PrepareAnswersWorker fetches the form, generates answers, and sends them to the user.
type PrepareAnswersWorker struct {
	river.WorkerDefaults[PrepareAnswersArgs]
	Users     *db.UsersRepo
	CVs       *db.CVsRepo
	Vacancies *db.VacanciesRepo
	Matches   *db.MatchesRepo
	FormFetch providers.FormFetcher
	OllamaURL string
	Model     string
	Bot       *tele.Bot
}

func (w *PrepareAnswersWorker) Timeout(*river.Job[PrepareAnswersArgs]) time.Duration {
	return 10 * time.Minute
}

func (w *PrepareAnswersWorker) Work(ctx context.Context, job *river.Job[PrepareAnswersArgs]) error {
	matchID, err := uuid.Parse(job.Args.MatchID)
	if err != nil {
		return fmt.Errorf("invalid match_id: %w", err)
	}

	mv, err := w.Matches.GetByIDWithVacancy(ctx, matchID)
	if err != nil {
		return err
	}
	if mv == nil {
		return nil
	}
	if mv.Status == models.MatchStatusDismissed {
		return nil
	}

	cv, err := w.CVs.GetByID(ctx, mv.CVID)
	if err != nil || cv == nil {
		return fmt.Errorf("load cv: %w", err)
	}
	var profile digest.CVProfile
	if err := json.Unmarshal(cv.Context, &profile); err != nil {
		return fmt.Errorf("unmarshal cv context: %w", err)
	}

	user, err := w.Users.GetByID(ctx, cv.UserID)
	if err != nil || user == nil {
		return fmt.Errorf("load user: %w", err)
	}

	var jobCtx digest.JobContext
	if len(mv.Vacancy.JobContext) > 0 {
		if err := json.Unmarshal(mv.Vacancy.JobContext, &jobCtx); err != nil {
			return fmt.Errorf("unmarshal job context: %w", err)
		}
	}

	if len(mv.FormAnswers) > 0 {
		return w.sendAnswers(ctx, user, mv, profile, jobCtx)
	}

	if w.FormFetch == nil {
		return w.notifyNoForm(ctx, user, "no form available")
	}

	var formJSON json.RawMessage
	if len(mv.Vacancy.ApplicationForm) > 0 {
		formJSON = mv.Vacancy.ApplicationForm
	} else {
		formJSON, err = w.FormFetch.FetchForm(ctx, mv.Vacancy.ExternalID)
		if err != nil {
			slog.Error("fetch form", "vacancy_id", mv.VacancyID, "err", err)
			return w.notifyNoForm(ctx, user, "no form available")
		}
		if err := w.Vacancies.SetApplicationForm(ctx, mv.VacancyID, formJSON); err != nil {
			return err
		}
	}

	fields, err := match.ParseWorkableForm(formJSON)
	if err != nil {
		return fmt.Errorf("parse form: %w", err)
	}

	contactLinkedIn := ""
	contactGitHub := ""
	if user.LinkedInURL != nil {
		contactLinkedIn = *user.LinkedInURL
	}
	if user.GitHubURL != nil {
		contactGitHub = *user.GitHubURL
	}

	triaged := match.TriageFormFields(fields, contactLinkedIn, contactGitHub)
	llmFields := make([]forms.Field, 0, len(triaged))
	for _, t := range triaged {
		if t.Kind == match.TriageLLM {
			llmFields = append(llmFields, t.Field)
		}
	}

	answers, rawAnswers, err := digest.GenerateAnswers(profile, jobCtx, llmFields, w.Model, w.OllamaURL)
	if err != nil {
		return err
	}

	// Merge deterministic answers.
	for _, t := range triaged {
		if t.Kind == match.TriageDeterministic {
			answers = append(answers, digest.FormAnswer{
				FieldID: t.Field.ID,
				Answer:  t.Deterministic,
				Kind:    digest.AnswerKindAnswered,
			})
		}
	}

	if err := w.Matches.SetFormAnswers(ctx, matchID, rawAnswers); err != nil {
		return err
	}
	mv.FormAnswers = rawAnswers
	return w.sendAnswers(ctx, user, mv, profile, jobCtx)
}

func (w *PrepareAnswersWorker) sendAnswers(ctx context.Context, user *models.User, mv *models.MatchWithVacancy, profile digest.CVProfile, jobCtx digest.JobContext) error {
	if len(mv.Vacancy.ApplicationForm) == 0 {
		return w.notifyNoForm(ctx, user, "No form available.")
	}

	var answers []digest.FormAnswer
	if err := json.Unmarshal(mv.FormAnswers, &answers); err != nil {
		return fmt.Errorf("unmarshal answers: %w", err)
	}
	fields, err := match.ParseWorkableForm(mv.Vacancy.ApplicationForm)
	if err != nil {
		fields = nil
	}
	rendered := digest.RenderAnswers(answers, fields)
	if rendered == "" {
		rendered = "No answers to prepare."
	}

	var msgs []string
	if len(rendered) > 4096 {
		msgs = splitTelegramHTML(rendered, 4096)
	} else {
		msgs = []string{rendered}
	}

	for _, msg := range msgs {
		_, err := w.Bot.Send(&tele.User{ID: user.TelegramID}, msg, tele.ModeHTML)
		if err != nil {
			return err
		}
	}

	// Send cover letter as a separate message if we can generate one.
	if cover := digest.GenerateCoverLetter(profile, jobCtx, mv.Vacancy); cover != "" {
		_, _ = w.Bot.Send(&tele.User{ID: user.TelegramID}, "<b>Cover letter</b>\n<pre>"+esc(cover)+"</pre>", tele.ModeHTML)
	}
	return nil
}

func (w *PrepareAnswersWorker) notifyNoForm(ctx context.Context, user *models.User, text string) error {
	_, err := w.Bot.Send(&tele.User{ID: user.TelegramID}, esc(text), tele.ModeHTML)
	return err
}

func splitTelegramHTML(text string, max int) []string {
	if len(text) <= max {
		return []string{text}
	}
	var parts []string
	for len(text) > max {
		idx := strings.LastIndex(text[:max], "\n\n")
		if idx < max/2 {
			idx = strings.LastIndex(text[:max], "\n")
		}
		if idx < 0 {
			idx = max
		}
		parts = append(parts, strings.TrimRight(text[:idx], "\n"))
		text = strings.TrimLeft(text[idx:], "\n")
	}
	if text != "" {
		parts = append(parts, text)
	}
	return parts
}
