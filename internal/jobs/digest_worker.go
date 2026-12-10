package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"time"

	"cv-extractor/internal/config"
	"cv-extractor/internal/db"
	"cv-extractor/internal/digest"
	"cv-extractor/internal/models"
	"cv-extractor/internal/storage"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	tele "gopkg.in/telebot.v3"
)

type DigestWorker struct {
	river.WorkerDefaults[DigestCVArgs]
	CVs             *db.CVsRepo
	Users           *db.UsersRepo
	Store           *storage.Store
	Bot             *tele.Bot
	AI              *AIService
	AllowedUsername string
}

func (w *DigestWorker) Timeout(*river.Job[DigestCVArgs]) time.Duration {
	return 10 * time.Minute
}

func (w *DigestWorker) NextRetry(job *river.Job[DigestCVArgs]) time.Time {
	return job.Args.retryAt
}

func (w *DigestWorker) Work(ctx context.Context, job *river.Job[DigestCVArgs]) error {
	cvID, err := uuid.Parse(job.Args.CVID)
	if err != nil {
		return fmt.Errorf("invalid cv_id: %w", err)
	}

	cv, err := w.CVs.GetByID(ctx, cvID)
	if err != nil {
		return err
	}
	if cv == nil || cv.Status == models.CVStatusReady {
		return nil
	}
	if config.NormalizeTelegramUsername(w.AllowedUsername) != "" {
		owner, err := w.Users.GetByID(ctx, cv.UserID)
		if err != nil {
			return err
		}
		if !ownerAllowed(owner, w.AllowedUsername) {
			return nil
		}
	}

	if err := w.CVs.SetStatus(ctx, cvID, models.CVStatusProcessing, nil); err != nil {
		return err
	}

	abs := w.Store.AbsolutePath(cv.StoragePath)
	text, err := digest.ExtractText(abs)
	if err != nil || strings.TrimSpace(text) == "" {
		msg := "Could not extract text from the CV PDF."
		if err := w.CVs.SetStatus(ctx, cv.ID, models.CVStatusFailed, &msg); err != nil {
			return err
		}
		w.notify(ctx, cv, false, "", msg, digest.ContactInfo{}, []string{})
		return nil // permanent: bad/missing file
	}

	profile, err := w.AI.GenerateProfile(ctx, text)
	if err != nil {
		permanent := permanentAIError(err) || job.Attempt >= 3
		if permanent || job.Attempt >= job.MaxAttempts {
			msg := err.Error()
			notifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if statusErr := w.CVs.SetStatus(notifyCtx, cvID, models.CVStatusFailed, &msg); statusErr != nil {
				return statusErr
			}
			w.notify(notifyCtx, cv, false, "", msg, digest.ContactInfo{}, nil)
			if permanent && job.Attempt < job.MaxAttempts {
				return river.JobCancel(err)
			}
		} else {
			job.Args.retryAt = aiRetryAt(err)
		}
		return err
	}
	raw, err := json.Marshal(profile)
	if err != nil {
		return fmt.Errorf("encode CV profile: %w", err)
	}

	if err := w.CVs.SetContextAndText(ctx, cvID, raw, &text); err != nil {
		return err
	}

	// Merge extracted preferences with existing user preferences
	user, _ := w.Users.GetByID(ctx, cv.UserID)
	var existing digest.UserPreferences
	if user != nil && len(user.Preferences) > 0 {
		_ = json.Unmarshal(user.Preferences, &existing)
	} else {
		existing = digest.DefaultUserPreferences()
	}
	merged := digest.MergeExtractedPreferences(existing, profile.Preferences)
	if prefsRaw, err := json.Marshal(merged); err == nil {
		_ = w.Users.SetPreferencesRaw(ctx, cv.UserID, prefsRaw)
	}
	missing := digest.MissingPreferenceFields(merged)

	role := strings.TrimSpace(profile.Candidate.PrimaryRole.Value)
	w.notify(ctx, cv, true, role, "", profile.Contact, missing)
	return nil
}

func (w *DigestWorker) notify(ctx context.Context, cv *models.CV, ok bool, role, errMsg string, contact digest.ContactInfo, missingPrefs []string) {
	if w.Bot == nil {
		return
	}
	user, err := w.Users.GetByID(ctx, cv.UserID)
	if err != nil || user == nil {
		return
	}

	// Reload in case message_id was set after job started.
	if fresh, err := w.CVs.GetByID(ctx, cv.ID); err == nil && fresh != nil {
		cv = fresh
	}

	title := html.EscapeString(cv.Title)
	headline := role
	if strings.TrimSpace(headline) == "" {
		headline = cv.Title
	}
	headline = html.EscapeString(strings.TrimSpace(headline))

	var text string
	if ok {
		text = fmt.Sprintf("✅ Digested: <b>%s</b>", headline)
	} else {
		text = fmt.Sprintf("❌ Digest failed: <b>%s</b>\n%s", title, html.EscapeString(errMsg))
	}

	// Append missing preferences notification if any
	if ok && len(missingPrefs) > 0 {
		text += "\n\nℹ️ Couldn't detect from your CV: " + strings.Join(missingPrefs, ", ") + ".\nSet them anytime in ⚙️ Preferences."
	}

	m := &tele.ReplyMarkup{}
	sid := cv.ID.String()
	rows := []tele.Row{
		m.Row(m.Data("View summary", "cv_ctx", sid)),
		m.Row(m.Data("Edit context", "cv_efields", sid)),
	}
	if ok {
		rows = append(rows, m.Row(m.Data("⚙️ Set preferences", "pref_menu")))
	}
	if ok && contact.HasAny() {
		rows = append(rows, m.Row(m.Data("Update profile from CV?", "contact_yes", sid)))
	}
	m.Inline(rows...)

	to := &tele.User{ID: user.TelegramID}
	sent, err := w.Bot.Send(to, text, m, tele.ModeHTML)
	if err != nil {
		if cv.TelegramMessageID == nil || *cv.TelegramMessageID == 0 {
			slog.Warn("digest: status send failed", "err", err, "cv_id", cv.ID)
			return
		}
		editable := &tele.Message{
			ID:   *cv.TelegramMessageID,
			Chat: &tele.Chat{ID: user.TelegramID},
		}
		if _, editErr := w.Bot.Edit(editable, text, m, tele.ModeHTML); editErr != nil {
			slog.Warn("digest: status send and edit failed", "err", err, "edit_err", editErr, "cv_id", cv.ID)
		}
		return
	}
	if cv.TelegramMessageID != nil && *cv.TelegramMessageID != 0 {
		_ = w.Bot.Delete(&tele.Message{
			ID:   *cv.TelegramMessageID,
			Chat: &tele.Chat{ID: user.TelegramID},
		})
	}
	if sent != nil {
		_ = w.CVs.SetTelegramMessageID(ctx, cv.ID, sent.ID)
	}
}
