package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"cv-extractor/internal/digest"
	"cv-extractor/internal/models"

	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"
)

func (a *App) handlePreferencesMenu(c tele.Context) error {
	u, err := a.requireUser(c)
	if err != nil || u == nil {
		return err
	}
	return a.sendPreferencesMenu(c, u)
}

func (a *App) sendPreferencesMenu(c tele.Context, u *models.User) error {
	prefs := loadPreferences(u)
	text := formatPreferences(prefs)
	m := &tele.ReplyMarkup{}
	m.Inline(
		m.Row(m.Data("Spoken languages", "pref_languages")),
		m.Row(m.Data("Region", "pref_region")),
		m.Row(m.Data("Timezone", "pref_timezone")),
		m.Row(m.Data("Preferred industries", "pref_industries_preferred")),
		m.Row(m.Data("Excluded industries", "pref_industries_excluded")),
		m.Row(m.Data("Salary expectations", "pref_salary")),
		m.Row(m.Data("Personal preferences", "pref_notes")),
		m.Row(m.Data("Hidden companies", "pref_hidden")),
		m.Row(m.Data(hardNoLabel(prefs.Industries.Dealbreaker, "Hide excluded industries", "Score excluded industries"), "pref_toggle|industries")),
		m.Row(m.Data(hardNoLabel(prefs.Salary.Dealbreaker, "Hide jobs below salary floor", "Score jobs below salary floor"), "pref_toggle|salary")),
		m.Row(m.Data("« Back", "prof_menu")),
	)
	return c.EditOrSend(text, m)
}

func hardNoLabel(on bool, onText, offText string) string {
	if on {
		return onText
	}
	return offText
}

func loadPreferences(u *models.User) digest.UserPreferences {
	if len(u.Preferences) == 0 {
		return digest.DefaultUserPreferences()
	}
	var prefs digest.UserPreferences
	if err := json.Unmarshal(u.Preferences, &prefs); err != nil {
		slog.Warn("unmarshal preferences", "user_id", u.ID, "err", err)
		return digest.DefaultUserPreferences()
	}
	return prefs
}

func formatPreferences(prefs digest.UserPreferences) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<b>⚙️ Preferences</b>\n\n")

	langList := "—"
	if len(prefs.Languages.Spoken) > 0 {
		langList = strings.Join(digest.SkillNames(prefs.Languages.Spoken), ", ")
	}
	fmt.Fprintf(&b, "<b>Spoken languages</b>\n%s\nA job that requires another language is hidden.\n\n", esc(langList))

	// Location
	region := "—"
	if strings.TrimSpace(prefs.Location.Region.Value) != "" {
		region = esc(prefs.Location.Region.Value)
	}
	timezone := "—"
	if strings.TrimSpace(prefs.Location.Timezone.Value) != "" {
		timezone = esc(prefs.Location.Timezone.Value)
	}
	fmt.Fprintf(&b, "<b>Location / Timezone</b>\nRegion: %s\nTimezone: %s\nA closed country list hides the job. A timezone gap only lowers the score.\n\n", region, timezone)

	industryRule := "lowered in the score"
	if prefs.Industries.Dealbreaker {
		industryRule = "hidden"
	}
	preferredList := "—"
	if len(prefs.Industries.Preferred) > 0 {
		preferredList = strings.Join(digest.SkillNames(prefs.Industries.Preferred), ", ")
	}
	excludedList := "—"
	if len(prefs.Industries.Excluded) > 0 {
		excludedList = strings.Join(prefs.Industries.Excluded, ", ")
	}
	fmt.Fprintf(&b, "<b>Industries</b>\nPreferred: %s\nExcluded: %s\nExcluded industries are %s.\n\n", esc(preferredList), esc(excludedList), industryRule)

	salaryRule := "lowered in the score"
	if prefs.Salary.Dealbreaker {
		salaryRule = "hidden"
	}
	salaryStr := "—"
	if prefs.Salary.Currency != "" {
		var parts []string
		if prefs.Salary.TargetMinimum > 0 {
			parts = append(parts, fmt.Sprintf("Target: %.0f %s/%s", prefs.Salary.TargetMinimum, prefs.Salary.Currency, prefs.Salary.Period))
		}
		if prefs.Salary.AbsoluteMinimum > 0 {
			parts = append(parts, fmt.Sprintf("Floor: %.0f %s/%s", prefs.Salary.AbsoluteMinimum, prefs.Salary.Currency, prefs.Salary.Period))
		}
		if len(parts) > 0 {
			salaryStr = strings.Join(parts, " | ")
		}
	}
	fmt.Fprintf(&b, "<b>Salary expectations</b>\n%s\nJobs below the floor are %s.\n\n", esc(salaryStr), salaryRule)

	// Personal notes
	notes := "—"
	if strings.TrimSpace(prefs.PersonalNotes) != "" {
		notes = esc(prefs.PersonalNotes)
	}
	fmt.Fprintf(&b, "<b>Personal preferences</b>\n%s", notes)

	return b.String()
}

