package bot

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"cv-extractor/internal/digest"
	"cv-extractor/internal/models"

	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"
)

func (a *App) handleStart(c tele.Context) error {
	ctx := context.Background()
	u, err := a.Users.UpsertByTelegramID(ctx, c.Sender().ID)
	if err != nil {
		return c.Send("Failed to start. Try again.")
	}

	switch u.OnboardingStep {
	case models.OnboardingDone:
		return c.Send(fmt.Sprintf("Welcome back, %s!\n\nCommands:\n/profile — your profile\n/cvs — manage CVs\n/addcv — upload a new CV", u.DisplayName()))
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

	switch u.OnboardingStep {
	case models.OnboardingAwaitFirstName, models.OnboardingNone:
		if err := a.Users.SetFirstName(ctx, u.ID, text); err != nil {
			return c.Send("Failed to save name.")
		}
		return c.Send("What's your surname / last name?")
	case models.OnboardingAwaitLastName:
		if err := a.Users.SetLastName(ctx, u.ID, text); err != nil {
			return c.Send("Failed to save surname.")
		}
		return c.Send("Great. Please upload your CV as a PDF document.")
	case models.OnboardingAwaitCV:
		return c.Send("Please send a PDF file (document), not text.")
	}

	switch u.EditField {
	case models.EditPhone:
		if err := a.Users.SetPhone(ctx, u.ID, text); err != nil {
			return c.Send("Failed to save phone.")
		}
		return c.Send("Phone saved. /profile")
	case models.EditEmail:
		if err := a.Users.SetEmail(ctx, u.ID, text); err != nil {
			return c.Send("Failed to save email.")
		}
		return c.Send("Email saved. /profile")
	case models.EditLinkedIn:
		li := digest.ContactInfo{LinkedIn: text}
		digest.NormalizeContactURLs(&li)
		if err := a.Users.SetLinkedIn(ctx, u.ID, li.LinkedIn); err != nil {
			return c.Send("Failed to save LinkedIn.")
		}
		return c.Send("LinkedIn saved. /profile")
	case models.EditGitHub:
		gh := digest.ContactInfo{GitHub: text}
		digest.NormalizeContactURLs(&gh)
		if err := a.Users.SetGitHub(ctx, u.ID, gh.GitHub); err != nil {
			return c.Send("Failed to save GitHub.")
		}
		return c.Send("GitHub saved. /profile")
	case models.EditAwaitCV:
		return c.Send("Send a PDF document to add a CV, or /cancel.")
	}

	if u.ContextEdit != models.ContextEditNone && u.EditCVID != nil {
		return a.applyContextEdit(c, u, text)
	}

	return nil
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
		return c.Send("Use /addcv to upload a new CV.")
	}

	cvID := uuid.New()
	fileID := doc.FileID

	reader, err := a.downloadFile(doc)
	if err != nil {
		slog.Error("download pdf", "err", err)
		return c.Send("Failed to download file from Telegram.")
	}
	defer reader.Close()

	rel, err := a.Store.SavePDF(u.ID, cvID, reader)
	if err != nil {
		slog.Error("save pdf", "err", err)
		return c.Send("Failed to store PDF.")
	}

	title := doc.FileName
	if title == "" {
		title = "CV.pdf"
	}

	tx, err := a.CVs.BeginTx(ctx)
	if err != nil {
		_ = a.Store.Delete(rel)
		return c.Send("DB error.")
	}
	defer tx.Rollback(ctx)

	cv, err := a.CVs.Create(ctx, tx, cvID, u.ID, title, rel, &fileID)
	if err != nil {
		_ = a.Store.Delete(rel)
		return c.Send("Failed to save CV record.")
	}

	if err := a.Enqueuer.EnqueueDigestCV(ctx, tx, cv.ID); err != nil {
		_ = a.Store.Delete(rel)
		return c.Send("Failed to enqueue digest job.")
	}

	if err := tx.Commit(ctx); err != nil {
		_ = a.Store.Delete(rel)
		return c.Send("Failed to commit.")
	}

	if u.OnboardingStep == models.OnboardingAwaitCV {
		_ = a.Users.CompleteOnboarding(ctx, u.ID)
		u2, _ := a.Users.GetByID(ctx, u.ID)
		name := u.DisplayName()
		if u2 != nil {
			name = u2.DisplayName()
		}
		return c.Send(fmt.Sprintf(
			"Onboarding complete, %s!\n\nCV %q saved and digesting in the background.\nYou'll get a message when it's ready.\n\n/profile · /cvs · /addcv",
			name, title,
		))
	}

	_ = a.Users.ClearEditState(ctx, u.ID)
	return c.Send(fmt.Sprintf("CV %q uploaded. Digesting… You'll be notified when ready.", title))
}
