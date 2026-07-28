package bot

import (
	"context"
	"strings"

	"cv-extractor/internal/models"

	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"
)

func (a *App) handleCallback(c tele.Context) error {
	_ = c.Respond()
	u, err := a.requireUser(c)
	if err != nil || u == nil {
		return err
	}
	ctx := context.Background()
	unique, payload := parseCallback(c.Callback().Data)

	switch unique {
	case "prof_email":
		_ = a.Users.SetEditField(ctx, u.ID, models.EditEmail)
		return c.Send("Send your email (or /cancel).")
	case "prof_phone":
		_ = a.Users.SetEditField(ctx, u.ID, models.EditPhone)
		return c.Send("Send your phone number (or /cancel).")
	case "prof_linkedin":
		_ = a.Users.SetEditField(ctx, u.ID, models.EditLinkedIn)
		return c.Send("Send your LinkedIn URL (or /cancel).")
	case "prof_github":
		_ = a.Users.SetEditField(ctx, u.ID, models.EditGitHub)
		return c.Send("Send your GitHub URL (or /cancel).")
	case "contact_yes":
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.Send("Invalid CV.")
		}
		return a.applyContactFromCV(c, u, id)
	case "contact_no":
		return c.Send("Got it — profile left unchanged.")
	case "cv_add":
		_ = a.Users.SetEditField(ctx, u.ID, models.EditAwaitCV)
		return c.Send("Send your CV as a PDF document (or /cancel).")
	case "cv_menu":
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.Send("Invalid CV.")
		}
		return a.sendCVMenu(c, u, id)
	case "cv_ctx":
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.Send("Invalid CV.")
		}
		return a.sendCVContext(c, u, id)
	case "cv_dl":
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.Send("Invalid CV.")
		}
		return a.sendCVFile(c, u, id)
	case "cv_del":
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.Send("Invalid CV.")
		}
		return a.deleteCV(c, u, id)
	case "cv_efields":
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.Send("Invalid CV.")
		}
		return a.sendEditFields(c, id)
	case "cv_skills":
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.Send("Invalid CV.")
		}
		return a.sendSkillEditFields(c, id)
	case "cv_title":
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.Send("Invalid CV.")
		}
		return a.startContextEdit(c, u, id, models.ContextEditTitle)
	case "cv_edit":
		parts := strings.SplitN(payload, "|", 2)
		if len(parts) != 2 {
			return c.Send("Invalid edit.")
		}
		id, err := uuid.Parse(parts[0])
		if err != nil {
			return c.Send("Invalid CV.")
		}
		return a.startContextEdit(c, u, id, models.ContextEditField(parts[1]))
	}
	return nil
}
