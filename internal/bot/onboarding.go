package bot

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"cv-extractor/internal/config"
	"cv-extractor/internal/digest"
	"cv-extractor/internal/models"

	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"
)

func (a *App) handleStart(c tele.Context) error {
	ctx := context.Background()
	u, err := a.Users.UpsertByTelegramID(ctx, c.Sender().ID, config.NormalizeTelegramUsername(c.Sender().Username))
	if err != nil {
		return c.Send(somethingWrong)
	}

	switch u.OnboardingStep {
	case models.OnboardingDone:
		return c.Send(
			fmt.Sprintf("Welcome back, <b>%s</b>!\n\nUse the menu below to search jobs, browse matches, or manage your profile.", esc(u.DisplayName())),
			homeKeyboard(),
		)
	case models.OnboardingAwaitLastName:
		return c.Send("What's your surname / last name?")
	case models.OnboardingAwaitCV:
		return c.Send("Please upload your CV as a PDF document.")
	default:
		if u.OnboardingStep == models.OnboardingNone {
			_ = a.Users.SetOnboardingStep(ctx, u.ID, models.OnboardingAwaitFirstName)
		}
		return c.Send("Welcome! Let's set up your profile.\n\nWhat's your first name?")
	}
}

func (a *App) handleCancel(c tele.Context) error {
	u, err := a.requireUser(c)
	if err != nil || u == nil {
		return err
	}
	_ = a.Users.ClearEditState(context.Background(), u.ID)
	if u.OnboardingStep == models.OnboardingDone {
		return c.Send("Cancelled.", homeKeyboard())
	}
	return c.Send("Cancelled.")
}

func (a *App) handleText(c tele.Context) error {
	ctx := context.Background()
	u, err := a.Users.GetByTelegramID(ctx, c.Sender().ID)
	if err != nil || u == nil {
		return c.Send("Send /start to begin.")
	}

	text := strings.TrimSpace(c.Text())
	if text == "" || strings.HasPrefix(text, "/") {
		return nil
	}

	// Reply keyboard aliases — escape any mid-form edit.
	switch text {
	case btnProfile, btnMyCVs, btnAddCV, btnSearch, btnJobs, btnSaved:
		if u.OnboardingStep != models.OnboardingDone {
			return c.Send("Finish onboarding first — tap /start.")
		}
		_ = a.Users.ClearEditState(ctx, u.ID)
		switch text {
		case btnProfile:
			return a.handleProfile(c)
		case btnMyCVs:
			return a.handleCVs(c)
		case btnAddCV:
			return a.handleAddCV(c)
		case btnSearch:
			return a.handleSearch(c)
		case btnJobs:
			return a.handleJobs(c)
		case btnSaved:
			return a.handleSaved(c)
		}
	}

	switch u.OnboardingStep {
	case models.OnboardingAwaitFirstName, models.OnboardingNone:
		if err := a.Users.SetFirstName(ctx, u.ID, text); err != nil {
			return c.Send(somethingWrong)
		}
		return c.Send("What's your surname / last name?")
	case models.OnboardingAwaitLastName:
		if err := a.Users.SetLastName(ctx, u.ID, text); err != nil {
			return c.Send(somethingWrong)
		}
		return c.Send("Great. Please upload your CV as a PDF document.")
	case models.OnboardingAwaitCV:
		return c.Send("Please send a PDF file (document), not text.")
	}

	switch u.EditField {
	case models.EditPhone:
		phone, bad := digest.ValidatePhone(text)
		if bad != "" {
			return c.Send(bad+"\n/cancel to abort.", forceReply("+1 555 0100"))
		}
		if err := a.Users.SetPhone(ctx, u.ID, phone); err != nil {
			return c.Send(somethingWrong)
		}
		return a.sendSavedProfile(c, u.ID)
	case models.EditEmail:
		email, bad := digest.ValidateEmail(text)
		if bad != "" {
			return c.Send(bad+"\n/cancel to abort.", forceReply("email@example.com"))
		}
		if err := a.Users.SetEmail(ctx, u.ID, email); err != nil {
			return c.Send(somethingWrong)
		}
		return a.sendSavedProfile(c, u.ID)
	case models.EditLinkedIn:
		li, bad := digest.ValidateLinkedIn(text)
		if bad != "" {
			return c.Send(bad+"\n/cancel to abort.", forceReply("linkedin.com/in/…"))
		}
		if err := a.Users.SetLinkedIn(ctx, u.ID, li); err != nil {
			return c.Send(somethingWrong)
		}
		return a.sendSavedProfile(c, u.ID)
	case models.EditGitHub:
		gh, bad := digest.ValidateGitHub(text)
		if bad != "" {
			return c.Send(bad+"\n/cancel to abort.", forceReply("github.com/…"))
		}
		if err := a.Users.SetGitHub(ctx, u.ID, gh); err != nil {
			return c.Send(somethingWrong)
		}
		return a.sendSavedProfile(c, u.ID)
	case models.EditAwaitCV:
		return c.Send("Send a PDF document to add a CV, or /cancel.")
	case models.EditPrefLanguages, models.EditPrefRegion, models.EditPrefTimezone,
		models.EditPrefIndustriesLike, models.EditPrefIndustriesExclude, models.EditPrefSalary, models.EditPrefNotes:
		if err := a.applyPreferenceField(ctx, u.ID, u.EditField, text); err != nil {
			return c.Send(somethingWrong)
		}
		_ = a.Users.ClearEditState(ctx, u.ID)
		u2, _ := a.Users.GetByID(ctx, u.ID)
		if u2 == nil {
			return c.Send("Saved.")
		}
		return a.sendPreferencesMenu(c, u2)
	}

	if u.ContextEdit != models.ContextEditNone && u.EditCVID != nil {
		return a.applyContextEdit(c, u, text)
	}

	if u.OnboardingStep == models.OnboardingDone {
		return c.Send("Not sure what to do with that — use the menu below.", homeKeyboard())
	}
	return nil
}

