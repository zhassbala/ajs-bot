package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"cv-extractor/internal/digest"
	"cv-extractor/internal/models"

	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"
)

func (a *App) applyContactFromCV(c tele.Context, u *models.User, cvID uuid.UUID) error {
	ctx := context.Background()
	cv, err := a.loadOwnedCV(c, u, cvID)
	if cv == nil {
		return err
	}
	if len(cv.Context) == 0 {
		return c.EditOrSend("No contact info in this CV.")
	}
	var profile digest.CVProfile
	if err := json.Unmarshal(cv.Context, &profile); err != nil {
		return c.EditOrSend(somethingWrong)
	}
	if !profile.Contact.HasAny() {
		return c.EditOrSend("No contact info found in this CV.")
	}
	ci := profile.Contact
	digest.NormalizeContactURLs(&ci)
	if err := a.Users.ApplyContactInfo(ctx, u.ID,
		strings.TrimSpace(ci.Email),
		strings.TrimSpace(ci.Phone),
		strings.TrimSpace(ci.LinkedIn),
		strings.TrimSpace(ci.GitHub),
	); err != nil {
		return c.EditOrSend(somethingWrong)
	}
	u2, _ := a.Users.GetByID(ctx, u.ID)
	if u2 == nil {
		return c.EditOrSend("Profile updated.")
	}
	return c.EditOrSend("✅ Profile updated from CV.\n\n"+formatProfile(u2), profileKeyboard())
}

func (a *App) sendEditFields(c tele.Context, u *models.User, id uuid.UUID) error {
	if cv, err := a.loadOwnedCV(c, u, id); cv == nil {
		return err
	}
	sid := id.String()
	m := &tele.ReplyMarkup{}
	m.Inline(
		m.Row(m.Data(fieldLabel(models.ContextEditPrimaryRole), "cv_edit", sid, "primary_role")),
		m.Row(m.Data(fieldLabel(models.ContextEditSeniority), "cv_edit", sid, "seniority")),
		m.Row(m.Data(fieldLabel(models.ContextEditQueries), "cv_edit", sid, "queries")),
		m.Row(m.Data(fieldLabel(models.ContextEditMustHave), "cv_edit", sid, "must_have")),
		m.Row(m.Data(fieldLabel(models.ContextEditNiceToHave), "cv_edit", sid, "nice_to_have")),
		m.Row(m.Data(fieldLabel(models.ContextEditExcludeKeywords), "cv_edit", sid, "exclude_keywords")),
		m.Row(m.Data("Skills / domains…", "cv_skills", sid)),
		m.Row(m.Data("« Back", "cv_menu", sid)),
	)
	return c.EditOrSend("Which field to edit?", m)
}

func (a *App) sendSkillEditFields(c tele.Context, u *models.User, id uuid.UUID) error {
	if cv, err := a.loadOwnedCV(c, u, id); cv == nil {
		return err
	}
	sid := id.String()
	m := &tele.ReplyMarkup{}
	m.Inline(
		m.Row(m.Data(fieldLabel(models.ContextEditSkillLanguages), "cv_edit", sid, "skill_languages")),
		m.Row(m.Data(fieldLabel(models.ContextEditSkillFrameworks), "cv_edit", sid, "skill_frameworks")),
		m.Row(m.Data(fieldLabel(models.ContextEditSkillDatabases), "cv_edit", sid, "skill_databases")),
		m.Row(m.Data(fieldLabel(models.ContextEditSkillCloud), "cv_edit", sid, "skill_cloud")),
		m.Row(m.Data(fieldLabel(models.ContextEditSkillTesting), "cv_edit", sid, "skill_testing")),
		m.Row(m.Data(fieldLabel(models.ContextEditSkillDevOps), "cv_edit", sid, "skill_devops")),
		m.Row(m.Data(fieldLabel(models.ContextEditSkillTools), "cv_edit", sid, "skill_tools")),
		m.Row(m.Data(fieldLabel(models.ContextEditDomains), "cv_edit", sid, "domains")),
		m.Row(m.Data("« Back", "cv_efields", sid)),
	)
	return c.EditOrSend("Which skill category?", m)
}

func currentFieldValue(cv *models.CV, field models.ContextEditField) string {
	if field == models.ContextEditTitle {
		return strings.TrimSpace(cv.Title)
	}
	if len(cv.Context) == 0 {
		return ""
	}
	var profile digest.CVProfile
	if err := json.Unmarshal(cv.Context, &profile); err != nil {
		return ""
	}
	join := func(items []string) string {
		return strings.Join(items, ", ")
	}
	skillNames := func(items []digest.SkillItem) string {
		return join(digest.SkillNames(items))
	}
	switch field {
	case models.ContextEditPrimaryRole:
		return strings.TrimSpace(profile.Candidate.PrimaryRole.Value)
	case models.ContextEditSeniority:
		return strings.TrimSpace(profile.Candidate.Seniority.Value)
	case models.ContextEditQueries:
		return join(profile.Search.Queries)
	case models.ContextEditMustHave:
		return join(profile.Search.MustHave)
	case models.ContextEditNiceToHave:
		return join(profile.Search.NiceToHave)
	case models.ContextEditExcludeKeywords:
		return join(profile.Search.ExcludeKeywords)
	case models.ContextEditSkillLanguages:
		return skillNames(profile.Candidate.Skills.Languages)
	case models.ContextEditSkillFrameworks:
		return skillNames(profile.Candidate.Skills.Frameworks)
	case models.ContextEditSkillDatabases:
		return skillNames(profile.Candidate.Skills.Databases)
	case models.ContextEditSkillCloud:
		return skillNames(profile.Candidate.Skills.Cloud)
	case models.ContextEditSkillTesting:
		return skillNames(profile.Candidate.Skills.Testing)
	case models.ContextEditSkillDevOps:
		return skillNames(profile.Candidate.Skills.DevOps)
	case models.ContextEditSkillTools:
		return skillNames(profile.Candidate.Skills.Tools)
	case models.ContextEditDomains:
		return skillNames(profile.Candidate.Domains)
	default:
		return ""
	}
}

