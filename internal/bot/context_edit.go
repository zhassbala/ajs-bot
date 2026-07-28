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
	cv, err := a.CVs.GetByID(ctx, cvID)
	if err != nil || cv == nil || cv.UserID != u.ID {
		return c.Send("CV not found.")
	}
	if len(cv.Context) == 0 {
		return c.Send("No contact info in this CV.")
	}
	var profile digest.CVProfile
	if err := json.Unmarshal(cv.Context, &profile); err != nil {
		return c.Send("Failed to read CV context.")
	}
	if !profile.Contact.HasAny() {
		return c.Send("No contact info found in this CV.")
	}
	ci := profile.Contact
	digest.NormalizeContactURLs(&ci)
	if err := a.Users.ApplyContactInfo(ctx, u.ID,
		strings.TrimSpace(ci.Email),
		strings.TrimSpace(ci.Phone),
		strings.TrimSpace(ci.LinkedIn),
		strings.TrimSpace(ci.GitHub),
	); err != nil {
		return c.Send("Failed to update profile.")
	}
	u2, _ := a.Users.GetByID(ctx, u.ID)
	if u2 == nil {
		return c.Send("Profile updated.")
	}
	return c.Send("✅ Profile updated from CV.\n\n" + formatProfile(u2))
}

func (a *App) sendEditFields(c tele.Context, id uuid.UUID) error {
	sid := id.String()
	m := &tele.ReplyMarkup{}
	m.Inline(
		m.Row(m.Data("primary_role", "cv_edit", sid, "primary_role")),
		m.Row(m.Data("seniority", "cv_edit", sid, "seniority")),
		m.Row(m.Data("queries", "cv_edit", sid, "queries")),
		m.Row(m.Data("must_have", "cv_edit", sid, "must_have")),
		m.Row(m.Data("nice_to_have", "cv_edit", sid, "nice_to_have")),
		m.Row(m.Data("exclude_keywords", "cv_edit", sid, "exclude_keywords")),
		m.Row(m.Data("skills / domains…", "cv_skills", sid)),
	)
	return c.Send("Which field to edit?", m)
}

func (a *App) sendSkillEditFields(c tele.Context, id uuid.UUID) error {
	sid := id.String()
	m := &tele.ReplyMarkup{}
	m.Inline(
		m.Row(m.Data("languages", "cv_edit", sid, "skill_languages")),
		m.Row(m.Data("frameworks", "cv_edit", sid, "skill_frameworks")),
		m.Row(m.Data("databases", "cv_edit", sid, "skill_databases")),
		m.Row(m.Data("cloud", "cv_edit", sid, "skill_cloud")),
		m.Row(m.Data("testing", "cv_edit", sid, "skill_testing")),
		m.Row(m.Data("devops", "cv_edit", sid, "skill_devops")),
		m.Row(m.Data("tools", "cv_edit", sid, "skill_tools")),
		m.Row(m.Data("domains", "cv_edit", sid, "domains")),
		m.Row(m.Data("« back", "cv_efields", sid)),
	)
	return c.Send("Which skill category?", m)
}

func (a *App) startContextEdit(c tele.Context, u *models.User, id uuid.UUID, field models.ContextEditField) error {
	cv, err := a.CVs.GetByID(context.Background(), id)
	if err != nil || cv == nil || cv.UserID != u.ID {
		return c.Send("CV not found.")
	}
	_ = a.Users.SetContextEdit(context.Background(), u.ID, id, field)
	hint := "Send the new value."
	switch field {
	case models.ContextEditTitle:
		hint = "Send the new title."
	case models.ContextEditQueries, models.ContextEditMustHave, models.ContextEditNiceToHave,
		models.ContextEditExcludeKeywords, models.ContextEditSkillLanguages, models.ContextEditSkillFrameworks,
		models.ContextEditSkillDatabases, models.ContextEditSkillCloud, models.ContextEditSkillTesting,
		models.ContextEditSkillDevOps, models.ContextEditSkillTools, models.ContextEditDomains:
		hint = "Send comma-separated values (e.g. go, postgres, docker)."
	}
	return c.Send(fmt.Sprintf("Editing %s.\n%s\n/cancel to abort.", field, hint))
}

func (a *App) applyContextEdit(c tele.Context, u *models.User, text string) error {
	ctx := context.Background()
	cv, err := a.CVs.GetByID(ctx, *u.EditCVID)
	if err != nil || cv == nil || cv.UserID != u.ID {
		_ = a.Users.ClearEditState(ctx, u.ID)
		return c.Send("CV not found.")
	}

	if u.ContextEdit == models.ContextEditTitle {
		if err := a.CVs.UpdateTitle(ctx, cv.ID, u.ID, text); err != nil {
			return c.Send("Failed to save title.")
		}
		_ = a.Users.ClearEditState(ctx, u.ID)
		return c.Send(fmt.Sprintf("✅ Title updated to %q.", text))
	}

	var profile digest.CVProfile
	if len(cv.Context) > 0 {
		if err := json.Unmarshal(cv.Context, &profile); err != nil {
			return c.Send("Existing context is corrupt; cannot edit.")
		}
	}

	switch u.ContextEdit {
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
		return c.Send("Failed to encode context.")
	}
	if err := a.CVs.UpdateContextRaw(ctx, cv.ID, u.ID, raw); err != nil {
		return c.Send("Failed to save.")
	}
	_ = a.Users.ClearEditState(ctx, u.ID)
	return c.Send("✅ Context updated.\n\n" + digest.FormatProfile(profile))
}