func (a *App) sendSavedProfile(c tele.Context, userID uuid.UUID) error {
	u, err := a.Users.GetByID(context.Background(), userID)
	if err != nil || u == nil {
		return c.Send("Saved.")
	}
	return c.Send(formatProfile(u), profileKeyboard())
}

func (a *App) handleDocument(c tele.Context) error {
	ctx := context.Background()
	u, err := a.Users.GetByTelegramID(ctx, c.Sender().ID)
	if err != nil || u == nil {
		return c.Send("Send /start to begin.")
	}

	doc := c.Message().Document
	if doc == nil {
		return c.Send("No document received.")
	}
	if !strings.EqualFold(filepath.Ext(doc.FileName), ".pdf") && doc.MIME != "application/pdf" {
		return c.Send("Please upload a PDF file.")
	}

	expectCV := u.OnboardingStep == models.OnboardingAwaitCV || u.EditField == models.EditAwaitCV
	if !expectCV {
		return c.Send("Use the menu below to upload a new CV.", homeKeyboard())
	}

	_ = c.Notify(tele.UploadingDocument)

	cvID := uuid.New()
	fileID := doc.FileID

	reader, err := a.downloadFile(doc)
	if err != nil {
		slog.Error("download pdf", "err", err)
		return c.Send(somethingWrong)
	}
	defer reader.Close()

	rel, err := a.Store.SavePDF(u.ID, cvID, reader)
	if err != nil {
		slog.Error("save pdf", "err", err)
		return c.Send(somethingWrong)
	}

	title := doc.FileName
	if title == "" {
		title = "CV.pdf"
	}

	tx, err := a.CVs.BeginTx(ctx)
	if err != nil {
		_ = a.Store.Delete(rel)
		return c.Send(somethingWrong)
	}
	defer tx.Rollback(ctx)

	cv, err := a.CVs.Create(ctx, tx, cvID, u.ID, title, rel, &fileID)
	if err != nil {
		_ = a.Store.Delete(rel)
		return c.Send(somethingWrong)
	}

	if err := a.Enqueuer.EnqueueDigestCV(ctx, tx, cv.ID); err != nil {
		_ = a.Store.Delete(rel)
		return c.Send(somethingWrong)
	}

	if err := tx.Commit(ctx); err != nil {
		_ = a.Store.Delete(rel)
		return c.Send(somethingWrong)
	}

	var statusText string
	if u.OnboardingStep == models.OnboardingAwaitCV {
		_ = a.Users.CompleteOnboarding(ctx, u.ID)
		u2, _ := a.Users.GetByID(ctx, u.ID)
		name := u.DisplayName()
		if u2 != nil {
			name = u2.DisplayName()
		}
		statusText = fmt.Sprintf(
			"Onboarding complete, <b>%s</b>!\n\n⏳ Digesting “%s”…",
			esc(name), esc(title),
		)
	} else {
		_ = a.Users.ClearEditState(ctx, u.ID)
		statusText = fmt.Sprintf("⏳ Digesting “%s”…", esc(title))
	}

	msg, err := a.Bot.Send(c.Sender(), statusText, homeKeyboard())
	if err != nil {
		return err
	}
	if msg != nil {
		_ = a.CVs.SetTelegramMessageID(ctx, cv.ID, msg.ID)
	}
	return nil
}
