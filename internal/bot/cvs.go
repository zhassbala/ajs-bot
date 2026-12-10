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
		return c.Send("Finish onboarding first — tap /start.")
	}
	return a.sendCVList(c, u, false)
}

func (a *App) handleAddCV(c tele.Context) error {
	u, err := a.requireUser(c)
	if err != nil || u == nil {
		return err
	}
	if u.OnboardingStep != models.OnboardingDone {
		return c.Send("Finish onboarding first — tap /start.")
	}
	_ = a.Users.SetEditField(context.Background(), u.ID, models.EditAwaitCV)
	return c.Send("Send your CV as a PDF (or /cancel).", forceReply("CV.pdf"))
}

func (a *App) sendCVList(c tele.Context, u *models.User, edit bool) error {
	ctx := context.Background()
	list, err := a.CVs.ListByUser(ctx, u.ID)
	if err != nil {
		return c.Send(somethingWrong)
	}

	var text string
	m := &tele.ReplyMarkup{}
	if len(list) == 0 {
		text = "No CVs yet."
		m.Inline(m.Row(m.Data("Add CV", "cv_add")))
	} else {
		var b strings.Builder
		b.WriteString("<b>Your CVs</b>\n\n")
		var rows []tele.Row
		for i, cv := range list {
			fmt.Fprintf(&b, "%d. %s — %s\n", i+1, esc(cv.Title), statusLabel(cv.Status))
			rows = append(rows, m.Row(
				m.Data("📄 "+truncate(cv.Title, 20), "cv_menu", cv.ID.String()),
			))
		}
		rows = append(rows, m.Row(m.Data("➕ Add CV", "cv_add")))
		m.Inline(rows...)
		text = b.String()
	}

	if edit {
		return c.EditOrSend(text, m)
	}
	return c.Send(text, m)
}

func (a *App) cvGone(c tele.Context, u *models.User) error {
	return a.sendCVList(c, u, true)
}

func (a *App) loadOwnedCV(c tele.Context, u *models.User, id uuid.UUID) (*models.CV, error) {
	cv, err := a.CVs.GetByID(context.Background(), id)
	if err != nil {
		return nil, err
	}
	if cv == nil || cv.UserID != u.ID {
		return nil, a.cvGone(c, u)
	}
	return cv, nil
}

func (a *App) sendCVMenu(c tele.Context, u *models.User, id uuid.UUID) error {
	cv, err := a.loadOwnedCV(c, u, id)
	if cv == nil {
		return err
	}
	m := &tele.ReplyMarkup{}
	sid := id.String()
	activeLabel := "Activate"
	if cv.IsActive {
		activeLabel = "Deactivate"
	}
	var rows []tele.Row
	if cv.Status == models.CVStatusFailed {
		rows = append(rows, m.Row(m.Data("Retry digest", "cv_retry", sid)))
	}
	rows = append(rows,
		m.Row(m.Data("View context", "cv_ctx", sid)),
		m.Row(m.Data("Edit context", "cv_efields", sid)),
		m.Row(m.Data("Edit title", "cv_title", sid)),
		m.Row(m.Data("Download PDF", "cv_dl", sid)),
		m.Row(m.Data(activeLabel, "cv_active", sid)),
		m.Row(m.Data("Delete", "cv_del", sid)),
		m.Row(m.Data("« Back", "cv_list")),
	)
	m.Inline(rows...)
	status := statusLabel(cv.Status)
	active := "inactive"
	if cv.IsActive {
		active = "active"
	}
	text := fmt.Sprintf("<b>%s</b>\nStatus: %s · %s", esc(cv.Title), status, active)
	if cv.Status == models.CVStatusFailed && cv.ErrorMessage != nil && *cv.ErrorMessage != "" {
		text += "\n" + esc(*cv.ErrorMessage)
	}
	return c.EditOrSend(text, m)
}

