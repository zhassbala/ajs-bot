package bot

import (
	"fmt"

	"cv-extractor/internal/models"

	tele "gopkg.in/telebot.v3"
)

func (a *App) handleProfile(c tele.Context) error {
	u, err := a.requireUser(c)
	if err != nil || u == nil {
		return err
	}
	if u.OnboardingStep != models.OnboardingDone {
		return c.Send("Finish onboarding first (/start).")
	}
	return c.Send(formatProfile(u), profileKeyboard())
}

func formatProfile(u *models.User) string {
	email := "—"
	if u.Email != nil && *u.Email != "" {
		email = *u.Email
	}
	phone := "—"
	if u.Phone != nil && *u.Phone != "" {
		phone = *u.Phone
	}
	li := "—"
	if u.LinkedInURL != nil && *u.LinkedInURL != "" {
		li = *u.LinkedInURL
	}
	gh := "—"
	if u.GitHubURL != nil && *u.GitHubURL != "" {
		gh = *u.GitHubURL
	}
	return fmt.Sprintf(
		"👤 %s\n\nEmail: %s\nPhone: %s\nLinkedIn: %s\nGitHub: %s",
		u.DisplayName(), email, phone, li, gh,
	)
}

func profileKeyboard() *tele.ReplyMarkup {
	m := &tele.ReplyMarkup{}
	m.Inline(
		m.Row(m.Data("Set email", "prof_email")),
		m.Row(m.Data("Set phone", "prof_phone")),
		m.Row(m.Data("Set LinkedIn", "prof_linkedin")),
		m.Row(m.Data("Set GitHub", "prof_github")),
	)
	return m
}
