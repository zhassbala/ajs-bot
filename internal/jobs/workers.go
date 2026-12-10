package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"time"

	"cv-extractor/internal/config"
	"cv-extractor/internal/db"
	"cv-extractor/internal/digest"
	"cv-extractor/internal/match"
	"cv-extractor/internal/models"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	tele "gopkg.in/telebot.v3"
)

// ExtractVacancyArgs scopes scoring to a vacancy within one search.
type ExtractVacancyArgs struct {
	VacancyID string `json:"vacancy_id"`
	RunID     string `json:"run_id,omitempty"`
	retryAt   time.Time
}

func (ExtractVacancyArgs) Kind() string { return "extract_vacancy" }

type ExtractVacancyWorker struct {
	river.WorkerDefaults[ExtractVacancyArgs]
	CVs             *db.CVsRepo
	Users           *db.UsersRepo
	Vacancies       *db.VacanciesRepo
	Matches         *db.MatchesRepo
	Runs            *db.SearchRunsRepo
	AI              *AIService
	AllowedUsername string
}

func (w *ExtractVacancyWorker) Timeout(*river.Job[ExtractVacancyArgs]) time.Duration {
	return time.Minute
}

func (w *ExtractVacancyWorker) NextRetry(job *river.Job[ExtractVacancyArgs]) time.Time {
	return job.Args.retryAt
}

func (w *ExtractVacancyWorker) Work(ctx context.Context, job *river.Job[ExtractVacancyArgs]) error {
	if job.Args.RunID == "" {
		return nil // Legacy jobs are replaced by the next tracked search.
	}
	runID, err := uuid.Parse(job.Args.RunID)
	if err != nil {
		return river.JobCancel(fmt.Errorf("invalid run_id: %w", err))
	}
	vacID, err := uuid.Parse(job.Args.VacancyID)
	if err != nil {
		return river.JobCancel(fmt.Errorf("invalid vacancy_id: %w", err))
	}
	run, err := w.Runs.GetByID(ctx, runID)
	if err != nil || run == nil {
		return err
	}
	if config.NormalizeTelegramUsername(w.AllowedUsername) != "" {
		owner, err := w.Users.GetByID(ctx, run.UserID)
		if err != nil {
			return err
		}
		if !ownerAllowed(owner, w.AllowedUsername) {
			return w.Runs.FinishScoring(ctx, runID, vacID)
		}
	}

	if run.PlannedAt != nil || run.FinishedAt != nil {
		return nil
	}
	var deadlineCancel context.CancelFunc
	scoreCtx, deadlineCancel := context.WithDeadline(ctx, run.DeadlineAt)
	defer deadlineCancel()

	err = w.scoreVacancy(scoreCtx, runID, vacID)
	retryAt := aiRetryAt(err)
	terminal := permanentAIError(err) || !time.Now().Before(run.DeadlineAt) ||
		!retryAt.IsZero() && !retryAt.Before(run.DeadlineAt)
	if err != nil && !terminal && job.Attempt < job.MaxAttempts && job.Attempt < 3 {
		job.Args.retryAt = retryAt
		return err
	}
	if err != nil && errors.Is(ctx.Err(), context.Canceled) {
		return err
	}
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if finishErr := w.Runs.FinishScoring(finishCtx, runID, vacID); finishErr != nil {
		return errors.Join(err, finishErr)
	}
	if terminal {
		return nil
	}
	return err
}

