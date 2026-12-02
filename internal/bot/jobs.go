package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"cv-extractor/internal/digest"
	"cv-extractor/internal/jobs"
	"cv-extractor/internal/match"
	"cv-extractor/internal/models"
	"cv-extractor/internal/providers"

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
		var active *jobs.ActiveSearchError
		if errors.As(err, &active) {
			_, editErr := a.Bot.Edit(status, fmt.Sprintf("Search already running (%s).", active.Run.ID))
			return editErr
		}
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

func (a *App) handleSaved(c tele.Context) error {
	u, err := a.requireUser(c)
	if err != nil || u == nil {
		return err
	}
	if u.OnboardingStep != models.OnboardingDone {
		return c.Send("Finish onboarding first — tap /start.")
	}
	return a.sendSavedList(c, u, 0, false)
}

type clusterList struct {
	title        string
	empty        string
	statuses     []string
	total        int
	pageCallback string
	fromSaved    bool
	footerLabel  string
	footerUnique string
	footerData   string
}

func (a *App) sendJobsList(c tele.Context, u *models.User, page int, edit bool) error {
	ctx := context.Background()
	total, err := a.Matches.CountClusters(ctx, u.ID, match.InboxStatuses())
	if err != nil {
		return c.Send(somethingWrong)
	}
	saved, err := a.Matches.CountClusters(ctx, u.ID, match.SavedStatuses())
	if err != nil {
		return c.Send(somethingWrong)
	}
	label := "⭐ Saved"
	if saved > 0 {
		label = fmt.Sprintf("⭐ Saved · %d", saved)
	}
	return a.sendClusterList(c, u, page, edit, clusterList{
		title:        "Matched jobs",
		empty:        "No matched jobs yet. Run /search to start.",
		statuses:     match.InboxStatuses(),
		total:        total,
		pageCallback: "jobs_page",
		footerLabel:  label,
		footerUnique: "saved_page",
		footerData:   "0",
	})
}

func (a *App) sendSavedList(c tele.Context, u *models.User, page int, edit bool) error {
	ctx := context.Background()
	total, err := a.Matches.CountClusters(ctx, u.ID, match.SavedStatuses())
	if err != nil {
		return c.Send(somethingWrong)
	}
	return a.sendClusterList(c, u, page, edit, clusterList{
		title:        "Saved jobs",
		empty:        "No saved jobs yet. Open a match and tap ⭐ Save.",
		statuses:     match.SavedStatuses(),
		total:        total,
		pageCallback: "saved_page",
		fromSaved:    true,
		footerLabel:  "💼 Matched jobs",
		footerUnique: "jobs_page",
		footerData:   "0",
	})
}

func (a *App) sendClusterList(c tele.Context, u *models.User, page int, edit bool, view clusterList) error {
	if view.total == 0 {
		m := &tele.ReplyMarkup{}
		if view.footerLabel != "" {
			m.Inline(m.Row(m.Data(view.footerLabel, view.footerUnique, view.footerData)))
		}
		if edit {
			if view.footerLabel != "" {
				return c.EditOrSend(view.empty, m)
			}
			return c.EditOrSend(view.empty)
		}
		if view.footerLabel != "" {
			return c.Send(view.empty, m)
		}
		return c.Send(view.empty)
	}

	ctx := context.Background()
	totalPages := (view.total + jobsPageSize - 1) / jobsPageSize
	if page < 0 {
		page = 0
	}
	if page >= totalPages {
		page = totalPages - 1
	}
	offset := page * jobsPageSize
	keys, err := a.Matches.ListClusterKeys(ctx, u.ID, view.statuses, offset, jobsPageSize)
	if err != nil {
		return c.Send(somethingWrong)
	}
	siblings, err := a.Matches.ListClusterMatches(ctx, u.ID, keys, view.statuses)
	if err != nil {
		return c.Send(somethingWrong)
	}
	items := match.AssembleClusters(keys, siblings, match.RegionFromPreferences(u.Preferences))

	var b strings.Builder
	fmt.Fprintf(&b, "<b>%s</b>\nPage %d/%d · %d jobs\n\n", view.title, page+1, totalPages, view.total)
	m := &tele.ReplyMarkup{}
	var rows []tele.Row
	for i, cl := range items {
		mv := cl.Primary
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
			matchButtonData(mv.ID.String(), page, view.fromSaved)...,
		)))
	}

	var navRow tele.Row
	if page > 0 {
		navRow = append(navRow, m.Data("« Prev", view.pageCallback, fmt.Sprintf("%d", page-1)))
	}
	if page+1 < totalPages {
		navRow = append(navRow, m.Data("Next »", view.pageCallback, fmt.Sprintf("%d", page+1)))
	}
	if len(navRow) > 0 {
		rows = append(rows, navRow)
	}
	if view.footerLabel != "" {
		rows = append(rows, m.Row(m.Data(view.footerLabel, view.footerUnique, view.footerData)))
	}
	m.Inline(rows...)
	if edit {
		return c.EditOrSend(b.String(), m)
	}
	return c.Send(b.String(), m)
}