func (a *App) startPreferenceEdit(c tele.Context, u *models.User, field models.ProfileEditField) error {
	ctx := context.Background()
	_ = a.Users.SetEditField(ctx, u.ID, field)

	hint := "Send the new value."
	placeholder := ""

	switch field {
	case models.EditPrefLanguages:
		hint = "Send a comma-separated list of languages (e.g., english, german, spanish)."
		placeholder = "english, german"
	case models.EditPrefRegion:
		hint = "Send your region/country."
		placeholder = "EU / Germany"
	case models.EditPrefTimezone:
		hint = "Send your timezone (e.g., UTC+2, CET, EST)."
		placeholder = "UTC+2"
	case models.EditPrefIndustriesLike:
		hint = "Send preferred industries as comma-separated list."
		placeholder = "fintech, media"
	case models.EditPrefIndustriesExclude:
		hint = "Send excluded industries as comma-separated list."
		placeholder = "adult, gambling, weapons"
	case models.EditPrefSalary:
		hint = "Send in format: currency, period, target_min, absolute_min\ne.g.: usd, monthly, 5000, 3500"
		placeholder = "usd, monthly, 5000, 3500"
	case models.EditPrefNotes:
		hint = "Send any personal preferences or notes."
		placeholder = "I prefer remote work"
	}

	return c.Send(
		fmt.Sprintf("%s\n%s\n/cancel to abort.", hint, ""),
		forceReply(placeholder),
	)
}

func (a *App) applyPreferenceField(ctx context.Context, userID uuid.UUID, field models.ProfileEditField, text string) error {
	// Load current preferences
	user, err := a.Users.GetByID(ctx, userID)
	if err != nil || user == nil {
		return fmt.Errorf("load user: %w", err)
	}

	var prefs digest.UserPreferences
	if len(user.Preferences) > 0 {
		if err := json.Unmarshal(user.Preferences, &prefs); err != nil {
			slog.Warn("unmarshal preferences", "user_id", userID, "err", err)
		}
	} else {
		prefs = digest.DefaultUserPreferences()
	}

	text = strings.TrimSpace(text)

	// Update the appropriate field
	switch field {
	case models.EditPrefLanguages:
		prefs.Languages.Spoken = digest.SkillsFromCSV(text)
	case models.EditPrefRegion:
		prefs.Location.Region = digest.ConfidentString{Value: text, Confidence: 1.0}
	case models.EditPrefTimezone:
		prefs.Location.Timezone = digest.ConfidentString{Value: text, Confidence: 1.0}
	case models.EditPrefIndustriesLike:
		prefs.Industries.Preferred = digest.SkillsFromCSV(text)
	case models.EditPrefIndustriesExclude:
		prefs.Industries.Excluded = splitCSVLower(text)
	case models.EditPrefSalary:
		if text != "" {
			parts := splitCSV(text)
			if len(parts) >= 2 {
				prefs.Salary.Currency = strings.ToLower(parts[0])
				prefs.Salary.Period = strings.ToLower(parts[1])
			}
			if len(parts) >= 3 {
				if target, err := strconv.ParseFloat(parts[2], 64); err == nil {
					prefs.Salary.TargetMinimum = target
				}
			}
			if len(parts) >= 4 {
				if floor, err := strconv.ParseFloat(parts[3], 64); err == nil {
					prefs.Salary.AbsoluteMinimum = floor
				}
			}
		}
	case models.EditPrefNotes:
		prefs.PersonalNotes = text
	}

	// Save preferences
	raw, err := json.Marshal(prefs)
	if err != nil {
		return fmt.Errorf("marshal preferences: %w", err)
	}
	return a.Users.SetPreferencesRaw(ctx, userID, raw)
}

func (a *App) togglePreferenceDealbreaker(ctx context.Context, u *models.User, category string) error {
	// Load current preferences
	var prefs digest.UserPreferences
	if len(u.Preferences) > 0 {
		if err := json.Unmarshal(u.Preferences, &prefs); err != nil {
			slog.Warn("unmarshal preferences", "user_id", u.ID, "err", err)
		}
	} else {
		prefs = digest.DefaultUserPreferences()
	}

	// Toggle the appropriate category
	switch strings.ToLower(category) {
	case "industries":
		prefs.Industries.Dealbreaker = !prefs.Industries.Dealbreaker
	case "salary":
		prefs.Salary.Dealbreaker = !prefs.Salary.Dealbreaker
	default:
		return nil
	}

	// Save preferences
	raw, err := json.Marshal(prefs)
	if err != nil {
		return fmt.Errorf("marshal preferences: %w", err)
	}
	return a.Users.SetPreferencesRaw(ctx, u.ID, raw)
}

func (a *App) sendHiddenCompanies(c tele.Context, u *models.User) error {
	if a.Hidden == nil {
		return c.EditOrSend(somethingWrong)
	}
	ctx := context.Background()
	list, err := a.Hidden.ListByUser(ctx, u.ID)
	if err != nil {
		return c.EditOrSend(somethingWrong)
	}
	var b strings.Builder
	b.WriteString("<b>Hidden companies</b>\n")
	if len(list) == 0 {
		b.WriteString("\nNone. Skip a job to hide that company.")
	} else {
		b.WriteString("\nUnhide to show their jobs again. Skipped jobs stay skipped.")
		for _, h := range list {
			fmt.Fprintf(&b, "\n• %s", esc(h.Label))
		}
	}
	m := &tele.ReplyMarkup{}
	var rows []tele.Row
	for _, h := range list {
		rows = append(rows, m.Row(m.Data("Unhide "+truncate(h.Label, 24), "pref_unhide", h.ID.String())))
	}
	rows = append(rows, m.Row(m.Data("« Back", "pref_menu")))
	m.Inline(rows...)
	return c.EditOrSend(b.String(), m)
}

func (a *App) handleUnhideCompany(c tele.Context, u *models.User, id uuid.UUID) error {
	if a.Hidden == nil {
		return c.EditOrSend(somethingWrong)
	}
	ctx := context.Background()
	if err := a.Hidden.Unhide(ctx, u.ID, id); err != nil {
		return c.EditOrSend(somethingWrong)
	}
	respondToast(c, "Unhidden")
	return a.sendHiddenCompanies(c, u)
}
