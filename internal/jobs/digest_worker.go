package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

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
	CVs       *db.CVsRepo
	Users     *db.UsersRepo
	Store     *storage.Store
	Bot       *tele.Bot
	OllamaURL string
	Model     string
}

func (w *DigestWorker) Timeout(*river.Job[DigestCVArgs]) time.Duration {
	return 10 * time.Minute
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
	if cv == nil {
		slog.Info("digest: cv missing, skipping", "cv_id", cvID)
		return nil
	}

	_ = w.CVs.SetStatus(ctx, cvID, models.CVStatusProcessing, nil)

	abs := w.Store.AbsolutePath(cv.StoragePath)
	text, err := digest.ExtractText(abs)
	if err != nil {
		msg := err.Error()
		_ = w.CVs.SetStatus(ctx, cv.ID, models.CVStatusFailed, &msg)
		w.notify(ctx, cv, false, "", msg, digest.ContactInfo{})
		return nil // permanent: bad/missing file
	}

	profile, raw, err := digest.GenerateProfile(text, w.Model, w.OllamaURL)
	if err != nil {
		msg := err.Error()
		last := job.Attempt >= job.MaxAttempts
		if last {
			_ = w.CVs.SetStatus(ctx, cv.ID, models.CVStatusFailed, &msg)
			w.notify(ctx, cv, false, "", msg, digest.ContactInfo{})
		}
		return err // retry while Ollama/network flakes
	}

	if err := w.CVs.SetContextAndText(ctx, cvID, raw, &text); err != nil {
		return err
	}

	w.notify(ctx, cv, true, digest.FormatProfile(profile), "", profile.Contact)
	return nil
}

func (w *DigestWorker) notify(ctx context.Context, cv *models.CV, ok bool, summary, errMsg string, contact digest.ContactInfo) {
	if w.Bot == nil {
		return
	}
	user, err := w.Users.GetByID(ctx, cv.UserID)
	if err != nil || user == nil {
		return
	}

	var text string
	if ok {
		text = fmt.Sprintf("✅ CV digest ready: %s\n\n%s", cv.Title, summary)
	} else {
		text = fmt.Sprintf("❌ CV digest failed: %s\n%s", cv.Title, errMsg)
	}

	_, _ = w.Bot.Send(&tele.User{ID: user.TelegramID}, text)

	if !ok || !contact.HasAny() {
		return
	}

	prompt := fmt.Sprintf(
		"This CV includes contact info:\n\n%s\nUpdate your user profile with these details?",
		digest.FormatContactInfo(contact),
	)
	m := &tele.ReplyMarkup{}
	sid := cv.ID.String()
	m.Inline(m.Row(
		m.Data("Yes, update profile", "contact_yes", sid),
		m.Data("No", "contact_no", sid),
	))
	_, _ = w.Bot.Send(&tele.User{ID: user.TelegramID}, prompt, m)
}