func (w *ExtractVacancyWorker) scoreVacancy(ctx context.Context, runID, vacID uuid.UUID) error {
	newMatches, err := w.Runs.ListNewMatchesForVacancy(ctx, runID, vacID)
	if err != nil || len(newMatches) == 0 {
		return err
	}
	vac, err := w.Vacancies.GetByID(ctx, vacID)
	if err != nil || vac == nil {
		return err
	}
	var jobCtx digest.JobContext
	if len(vac.JobContext) > 0 {
		if err := json.Unmarshal(vac.JobContext, &jobCtx); err != nil {
			return fmt.Errorf("decode stored job context: %w", err)
		}
	} else {
		jobCtx, err = w.AI.generateJobContext(ctx, runID, vac.Provider, extractionText(vac))
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(jobCtx)
		if err != nil {
			return err
		}
		if err := w.Vacancies.SetJobContextIfCurrent(ctx, *vac, encoded); err != nil {
			return err
		}
	}

	for i := range newMatches {
		if err := w.scoreMatch(ctx, &newMatches[i], *vac, jobCtx); err != nil {
			return fmt.Errorf("score match %s: %w", newMatches[i].ID, err)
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

	// Evaluate preferences to get signals
	sig := match.EvaluatePreferences(prefs, vac, job)

	// Hard eligibility filter
	if ok, reason := match.EligibilityFilter(prefs, sig); !ok {
		slog.Info("match excluded", "match_id", m.ID, "cv_id", m.CVID, "vacancy_id", vac.ID, "reason", reason)
		bd := match.Breakdown{ExcludedReason: reason}
		return w.Matches.SetExcluded(ctx, m.ID, match.BreakdownJSON(bd))
	}

	score, breakdown := match.Score(profile, prefs, sig, vac, job)
	slog.Info("match scored", "match_id", m.ID, "cv_id", m.CVID, "vacancy_id", vac.ID, "score", score,
		"required_matched", len(breakdown.RequiredMatches), "required_missed", len(breakdown.RequiredMisses),
		"required_misses", breakdown.RequiredMisses, "penalties", breakdown.SoftPenalties)
	if err := w.Matches.SetScore(ctx, m.ID, score, match.BreakdownJSON(breakdown)); err != nil {
		return fmt.Errorf("set score: %w", err)
	}
	return nil
}

// DeliverArgs delivers the top scored matches to a user as Telegram cards.
type DeliverArgs struct {
	RunID             string `json:"run_id,omitempty"`
	UserID            string `json:"user_id"`
	ProgressChatID    int64  `json:"progress_chat_id,omitempty"`
	ProgressMessageID int    `json:"progress_message_id,omitempty"`
	Fetched           int    `json:"fetched,omitempty"`
	NewMatches        int    `json:"new_matches,omitempty"`
	SourceErrors      int    `json:"source_errors,omitempty"`
	retryAt           time.Time
}

func (DeliverArgs) Kind() string { return "deliver_digest" }

// DeliverWorker sends the top scored-unsent matches to the user.
type DeliverWorker struct {
	river.WorkerDefaults[DeliverArgs]
	Users               *db.UsersRepo
	Runs                *db.SearchRunsRepo
	ShadowAfterDelivery func(context.Context, uuid.UUID) error
	AllowedUsername     string
	CVs                 *db.CVsRepo
	Matches             *db.MatchesRepo
	Bot                 *tele.Bot
	MaxSnoozes          int
}

func (w *DeliverWorker) Timeout(*river.Job[DeliverArgs]) time.Duration {
	return 5 * time.Minute
}

func (w *DeliverWorker) NextRetry(job *river.Job[DeliverArgs]) time.Time {
	return job.Args.retryAt
}

func (w *DeliverWorker) Work(ctx context.Context, job *river.Job[DeliverArgs]) error {
	if job.Args.RunID == "" {
		return nil
	}
	return w.deliverSearchRun(ctx, job)
}

func (w *DeliverWorker) updateProgress(args DeliverArgs, text string) {
	if w.Bot == nil || args.ProgressChatID == 0 {
		return
	}
	chat := &tele.Chat{ID: args.ProgressChatID}
	// A new message is what Telegram notifies. Editing "Search queued…" does not.
	if _, err := w.Bot.Send(chat, text); err != nil {
		if args.ProgressMessageID == 0 {
			return
		}
		_, _ = w.Bot.Edit(&tele.Message{ID: args.ProgressMessageID, Chat: chat}, text)
		return
	}
	if args.ProgressMessageID != 0 {
		_ = w.Bot.Delete(&tele.Message{ID: args.ProgressMessageID, Chat: chat})
	}
}

// formatVacancyCard renders a match card. detailed includes salary and sensitive
// categories shown on digest cards; list cards from /jobs omit those lines.
// extra is how many other locations share this role.
func formatVacancyCard(mv models.MatchWithVacancy, detailed bool, extra int) string {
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
	if mv.Status == models.MatchStatusSaved {
		b.WriteString("⭐ Saved\n")
	}
	if mv.Score != nil {
		fmt.Fprintf(&b, "Score: <b>%d</b>/100\n", *mv.Score)
	}
	loc := ""
	if mv.Vacancy.Location != nil {
		loc = *mv.Vacancy.Location
	}
	if label := match.LocationLabel(loc, extra); label != "" {
		fmt.Fprintf(&b, "📍 %s\n", esc(label))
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
		if err := json.Unmarshal(mv.Vacancy.JobContext, &jobCtx); err == nil {
			if detailed && len(jobCtx.SensitiveCategories) > 0 {
				fmt.Fprintf(&b, "⚠️ Sensitive: %s\n", codeList(jobCtx.SensitiveCategories))
			}
			if len(jobCtx.Industry) > 0 {
				fmt.Fprintf(&b, "Industry: %s\n", codeList(jobCtx.Industry))
			}
			if detailed && (jobCtx.SalaryMin > 0 || jobCtx.SalaryMax > 0) {
				salaryStr := ""
				if jobCtx.SalaryMin > 0 && jobCtx.SalaryMax > 0 {
					salaryStr = fmt.Sprintf("%.0f - %.0f", jobCtx.SalaryMin, jobCtx.SalaryMax)
				} else if jobCtx.SalaryMax > 0 {
					salaryStr = fmt.Sprintf("up to %.0f", jobCtx.SalaryMax)
				} else if jobCtx.SalaryMin > 0 {
					salaryStr = fmt.Sprintf("from %.0f", jobCtx.SalaryMin)
				}
				if salaryStr != "" && jobCtx.SalaryCurrency != "" {
					fmt.Fprintf(&b, "💰 %s %s (%s)\n", salaryStr, strings.ToUpper(jobCtx.SalaryCurrency), jobCtx.SalaryPeriod)
				}
			}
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

func vacancyCardKeyboard(mv models.MatchWithVacancy, page int, fromSaved bool) *tele.ReplyMarkup {
	m := &tele.ReplyMarkup{}
	sid := mv.ID.String()
	saveLabel := "⭐ Save"
	if mv.Status == models.MatchStatusSaved {
		saveLabel = "↩️ Unsave"
	}
	rows := []tele.Row{m.Row(m.URL("Apply ↗", safeURL(mv.Vacancy.URL)))}
	if page >= 0 {
		p := fmt.Sprintf("%d", page)
		data := []string{sid, p}
		backUnique := "jobs_page"
		if fromSaved {
			data = append(data, "s")
			backUnique = "saved_page"
		}
		rows = append(rows,
			m.Row(
				m.Data("📝 Prepare answers", "job_answers", data...),
				m.Data(saveLabel, "job_save", data...),
				m.Data("👎 Skip", "job_skip", data...),
			),
			m.Row(m.Data("« Back", backUnique, p)),
		)
	} else {
		rows = append(rows, m.Row(
			m.Data("📝 Prepare answers", "job_answers", sid),
			m.Data(saveLabel, "job_save", sid),
			m.Data("👎 Skip", "job_skip", sid),
		))
	}
	m.Inline(rows...)
	return m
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
