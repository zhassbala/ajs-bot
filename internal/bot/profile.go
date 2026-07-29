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
		return c.Send("Finish onboarding first — tap /start.")
	}
	return c.Send(formatProfile(u), profileKeyboard())
}

func formatProfile(u *models.User) string {
	email := "—"
	if u.Email != nil && *u.Email != "" {
		email = esc(*u.Email)
	}
	phone := "—"
	if u.Phone != nil && *u.Phone != "" {
		phone = esc(*u.Phone)
	}
	li := "—"
	if u.LinkedInURL != nil && *u.LinkedInURL != "" {
		li = esc(*u.LinkedInURL)
	}
	gh := "—"
	if u.GitHubURL != nil && *u.GitHubURL != "" {
		gh = esc(*u.GitHubURL)
	}
	return fmt.Sprintf(
		"<b>👤 %s</b>\n\nEmail: %s\nPhone: %s\nLinkedIn: %s\nGitHub: %s",
		esc(u.DisplayName()), email, phone, li, gh,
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
