package bot

import (
	"context"
	"fmt"
	"strings"

	"cv-extractor/internal/models"

	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"
)

func (a *App) handleCallback(c tele.Context) error {
	if cb := c.Callback(); cb != nil && a.seenCallbackID(cb.ID) {
		_ = c.Respond()
		return nil
	}

	u, err := a.requireUser(c)
	if err != nil || u == nil {
		return err
	}
	ctx := context.Background()
	unique, payload := parseCallback(c.Callback().Data)

	switch unique {
	case "prof_email":
		respondToast(c, "Email")
		_ = a.Users.SetEditField(ctx, u.ID, models.EditEmail)
		return c.Send("Send your email (or /cancel).", forceReply("email@example.com"))
	case "prof_phone":
		respondToast(c, "Phone")
		_ = a.Users.SetEditField(ctx, u.ID, models.EditPhone)
		return c.Send("Send your phone number (or /cancel).", forceReply("+1 555 0100"))
	case "prof_linkedin":
		respondToast(c, "LinkedIn")
		_ = a.Users.SetEditField(ctx, u.ID, models.EditLinkedIn)
		return c.Send("Send your LinkedIn URL (or /cancel).", forceReply("linkedin.com/in/…"))
	case "prof_github":
		respondToast(c, "GitHub")
		_ = a.Users.SetEditField(ctx, u.ID, models.EditGitHub)
		return c.Send("Send your GitHub URL (or /cancel).", forceReply("github.com/…"))
	case "prof_menu":
		respondToast(c, "Profile")
		return c.EditOrSend(formatProfile(u), profileKeyboard())
	case "pref_menu":
		respondToast(c, "Preferences")
		return a.sendPreferencesMenu(c, u)
	case "pref_languages":
		respondToast(c, "Languages")
		return a.startPreferenceEdit(c, u, models.EditPrefLanguages)
	case "pref_region":
		respondToast(c, "Region")
		return a.startPreferenceEdit(c, u, models.EditPrefRegion)
	case "pref_timezone":
		respondToast(c, "Timezone")
		return a.startPreferenceEdit(c, u, models.EditPrefTimezone)
	case "pref_industries_preferred":
		respondToast(c, "Preferred industries")
		return a.startPreferenceEdit(c, u, models.EditPrefIndustriesLike)
	case "pref_industries_excluded":
		respondToast(c, "Excluded industries")
		return a.startPreferenceEdit(c, u, models.EditPrefIndustriesExclude)
	case "pref_salary":
		respondToast(c, "Salary")
		return a.startPreferenceEdit(c, u, models.EditPrefSalary)
	case "pref_notes":
		respondToast(c, "Personal preferences")
		return a.startPreferenceEdit(c, u, models.EditPrefNotes)
	case "pref_hidden":
		respondToast(c, "Hidden companies")
		return a.sendHiddenCompanies(c, u)
	case "pref_unhide":
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.EditOrSend("Invalid company.")
		}
		return a.handleUnhideCompany(c, u, id)
	case "pref_toggle":
		respondToast(c, "Updated")
		if err := a.togglePreferenceDealbreaker(ctx, u, payload); err != nil {
			return c.EditOrSend(somethingWrong)
		}
		u2, _ := a.Users.GetByID(ctx, u.ID)
		if u2 == nil {
			return c.EditOrSend(somethingWrong)
		}
		return a.sendPreferencesMenu(c, u2)
	case "contact_yes":
		respondToast(c, "Updated")
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.EditOrSend("Invalid CV.")
		}
		return a.applyContactFromCV(c, u, id)
	case "contact_no":
		respondToast(c, "OK")
		return c.EditOrSend("Got it — profile left unchanged.")
	case "cv_add":
		respondToast(c, "Add CV")
		_ = a.Users.SetEditField(ctx, u.ID, models.EditAwaitCV)
		return c.Send("Send your CV as a PDF (or /cancel).", forceReply("CV.pdf"))
	case "cv_list":
		respondToast(c, "CVs")
		return a.sendCVList(c, u, true)
	case "cv_retry":
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.EditOrSend("Invalid CV.")
		}
		return a.retryDigest(c, u, id)
	case "cv_menu":
		respondToast(c, "CV")
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.EditOrSend("Invalid CV.")
		}
		return a.sendCVMenu(c, u, id)
	case "cv_ctx":
		respondToast(c, "Context")
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.EditOrSend("Invalid CV.")
		}
		return a.sendCVContext(c, u, id)
	case "cv_dl":
		respondToast(c, "Downloading")
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.Send("Invalid CV.")
		}
		return a.sendCVFile(c, u, id)
	case "cv_del":
		respondToast(c, "Confirm?")
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.EditOrSend("Invalid CV.")
		}
		return a.sendDeleteConfirm(c, u, id)
	case "cv_del_confirm":
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.EditOrSend("Invalid CV.")
		}
		return a.deleteCV(c, u, id)
	case "cv_del_cancel":
		respondToast(c, "Cancelled")
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.EditOrSend("Invalid CV.")
		}
		return a.sendCVMenu(c, u, id)
	case "cv_efields":
		respondToast(c, "Edit")
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.EditOrSend("Invalid CV.")
		}
		return a.sendEditFields(c, u, id)
	case "cv_skills":
		respondToast(c, "Skills")
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.EditOrSend("Invalid CV.")
		}
		return a.sendSkillEditFields(c, u, id)
	case "cv_active":
		respondToast(c, "Updated")
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.EditOrSend("Invalid CV.")
		}
		return a.toggleCVActive(c, u, id)
	case "cv_title":
		respondToast(c, "Title")
		id, err := uuid.Parse(payload)
		if err != nil {
			return c.Send("Invalid CV.")
		}
		return a.startContextEdit(c, u, id, models.ContextEditTitle)
	case "cv_edit":
		respondToast(c, "Edit")
		parts := strings.SplitN(payload, "|", 2)
		if len(parts) != 2 {
			return c.Send("Invalid edit.")
		}
		id, err := uuid.Parse(parts[0])
		if err != nil {
			return c.Send("Invalid CV.")
		}
		return a.startContextEdit(c, u, id, models.ContextEditField(parts[1]))
	case "jobs_page":
		page := 0
		fmt.Sscanf(payload, "%d", &page)
		return a.sendJobsList(c, u, page, true)
	case "saved_page":
		page := 0
		fmt.Sscanf(payload, "%d", &page)
		return a.sendSavedList(c, u, page, true)
	case "job_menu":
		id, page, fromSaved, err := parseMatchPagePayload(payload)
		if err != nil {
			return c.EditOrSend("Invalid job.")
		}
		return a.sendJobMenu(c, u, id, page, fromSaved)
	case "job_save":
		id, page, fromSaved, err := parseMatchPagePayload(payload)
		if err != nil {
			return c.EditOrSend("Invalid job.")
		}
		return a.handleJobSave(c, u, id, page, fromSaved)
	case "job_skip":
		id, page, fromSaved, err := parseMatchPagePayload(payload)
		if err != nil {
			return c.EditOrSend("Invalid job.")
		}
		return a.handleJobSkip(c, u, id, page, fromSaved)
	case "job_hide":
		id, page, fromSaved, err := parseMatchPagePayload(payload)
		if err != nil {
			return c.EditOrSend("Invalid job.")
		}
		return a.handleJobHide(c, u, id, page, fromSaved)
	case "job_hide_done":
		_, page, fromSaved, err := parseMatchPagePayload(payload)
		if err != nil {
			return c.EditOrSend("Invalid job.")
		}
		return a.handleHideDone(c, u, page, fromSaved)
	case "job_answers":
		id, page, fromSaved, err := parseMatchPagePayload(payload)
		if err != nil {
			return c.EditOrSend("Invalid job.")
		}
		return a.handleJobAnswers(c, u, id, page, fromSaved)
	}
	_ = c.Respond()
	return nil
}