func (a *App) sendJobMenu(c tele.Context, u *models.User, matchID uuid.UUID, page int, fromSaved bool) error {
	ctx := context.Background()
	mv, err := a.ownedMatch(ctx, u.ID, matchID)
	if err != nil || mv == nil {
		return a.returnToList(c, u, page, fromSaved)
	}

	text := formatJobCard(*mv, a.clusterExtra(ctx, u.ID, *mv))
	data := matchButtonData(mv.ID.String(), page, fromSaved)
	backUnique := "jobs_page"
	if fromSaved {
		backUnique = "saved_page"
	}
	saveLabel := "⭐ Save"
	if mv.Status == models.MatchStatusSaved {
		saveLabel = "↩️ Unsave"
	}
	m := &tele.ReplyMarkup{}
	m.Inline(
		m.Row(m.URL("Apply ↗", safeJobURL(mv.Vacancy.URL))),
		m.Row(
			m.Data("📝 Prepare answers", "job_answers", data...),
			m.Data(saveLabel, "job_save", data...),
			m.Data("👎 Skip", "job_skip", data...),
		),
		m.Row(m.Data("« Back", backUnique, fmt.Sprintf("%d", max(page, 0)))),
	)
	return c.EditOrSend(text, m)
}

func (a *App) returnToList(c tele.Context, u *models.User, page int, fromSaved bool) error {
	if fromSaved {
		return a.sendSavedList(c, u, max(page, 0), true)
	}
	if page >= 0 {
		return a.sendJobsList(c, u, page, true)
	}
	return c.Edit("This job is no longer available.", &tele.ReplyMarkup{})
}

func (a *App) handleJobSave(c tele.Context, u *models.User, matchID uuid.UUID, page int, fromSaved bool) error {
	ctx := context.Background()
	mv, err := a.ownedMatch(ctx, u.ID, matchID)
	if err != nil {
		return c.EditOrSend(somethingWrong)
	}
	if mv == nil {
		return c.EditOrSend("Invalid job.")
	}
	if mv.Status == models.MatchStatusSaved {
		// sent, not scored: delivery only pushes scored matches, so this puts the
		// role back in /jobs without sending another digest card.
		if err := a.Matches.SetClusterStatusWithAction(ctx, u.ID, match.GroupKey(mv.Vacancy), models.MatchStatusSent, match.SavedStatuses(), matchID, "unsave"); err != nil {
			return c.EditOrSend(somethingWrong)
		}
		respondToast(c, "Removed")
		if fromSaved {
			return a.sendSavedList(c, u, max(page, 0), true)
		}
		return a.sendJobMenu(c, u, matchID, page, false)
	}
	if err := a.Matches.SetClusterStatusWithAction(ctx, u.ID, match.GroupKey(mv.Vacancy), models.MatchStatusSaved, match.BrowsableStatuses(), matchID, "save"); err != nil {
		return c.EditOrSend(somethingWrong)
	}
	respondToast(c, "Saved")
	return a.sendJobMenu(c, u, matchID, page, fromSaved)
}

func (a *App) handleJobSkip(c tele.Context, u *models.User, matchID uuid.UUID, page int, fromSaved bool) error {
	ctx := context.Background()
	mv, err := a.ownedMatch(ctx, u.ID, matchID)
	if err != nil {
		return c.EditOrSend(somethingWrong)
	}
	if mv == nil {
		return c.EditOrSend("Invalid job.")
	}
	if err := a.Matches.SetClusterStatusWithAction(ctx, u.ID, match.GroupKey(mv.Vacancy), models.MatchStatusDismissed, match.BrowsableStatuses(), matchID, "skip"); err != nil {
		return c.EditOrSend(somethingWrong)
	}
	respondToast(c, "Skipped")

	company := ""
	if mv.Vacancy.Company != nil {
		company = strings.TrimSpace(*mv.Vacancy.Company)
	}
	if company == "" || providers.CompanyKey(company) == "" {
		return a.finishSkip(c, u, page, fromSaved)
	}
	return a.sendHidePrompt(c, *mv, company, page, fromSaved)
}

func (a *App) finishSkip(c tele.Context, u *models.User, page int, fromSaved bool) error {
	if fromSaved || page >= 0 {
		return a.returnToList(c, u, page, fromSaved)
	}
	if err := c.Delete(); err == nil {
		return nil
	}
	return c.Edit("Skipped.", &tele.ReplyMarkup{})
}

