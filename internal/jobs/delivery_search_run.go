package jobs

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"cv-extractor/internal/db"
	"cv-extractor/internal/match"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	tele "gopkg.in/telebot.v3"
)

const deliveryPollInterval = 5 * time.Second

func (w *DeliverWorker) deliverSearchRun(ctx context.Context, job *river.Job[DeliverArgs]) error {
	runID, err := uuid.Parse(job.Args.RunID)
	if err != nil {
		return fmt.Errorf("invalid run_id: %w", err)
	}
	run, err := w.Runs.GetByID(ctx, runID)
	if err != nil || run == nil {
		return err
	}
	user, err := w.Users.GetByID(ctx, run.UserID)
	if err != nil || user == nil {
		return err
	}
	if !ownerAllowed(user, w.AllowedUsername) {
		_, err := w.Runs.FinishDelivery(ctx, runID, true)
		return err
	}

	run, wait, err := w.Runs.PlanDelivery(ctx, runID, match.RegionFromPreferences(user.Preferences))
	if err != nil || run == nil {
		return err
	}
	if wait > 0 {
		return river.JobSnooze(min(wait, deliveryPollInterval))
	}
	if run.FinishedAt != nil {
		return w.reportSearchRun(ctx, run)
	}

	jobID, attempt := job.ID, job.Attempt
	if err := w.Runs.RecoverDeliveries(ctx, runID, jobID, attempt); err != nil {
		return err
	}
	deliveries, err := w.Runs.ListDeliveries(ctx, runID)
	if err != nil {
		return err
	}
	for _, d := range deliveries {
		if d.Status != db.DeliveryPending && d.Status != db.DeliveryFailed {
			continue
		}
		if err := w.sendSearchRunCard(ctx, run, user.TelegramID, job, d); err != nil {
			return err
		}
	}
	stats, err := w.Runs.DeliveryStats(ctx, runID)
	if err != nil {
		return err
	}
	if stats.Pending > 0 {
		return river.JobSnooze(deliveryPollInterval)
	}
	if stats.Failed > 0 && (job.MaxAttempts == 0 || attempt < job.MaxAttempts) {
		return fmt.Errorf("Telegram rejected %d search cards", stats.Failed)
	}
	run, err = w.Runs.FinishDelivery(ctx, runID, stats.Failed+stats.Ambiguous > 0)
	if err != nil || run == nil {
		return err
	}
	return w.reportSearchRunWithStats(ctx, run, stats)
}

func (w *DeliverWorker) sendSearchRunCard(ctx context.Context, run *db.SearchRun, chatID int64, job *river.Job[DeliverArgs], d db.SearchDelivery) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.Bot == nil {
		return errors.New("Telegram delivery client is required")
	}
	claimed, err := w.Runs.ClaimDelivery(ctx, run.ID, d.ClusterKey, job.ID, job.Attempt)
	if err != nil || !claimed {
		return err
	}

	outcome := db.DeliverySkipped
	var messageID, errorCode int
	if d.MatchID != nil {
		mv, err := w.Matches.GetByIDWithVacancy(ctx, *d.MatchID)
		if err != nil {
			// Intent was recorded, but Telegram was never called.
			if saved := w.recordSearchSend(ctx, run, d.ClusterKey, job, db.DeliveryFailed, 0, 0); saved != nil {
				return saved
			}
			return err
		}
		if mv != nil {
			if err := ctx.Err(); err != nil {
				return w.recordSearchSend(ctx, run, d.ClusterKey, job, db.DeliveryFailed, 0, 0)
			}
			text := formatVacancyCard(*mv, true, d.Extra)
			markup := vacancyCardKeyboard(*mv, -1, false)
			msg, sendErr := w.Bot.Send(&tele.User{ID: chatID}, text, markup, tele.ModeHTML)
			switch {
			case sendErr == nil && msg != nil && msg.ID > 0:
				outcome, messageID = db.DeliveryConfirmed, msg.ID
			default:
				outcome = db.DeliveryAmbiguous
				var retryAfter time.Duration
				errorCode, retryAfter = telegramAPIError(sendErr)
				// A server error can occur after Telegram accepted the send.
				if errorCode >= 400 && errorCode < 500 {
					outcome = db.DeliveryFailed
				}
				if retryAfter > 0 {
					retryAt := time.Now().Add(retryAfter)
					if retryAt.After(job.Args.retryAt) {
						job.Args.retryAt = retryAt
					}
				}
			}
		}
	}
	return w.recordSearchSend(ctx, run, d.ClusterKey, job, outcome, messageID, errorCode)
}

func (w *DeliverWorker) recordSearchSend(ctx context.Context, run *db.SearchRun, key string, job *river.Job[DeliverArgs], outcome string, messageID, errorCode int) error {
	// Once a send starts, preserve its outcome even if the job is cancelled.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return w.Runs.RecordDelivery(saveCtx, run, key, job.ID, job.Attempt, outcome, messageID, errorCode)
}

func telegramAPIError(err error) (code int, retryAfter time.Duration) {
	if err == nil {
		return 0, 0
	}
	var flood tele.FloodError
	if errors.As(err, &flood) {
		return 429, time.Duration(flood.RetryAfter) * time.Second
	}
	var group tele.GroupError
	if errors.As(err, &group) {
		return 400, 0
	}
	var apiError *tele.Error
	if errors.As(err, &apiError) {
		return apiError.Code, 0
	}
	// Telebot formats unknown API rejections as "telegram: description (NNN)".
	// Its transport and response-decoding errors have a different prefix.
	message := err.Error()
	if strings.HasPrefix(message, "telegram: ") && strings.HasSuffix(message, ")") {
		if start := strings.LastIndex(message, " ("); start >= 0 {
			status, err := strconv.Atoi(message[start+2 : len(message)-1])
			if err == nil && status >= 400 && status <= 599 {
				return status, 0
			}
		}
	}
	return 0, 0
}

func (w *DeliverWorker) reportSearchRun(ctx context.Context, run *db.SearchRun) error {
	stats, err := w.Runs.DeliveryStats(ctx, run.ID)
	if err != nil {
		return err
	}
	return w.reportSearchRunWithStats(ctx, run, stats)
}

func (w *DeliverWorker) reportSearchRunWithStats(ctx context.Context, run *db.SearchRun, stats db.SearchDeliveryStats) error {
	header := "Search complete."
	if run.Partial {
		header = "Search finished with partial results."
	}
	text := fmt.Sprintf("%s\nFetched: %d · New matches: %d\nSent: %d", header, run.Fetched, run.NewMatches, stats.Confirmed)
	if run.UnfinishedMatches > 0 {
		text += fmt.Sprintf("\nScoring unfinished: %d", run.UnfinishedMatches)
	}
	if run.SourceErrors > 0 {
		text += fmt.Sprintf("\nSource errors: %d", run.SourceErrors)
	}
	if stats.Failed+stats.Ambiguous > 0 {
		text += fmt.Sprintf("\nCheck /jobs for %d cards without confirmed delivery.", stats.Failed+stats.Ambiguous)
	}
	w.updateProgress(DeliverArgs{ProgressChatID: run.ProgressChatID, ProgressMessageID: run.ProgressMessageID}, text)
	if w.ShadowAfterDelivery != nil {
		return w.ShadowAfterDelivery(ctx, run.ID)
	}
	return nil
}