func (a *App) startContextEdit(c tele.Context, u *models.User, id uuid.UUID, field models.ContextEditField) error {
	cv, err := a.loadOwnedCV(c, u, id)
	if cv == nil {
		return err
	}
	_ = a.Users.SetContextEdit(context.Background(), u.ID, id, field)
	hint := "Send the new value."
	placeholder := fieldLabel(field)
	switch field {
	case models.ContextEditTitle:
		hint = "Send the new title."
		placeholder = "New title"
	case models.ContextEditQueries, models.ContextEditMustHave, models.ContextEditNiceToHave,
		models.ContextEditExcludeKeywords, models.ContextEditSkillLanguages, models.ContextEditSkillFrameworks,
		models.ContextEditSkillDatabases, models.ContextEditSkillCloud, models.ContextEditSkillTesting,
		models.ContextEditSkillDevOps, models.ContextEditSkillTools, models.ContextEditDomains:
		hint = "Send new comma-separated list…"
		placeholder = "go, postgres, docker"
	}

	cur := currentFieldValue(cv, field)
	curDisp := "—"
	if cur != "" {
		curDisp = esc(cur)
	}
	return c.Send(
		fmt.Sprintf(
			"Editing <b>%s</b>\nCurrent: <code>%s</code>\n%s\n/cancel to abort.",
			esc(fieldLabel(field)), curDisp, hint,
		),
		forceReply(placeholder),
	)
}

func (a *App) applyContextEdit(c tele.Context, u *models.User, text string) error {
	ctx := context.Background()
	cvID := *u.EditCVID
	field := u.ContextEdit

	cv, err := a.CVs.GetByID(ctx, cvID)
	if err != nil || cv == nil || cv.UserID != u.ID {
		_ = a.Users.ClearEditState(ctx, u.ID)
		return c.Send("CV not found.")
	}

	back := &tele.ReplyMarkup{}
	back.Inline(back.Row(back.Data("« Back", "cv_menu", cvID.String())))

	if field == models.ContextEditTitle {
		if err := a.CVs.UpdateTitle(ctx, cv.ID, u.ID, text); err != nil {
			return c.Send(somethingWrong)
		}
		_ = a.Users.ClearEditState(ctx, u.ID)
		return c.Send(
			fmt.Sprintf("✅ Title updated to <b>%s</b>.", esc(text)),
			back,
		)
	}

	var profile digest.CVProfile
	if len(cv.Context) > 0 {
		if err := json.Unmarshal(cv.Context, &profile); err != nil {
			return c.Send("Existing context is corrupt; cannot edit.")
		}
	}

	switch field {
	case models.ContextEditPrimaryRole:
		profile.Candidate.PrimaryRole = digest.ConfidentString{Value: text, Confidence: 1.0}
	case models.ContextEditSeniority:
		profile.Candidate.Seniority = digest.ConfidentString{Value: text, Confidence: 1.0}
	case models.ContextEditQueries:
		profile.Search.Queries = splitCSV(text)
	case models.ContextEditMustHave:
		profile.Search.MustHave = splitCSVLower(text)
	case models.ContextEditNiceToHave:
		profile.Search.NiceToHave = splitCSVLower(text)
	case models.ContextEditExcludeKeywords:
		profile.Search.ExcludeKeywords = splitCSVLower(text)
	case models.ContextEditSkillLanguages:
		profile.Candidate.Skills.Languages = digest.SkillsFromCSV(text)
	case models.ContextEditSkillFrameworks:
		profile.Candidate.Skills.Frameworks = digest.SkillsFromCSV(text)
	case models.ContextEditSkillDatabases:
		profile.Candidate.Skills.Databases = digest.SkillsFromCSV(text)
	case models.ContextEditSkillCloud:
		profile.Candidate.Skills.Cloud = digest.SkillsFromCSV(text)
	case models.ContextEditSkillTesting:
		profile.Candidate.Skills.Testing = digest.SkillsFromCSV(text)
	case models.ContextEditSkillDevOps:
		profile.Candidate.Skills.DevOps = digest.SkillsFromCSV(text)
	case models.ContextEditSkillTools:
		profile.Candidate.Skills.Tools = digest.SkillsFromCSV(text)
	case models.ContextEditDomains:
		profile.Candidate.Domains = digest.SkillsFromCSV(text)
	default:
		return c.Send("Unknown field.")
	}

	raw, err := json.Marshal(profile)
	if err != nil {
		return c.Send(somethingWrong)
	}
	if err := a.CVs.UpdateContextRaw(ctx, cv.ID, u.ID, raw); err != nil {
		return c.Send(somethingWrong)
	}
	_ = a.Users.ClearEditState(ctx, u.ID)
	return c.Send(
		fmt.Sprintf("✅ <b>%s</b> updated to:\n<code>%s</code>", esc(fieldLabel(field)), esc(text)),
		back,
	)
}