func (a *App) sendHidePrompt(c tele.Context, mv models.MatchWithVacancy, company string, page int, fromSaved bool) error {
	title := "Untitled"
	if mv.Vacancy.Title != nil && strings.TrimSpace(*mv.Vacancy.Title) != "" {
		title = *mv.Vacancy.Title
	}
	text := fmt.Sprintf("Skipped <b>%s</b> at %s.\nHide all jobs from “%s”?", esc(title), esc(company), esc(company))
	m := &tele.ReplyMarkup{}
	data := matchButtonData(mv.ID.String(), page, fromSaved)
	m.Inline(
		m.Row(m.Data("Hide "+truncate(company, 28), "job_hide", data...)),
		m.Row(m.Data("Done", "job_hide_done", data...)),
	)
	return c.EditOrSend(text, m)
}

func (a *App) handleJobHide(c tele.Context, u *models.User, matchID uuid.UUID, page int, fromSaved bool) error {
	ctx := context.Background()
	mv, err := a.ownedMatch(ctx, u.ID, matchID)
	if err != nil {
		return c.EditOrSend(somethingWrong)
	}
	if mv == nil {
		return c.EditOrSend("Invalid job.")
	}
	company := ""
	if mv.Vacancy.Company != nil {
		company = strings.TrimSpace(*mv.Vacancy.Company)
	}
	key := providers.CompanyKey(company)
	if company == "" || key == "" || a.Hidden == nil {
		return a.finishSkip(c, u, page, fromSaved)
	}
	if err := a.Hidden.Hide(ctx, u.ID, key, company); err != nil {
		return c.EditOrSend(somethingWrong)
	}
	if err := a.Matches.DismissByCompanyKey(ctx, u.ID, key); err != nil {
		return c.EditOrSend(somethingWrong)
	}
	respondToast(c, "Hidden")
	if fromSaved || page >= 0 {
		return a.returnToList(c, u, page, fromSaved)
	}
	return c.Edit(fmt.Sprintf("Hidden all jobs from %s.", esc(company)), &tele.ReplyMarkup{})
}

func (a *App) handleHideDone(c tele.Context, u *models.User, page int, fromSaved bool) error {
	respondToast(c, "OK")
	if fromSaved || page >= 0 {
		return a.returnToList(c, u, page, fromSaved)
	}
	return c.Edit("Skipped.", &tele.ReplyMarkup{})
}

func (a *App) handleJobAnswers(c tele.Context, u *models.User, matchID uuid.UUID, page int, fromSaved bool) error {
	ctx := context.Background()
	mv, err := a.ownedMatch(ctx, u.ID, matchID)
	if err != nil {
		return c.EditOrSend(somethingWrong)
	}
	if mv == nil || mv.Status == models.MatchStatusDismissed {
		return c.EditOrSend("Invalid job.")
	}
	opts := &jobs.PrepareAnswersOpts{
		UserID:    u.ID,
		ChatID:    u.TelegramID,
		Page:      page,
		FromSaved: fromSaved,
	}
	if msg := c.Message(); msg != nil {
		opts.MessageID = msg.ID
		if msg.Chat != nil && msg.Chat.ID != 0 {
			opts.ChatID = msg.Chat.ID
		}
	}
	if err := a.Enqueuer.EnqueuePrepareAnswers(ctx, matchID, opts); err != nil {
		return c.EditOrSend(somethingWrong)
	}
	respondToast(c, "Preparing answers")
	return c.EditOrSend("⏳ Preparing answers…")
}

func (a *App) ownedMatch(ctx context.Context, userID, matchID uuid.UUID) (*models.MatchWithVacancy, error) {
	return a.Matches.GetOwnedWithVacancy(ctx, userID, matchID)
}

func (a *App) clusterExtra(ctx context.Context, userID uuid.UUID, mv models.MatchWithVacancy) int {
	siblings, err := a.Matches.ListClusterMatches(ctx, userID, []string{match.GroupKey(mv.Vacancy)}, match.BrowsableStatuses())
	if err != nil || len(siblings) == 0 {
		return 0
	}
	extra := len(siblings) - 1
	if extra < 0 {
		return 0
	}
	return extra
}

func formatJobCard(mv models.MatchWithVacancy, extra int) string {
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

func matchButtonData(id string, page int, fromSaved bool) []string {
	if page < 0 {
		return []string{id}
	}
	p := fmt.Sprintf("%d", page)
	if fromSaved {
		return []string{id, p, "s"}
	}
	return []string{id, p}
}

func parseMatchPagePayload(payload string) (uuid.UUID, int, bool, error) {
	parts := strings.Split(payload, "|")
	if len(parts) == 0 || parts[0] == "" {
		return uuid.Nil, -1, false, fmt.Errorf("empty match payload")
	}
	id, err := uuid.Parse(parts[0])
	if err != nil {
		return uuid.Nil, -1, false, err
	}
	page := -1
	if len(parts) >= 2 {
		if _, err := fmt.Sscanf(parts[1], "%d", &page); err != nil {
			page = -1
		}
	}
	fromSaved := len(parts) >= 3 && parts[2] == "s"
	return id, page, fromSaved, nil
}
