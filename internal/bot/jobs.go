package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"cv-extractor/internal/digest"
	"cv-extractor/internal/jobs"
	"cv-extractor/internal/match"
	"cv-extractor/internal/models"

	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"
)

const jobsPageSize = 10

func (a *App) handleSearch(c tele.Context) error {
	u, err := a.requireUser(c)
	if err != nil || u == nil {
		return err
	}
	if u.OnboardingStep != models.OnboardingDone {
		return c.Send("Finish onboarding first — tap /start.")
	}
	ctx := context.Background()
	ready, err := a.CVs.ListActiveReadyByUser(ctx, u.ID)
	if err != nil {
		return c.Send(somethingWrong)
	}
	if len(ready) == 0 {
		return c.Send("No active ready CVs. Upload or activate a CV first.")
	}
	status, err := a.Bot.Send(c.Sender(), "Search queued…")
	if err != nil {
		return err
	}
	opts := &jobs.SearchJobsArgs{
		ProgressChatID:    u.TelegramID,
		ProgressMessageID: status.ID,
	}
	if err := a.Enqueuer.EnqueueSearchJobs(ctx, u.ID, opts); err != nil {
		_, _ = a.Bot.Edit(status, "Search could not be queued. Try again.")
		return err
	}
	return nil
}

func (a *App) handleJobs(c tele.Context) error {
	u, err := a.requireUser(c)
	if err != nil || u == nil {
		return err
	}
	if u.OnboardingStep != models.OnboardingDone {
		return c.Send("Finish onboarding first — tap /start.")
	}
	return a.sendJobsList(c, u, 0, false)
}

func (a *App) sendJobsList(c tele.Context, u *models.User, page int, edit bool) error {
	ctx := context.Background()
	total, err := a.Matches.CountBrowsableByUser(ctx, u.ID)
	if err != nil {
		return c.Send(somethingWrong)
	}
	if total == 0 {
		msg := "No matched jobs yet. Run /search to start."
		if edit {
			return c.EditOrSend(msg)
		}
		return c.Send(msg)
	}

	totalPages := (total + jobsPageSize - 1) / jobsPageSize
	if page < 0 {
		page = 0
	}
	if page >= totalPages {
		page = totalPages - 1
	}
	offset := page * jobsPageSize
	items, err := a.Matches.ListScoredByUser(ctx, u.ID, offset, jobsPageSize)
	if err != nil {
		return c.Send(somethingWrong)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "<b>Matched jobs</b>\nPage %d/%d · %d jobs\n\n", page+1, totalPages, total)
	m := &tele.ReplyMarkup{}
	var rows []tele.Row
	for i, mv := range items {
		title := "Untitled"
		if mv.Vacancy.Title != nil {
			title = *mv.Vacancy.Title
		}
		company := "Unknown"
		if mv.Vacancy.Company != nil {
			company = *mv.Vacancy.Company
		}
		score := 0
		if mv.Score != nil {
			score = *mv.Score
		}
		fmt.Fprintf(&b, "%d. <b>%s</b> at %s — %d/100\n", offset+i+1, esc(title), esc(company), score)
		rows = append(rows, m.Row(m.Data(
			fmt.Sprintf("%d · %s", offset+i+1, truncate(title, 25)),
			"job_menu",
			mv.ID.String(),
			fmt.Sprintf("%d", page),
		)))
	}

	var navRow tele.Row
	if page > 0 {
		navRow = append(navRow, m.Data("« Prev", "jobs_page", fmt.Sprintf("%d", page-1)))
	}
	if page+1 < totalPages {
		navRow = append(navRow, m.Data("Next »", "jobs_page", fmt.Sprintf("%d", page+1)))
	}
	if len(navRow) > 0 {
		rows = append(rows, navRow)
	}
	m.Inline(rows...)
	if edit {
		return c.EditOrSend(b.String(), m)
	}
	return c.Send(b.String(), m)
}

func (a *App) sendJobMenu(c tele.Context, u *models.User, matchID uuid.UUID, page int) error {
	ctx := context.Background()
	mv, err := a.Matches.GetByIDWithVacancy(ctx, matchID)
	if err != nil || mv == nil {
		return a.sendJobsList(c, u, max(page, 0), true)
	}
	cv, err := a.CVs.GetByID(ctx, mv.CVID)
	if err != nil || cv == nil || cv.UserID != u.ID {
		return a.sendJobsList(c, u, max(page, 0), true)
	}

	text := formatJobCard(*mv)
	m := &tele.ReplyMarkup{}
	sid := mv.ID.String()
	urlBtn := m.URL("Apply ↗", safeJobURL(mv.Vacancy.URL))
	m.Inline(
		m.Row(urlBtn),
		m.Row(
			m.Data("📝 Prepare answers", "job_answers", sid, fmt.Sprintf("%d", page)),
			m.Data("⭐ Save", "job_save", sid, fmt.Sprintf("%d", page)),
			m.Data("👎 Skip", "job_skip", sid, fmt.Sprintf("%d", page)),
		),
		m.Row(m.Data("« Back", "jobs_page", fmt.Sprintf("%d", max(page, 0)))),
	)
	return c.EditOrSend(text, m)
}

func (a *App) handleJobSave(c tele.Context, u *models.User, matchID uuid.UUID, page int) error {
	ctx := context.Background()
	if err := a.Matches.SetStatus(ctx, matchID, models.MatchStatusSaved); err != nil {
		return c.EditOrSend(somethingWrong)
	}
	respondToast(c, "Saved")
	return a.sendJobMenu(c, u, matchID, page)
}

func (a *App) handleJobSkip(c tele.Context, u *models.User, matchID uuid.UUID, page int) error {
	ctx := context.Background()
	if err := a.Matches.SetStatus(ctx, matchID, models.MatchStatusDismissed); err != nil {
		return c.EditOrSend(somethingWrong)
	}
	respondToast(c, "Skipped")
	if page >= 0 {
		return a.sendJobsList(c, u, page, true)
	}
	if err := c.Delete(); err == nil {
		return nil
	}

	// Deletion may fail for stale messages; keep the fallback compact and
	// remove the old action buttons instead of replacing it with the jobs list.
	return c.Edit("Skipped.", &tele.ReplyMarkup{})
}

func (a *App) handleJobAnswers(c tele.Context, u *models.User, matchID uuid.UUID) error {
	ctx := context.Background()
	if err := a.Enqueuer.EnqueuePrepareAnswers(ctx, matchID); err != nil {
		return c.EditOrSend(somethingWrong)
	}
	respondToast(c, "Preparing answers")
	return c.EditOrSend("⏳ Preparing answers…")
}

func formatJobCard(mv models.MatchWithVacancy) string {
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

func safeJobURL(u *string) string {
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

func parseMatchPagePayload(payload string) (uuid.UUID, int, error) {
	parts := strings.SplitN(payload, "|", 2)
	id, err := uuid.Parse(parts[0])
	if err != nil {
		return uuid.Nil, -1, err
	}
	page := -1
	if len(parts) == 2 {
		if _, err := fmt.Sscanf(parts[1], "%d", &page); err != nil {
			page = -1
		}
	}
	return id, page, nil
}
