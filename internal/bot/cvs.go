package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"cv-extractor/internal/digest"
	"cv-extractor/internal/models"

	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"
)

func (a *App) handleCVs(c tele.Context) error {
	u, err := a.requireUser(c)
	if err != nil || u == nil {
		return err
	}
	if u.OnboardingStep != models.OnboardingDone {
		return c.Send("Finish onboarding first (/start).")
	}

	ctx := context.Background()
	list, err := a.CVs.ListByUser(ctx, u.ID)
	if err != nil {
		return c.Send("Failed to list CVs.")
	}
	if len(list) == 0 {
		m := &tele.ReplyMarkup{}
		m.Inline(m.Row(m.Data("Add CV", "cv_add")))
		return c.Send("No CVs yet.", m)
	}

	var b strings.Builder
	b.WriteString("Your CVs:\n\n")
	m := &tele.ReplyMarkup{}
	var rows []tele.Row
	for i, cv := range list {
		fmt.Fprintf(&b, "%d. %s [%s]\n", i+1, cv.Title, cv.Status)
		rows = append(rows, m.Row(
			m.Data("📄 "+truncate(cv.Title, 20), "cv_menu", cv.ID.String()),
		))
	}
	rows = append(rows, m.Row(m.Data("➕ Add CV", "cv_add")))
	m.Inline(rows...)
	return c.Send(b.String(), m)
}

func (a *App) handleAddCV(c tele.Context) error {
	u, err := a.requireUser(c)
	if err != nil || u == nil {
		return err
	}
	if u.OnboardingStep != models.OnboardingDone {
		return c.Send("Finish onboarding first (/start).")
	}
	_ = a.Users.SetEditField(context.Background(), u.ID, models.EditAwaitCV)
	return c.Send("Send your CV as a PDF document (or /cancel).")
}

func (a *App) sendCVMenu(c tele.Context, u *models.User, id uuid.UUID) error {
	cv, err := a.CVs.GetByID(context.Background(), id)
	if err != nil || cv == nil || cv.UserID != u.ID {
		return c.Send("CV not found.")
	}
	m := &tele.ReplyMarkup{}
	sid := id.String()
	m.Inline(
		m.Row(m.Data("View context", "cv_ctx", sid)),
		m.Row(m.Data("Edit context", "cv_efields", sid)),
		m.Row(m.Data("Edit title", "cv_title", sid)),
		m.Row(m.Data("Download PDF", "cv_dl", sid)),
		m.Row(m.Data("Delete", "cv_del", sid)),
	)
	return c.Send(fmt.Sprintf("%s\nStatus: %s", cv.Title, cv.Status), m)
}

func (a *App) sendCVContext(c tele.Context, u *models.User, id uuid.UUID) error {
	cv, err := a.CVs.GetByID(context.Background(), id)
	if err != nil || cv == nil || cv.UserID != u.ID {
		return c.Send("CV not found.")
	}
	switch cv.Status {
	case models.CVStatusPending, models.CVStatusProcessing:
		return c.Send("Still digesting…")
	case models.CVStatusFailed:
		msg := "unknown error"
		if cv.ErrorMessage != nil {
			msg = *cv.ErrorMessage
		}
		return c.Send("Digest failed: " + msg)
	}
	if len(cv.Context) == 0 {
		return c.Send("No context yet.")
	}
	var profile digest.CVProfile
	if err := json.Unmarshal(cv.Context, &profile); err != nil {
		return c.Send(string(cv.Context))
	}
	return c.Send(digest.FormatProfile(profile))
}

func (a *App) sendCVFile(c tele.Context, u *models.User, id uuid.UUID) error {
	ctx := context.Background()
	cv, err := a.CVs.GetByID(ctx, id)
	if err != nil || cv == nil || cv.UserID != u.ID {
		return c.Send("CV not found.")
	}

	if cv.TelegramFileID != nil && *cv.TelegramFileID != "" {
		doc := &tele.Document{File: tele.File{FileID: *cv.TelegramFileID}}
		doc.FileName = cv.Title
		_, err := a.Bot.Send(c.Sender(), doc)
		return err
	}

	abs := a.Store.AbsolutePath(cv.StoragePath)
	if _, err := os.Stat(abs); err != nil {
		return c.Send("File missing on disk.")
	}
	doc := &tele.Document{File: tele.FromDisk(abs)}
	doc.FileName = cv.Title
	msg, err := a.Bot.Send(c.Sender(), doc)
	if err != nil {
		return err
	}
	if msg.Document != nil && msg.Document.FileID != "" {
		_ = a.CVs.SetTelegramFileID(ctx, cv.ID, msg.Document.FileID)
	}
	return nil
}

func (a *App) deleteCV(c tele.Context, u *models.User, id uuid.UUID) error {
	ctx := context.Background()
	cv, err := a.CVs.Delete(ctx, id, u.ID)
	if err != nil {
		return c.Send("Delete failed.")
	}
	if cv == nil {
		return c.Send("CV not found.")
	}
	_ = a.Store.Delete(cv.StoragePath)
	return c.Send(fmt.Sprintf("Deleted %s.", cv.Title))
}