func (a *App) retryDigest(c tele.Context, u *models.User, id uuid.UUID) error {
	ctx := context.Background()
	cv, err := a.loadOwnedCV(c, u, id)
	if cv == nil {
		return err
	}
	if cv.Status != models.CVStatusFailed {
		return a.sendCVMenu(c, u, id)
	}
	if a.Enqueuer == nil {
		return c.EditOrSend(somethingWrong)
	}
	tx, err := a.CVs.BeginTx(ctx)
	if err != nil {
		return c.EditOrSend(somethingWrong)
	}
	defer tx.Rollback(ctx)
	reset, err := a.CVs.ResetFailed(ctx, tx, id, u.ID)
	if err != nil {
		return c.EditOrSend(somethingWrong)
	}
	if !reset {
		return a.sendCVMenu(c, u, id)
	}
	if err := a.Enqueuer.EnqueueDigestCV(ctx, tx, id); err != nil {
		return c.EditOrSend(somethingWrong)
	}
	if err := tx.Commit(ctx); err != nil {
		return c.EditOrSend(somethingWrong)
	}
	if msg := c.Message(); msg != nil {
		_ = a.CVs.SetTelegramMessageID(ctx, id, msg.ID)
	}
	respondToast(c, "Queued")
	return c.EditOrSend(fmt.Sprintf("⏳ Digesting “%s”…", esc(cv.Title)))
}

func (a *App) toggleCVActive(c tele.Context, u *models.User, id uuid.UUID) error {
	ctx := context.Background()
	cv, err := a.loadOwnedCV(c, u, id)
	if cv == nil {
		return err
	}
	if err := a.CVs.SetActive(ctx, id, u.ID, !cv.IsActive); err != nil {
		return c.EditOrSend(somethingWrong)
	}
	respondToast(c, "Updated")
	return a.sendCVMenu(c, u, id)
}

func (a *App) sendCVContext(c tele.Context, u *models.User, id uuid.UUID) error {
	cv, err := a.loadOwnedCV(c, u, id)
	if cv == nil {
		return err
	}
	m := &tele.ReplyMarkup{}
	m.Inline(m.Row(m.Data("« Back", "cv_menu", id.String())))

	switch cv.Status {
	case models.CVStatusPending, models.CVStatusProcessing:
		return c.EditOrSend("Still digesting…", m)
	case models.CVStatusFailed:
		msg := "unknown error"
		if cv.ErrorMessage != nil {
			msg = *cv.ErrorMessage
		}
		return c.EditOrSend("Digest failed: "+esc(msg), m)
	}
	if len(cv.Context) == 0 {
		return c.EditOrSend("No context yet.", m)
	}
	var profile digest.CVProfile
	if err := json.Unmarshal(cv.Context, &profile); err != nil {
		return c.EditOrSend(esc(string(cv.Context)), m)
	}
	return c.EditOrSend(digest.FormatProfile(profile), m)
}

func (a *App) sendCVFile(c tele.Context, u *models.User, id uuid.UUID) error {
	ctx := context.Background()
	cv, err := a.CVs.GetByID(ctx, id)
	if err != nil || cv == nil || cv.UserID != u.ID {
		return a.sendCVList(c, u, true)
	}

	_ = c.Notify(tele.UploadingDocument)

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

func (a *App) sendDeleteConfirm(c tele.Context, u *models.User, id uuid.UUID) error {
	cv, err := a.loadOwnedCV(c, u, id)
	if cv == nil {
		return err
	}
	m := &tele.ReplyMarkup{}
	sid := id.String()
	m.Inline(
		m.Row(
			m.Data("Yes, delete", "cv_del_confirm", sid),
			m.Data("« Back", "cv_del_cancel", sid),
		),
	)
	return c.EditOrSend(fmt.Sprintf("Delete <b>%s</b>?", esc(cv.Title)), m)
}

func (a *App) deleteCV(c tele.Context, u *models.User, id uuid.UUID) error {
	ctx := context.Background()
	cv, err := a.CVs.Delete(ctx, id, u.ID)
	if err != nil {
		return c.EditOrSend(somethingWrong)
	}
	if cv == nil {
		return a.sendCVList(c, u, true)
	}
	_ = a.Store.Delete(cv.StoragePath)
	respondToast(c, "Deleted")
	return a.sendCVList(c, u, true)
}
