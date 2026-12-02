package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"cv-extractor/internal/db"
	"cv-extractor/internal/digest"
	"cv-extractor/internal/forms"
	"cv-extractor/internal/match"
	"cv-extractor/internal/models"
	"cv-extractor/internal/providers"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	tele "gopkg.in/telebot.v3"
)

// PrepareAnswersOpts identifies the owner and the card to restore after the job.
type PrepareAnswersOpts struct {
	UserID    uuid.UUID
	ChatID    int64
	MessageID int
	Page      int
	FromSaved bool
}

type PrepareAnswersArgs struct {
	MatchID   string `json:"match_id"`
	UserID    string `json:"user_id,omitempty"`
	ChatID    int64  `json:"chat_id,omitempty"`
	MessageID int    `json:"message_id,omitempty"`
	Page      int    `json:"page"`
	FromSaved bool   `json:"from_saved,omitempty"`
	retryAt   time.Time
}

func (PrepareAnswersArgs) Kind() string { return "prepare_answers" }

type PrepareAnswersWorker struct {
	river.WorkerDefaults[PrepareAnswersArgs]
	Users           *db.UsersRepo
	CVs             *db.CVsRepo
	Vacancies       *db.VacanciesRepo
	Matches         *db.MatchesRepo
	FormFetch       providers.FormFetcher
	AI              *AIService
	Bot             *tele.Bot
	AllowedUsername string
}

func (w *PrepareAnswersWorker) Timeout(*river.Job[PrepareAnswersArgs]) time.Duration {
	return 2 * time.Minute
}

func (w *PrepareAnswersWorker) NextRetry(job *river.Job[PrepareAnswersArgs]) time.Time {
	return job.Args.retryAt
}

func (w *PrepareAnswersWorker) Work(ctx context.Context, job *river.Job[PrepareAnswersArgs]) error {
	ownerID, ownerErr := uuid.Parse(job.Args.UserID)
	matchID, matchErr := uuid.Parse(job.Args.MatchID)
	if ownerErr != nil || matchErr != nil || ownerID == uuid.Nil {
		return nil
	}
	mv, err := w.Matches.GetOwnedWithVacancy(ctx, ownerID, matchID)
	if err != nil || mv == nil || mv.Status == models.MatchStatusDismissed {
		return err
	}
	user, err := w.Users.GetByID(ctx, ownerID)
	if err != nil || user == nil {
		return err
	}
	if job.Args.ChatID != 0 && job.Args.ChatID != user.TelegramID || !ownerAllowed(user, w.AllowedUsername) {
		return nil
	}

	err = w.prepare(ctx, user, mv)
	permanent := permanentAIError(err)
	if err == nil || permanent || job.Attempt >= job.MaxAttempts || job.Attempt >= 3 {
		w.restoreVacancyCard(ctx, job.Args, ownerID)
		if err != nil {
			w.notifyPrepareFailed(user, job.Args, err)
			if (permanent || job.Attempt >= 3) && job.Attempt < job.MaxAttempts {
				return river.JobCancel(err)
			}
		}
	} else {
		job.Args.retryAt = aiRetryAt(err)
	}
	return err
}

const draftCacheVersion = 1

type draftCache struct {
	Version int                 `json:"version"`
	Key     string              `json:"key"`
	Answers []digest.FormAnswer `json:"answers"`
}

func optionalText(value *string, fallback string) string {
	if value != nil && strings.TrimSpace(*value) != "" {
		return *value
	}
	return fallback
}

func (w *PrepareAnswersWorker) prepare(ctx context.Context, user *models.User, mv *models.MatchWithVacancy) error {
	cv, err := w.CVs.GetByID(ctx, mv.CVID)
	if err != nil || cv == nil {
		return err
	}
	var profile digest.CVProfile
	if err := json.Unmarshal(cv.Context, &profile); err != nil {
		return fmt.Errorf("decode CV profile: %w", err)
	}
	var jobCtx digest.JobContext
	if len(mv.Vacancy.JobContext) > 0 {
		if err := json.Unmarshal(mv.Vacancy.JobContext, &jobCtx); err != nil {
			return fmt.Errorf("decode job context: %w", err)
		}
	}

	formJSON := mv.Vacancy.ApplicationForm
	if len(formJSON) == 0 {
		if w.FormFetch == nil || mv.Vacancy.Provider != "workable" {
			return w.notifyNoForm(user)
		}
		formJSON, err = w.FormFetch.FetchForm(ctx, mv.Vacancy.ExternalID)
		if errors.Is(err, providers.ErrFormNotFound) {
			return w.notifyNoForm(user)
		}
		if err != nil {
			return err
		}
	}
	fields, err := match.ParseWorkableForm(formJSON)
	if err != nil {
		return fmt.Errorf("decode Workable form: %w", err)
	}
	if len(mv.Vacancy.ApplicationForm) == 0 {
		if err := w.Vacancies.SetApplicationForm(ctx, mv.VacancyID, formJSON); err != nil {
			return err
		}
	}

	contact := match.FormContact{
		FirstName: user.FirstName,
		LastName:  user.LastName,
		Email:     optionalText(user.Email, profile.Contact.Email),
		Phone:     optionalText(user.Phone, profile.Contact.Phone),
		LinkedIn:  optionalText(user.LinkedInURL, profile.Contact.LinkedIn),
		GitHub:    optionalText(user.GitHubURL, profile.Contact.GitHub),
	}
	model := ""
	if w.AI != nil && w.AI.client != nil {
		model = w.AI.client.Model()
	}
	keyData, err := json.Marshal([]any{fields, cv.Context, mv.Vacancy.JobContext, contact, model})
	if err != nil {
		return err
	}
	key := fmt.Sprintf("%x", sha256.Sum256(keyData))
	var cached draftCache
	if json.Unmarshal(mv.FormAnswers, &cached) == nil && cached.Version == draftCacheVersion && cached.Key == key {
		return w.sendAnswers(user, mv, profile, jobCtx, cached.Answers, fields, false)
	}

	triaged := match.TriageFormFieldsWithContact(fields, contact)
	llmFields := make([]forms.Field, 0, len(triaged))
	answers := make([]digest.FormAnswer, 0, len(triaged))
	for _, t := range triaged {
		switch t.Kind {
		case match.TriageLLM:
			llmFields = append(llmFields, t.Field)
		case match.TriageDeterministic:
			answers = append(answers, digest.FormAnswer{
				FieldID: t.Field.ID, Answer: t.Deterministic, SelectedOptions: t.SelectedOptions,
				Kind: digest.AnswerKindAnswered,
			})
		case match.TriageManual:
			answers = append(answers, digest.FormAnswer{FieldID: t.Field.ID, Kind: digest.AnswerKindNeedsUserInput})
		}
	}
	if len(llmFields) > 0 {
		generated, err := w.AI.generateAnswers(ctx, mv.ID, profile, jobCtx, llmFields)
		if errors.Is(err, db.ErrLLMBudgetExhausted) {
			for _, f := range llmFields {
				answers = append(answers, digest.FormAnswer{FieldID: f.ID, Kind: digest.AnswerKindNeedsUserInput})
			}
			return w.sendAnswers(user, mv, profile, jobCtx, answers, fields, true)
		}
		if err != nil {
			return err
		}
		answers = append(answers, generated...)
	}
	encoded, err := json.Marshal(draftCache{Version: draftCacheVersion, Key: key, Answers: answers})
	if err != nil {
		return err
	}
	if err := w.Matches.SetFormAnswers(ctx, mv.ID, encoded); err != nil {
		return err
	}
	return w.sendAnswers(user, mv, profile, jobCtx, answers, fields, false)
}

func (w *PrepareAnswersWorker) sendAnswers(user *models.User, mv *models.MatchWithVacancy, profile digest.CVProfile, jobCtx digest.JobContext, answers []digest.FormAnswer, fields []forms.Field, partial bool) error {
	if w.Bot == nil {
		return nil
	}
	rendered := digest.RenderAnswers(answers, fields)
	if rendered == "" {
		rendered = "No answers to prepare."
	}
	if partial {
		rendered = "Daily OpenAI limit reached. Available answers are below.\n\n" + rendered
	}
	for _, msg := range splitTelegramHTML(rendered, 4096) {
		if _, err := w.Bot.Send(&tele.User{ID: user.TelegramID}, msg, tele.ModeHTML); err != nil {
			return err
		}
	}
	if cover := digest.GenerateCoverLetter(profile, jobCtx, mv.Vacancy); cover != "" {
		_, _ = w.Bot.Send(&tele.User{ID: user.TelegramID}, "<b>Cover letter</b>\n<pre>"+esc(cover)+"</pre>", tele.ModeHTML)
	}
	return nil
}

func (w *PrepareAnswersWorker) notifyNoForm(user *models.User) error {
	if w.Bot == nil {
		return nil
	}
	_, err := w.Bot.Send(&tele.User{ID: user.TelegramID}, "This vacancy has no available application form.", tele.ModeHTML)
	return err
}

func clusterExtra(ctx context.Context, cvs *db.CVsRepo, matches *db.MatchesRepo, mv models.MatchWithVacancy) int {
	if cvs == nil || matches == nil {
		return 0
	}
	cv, err := cvs.GetByID(ctx, mv.CVID)
	if err != nil || cv == nil {
		return 0
	}
	siblings, err := matches.ListClusterMatches(ctx, cv.UserID, []string{match.GroupKey(mv.Vacancy)}, match.BrowsableStatuses())
	if err != nil || len(siblings) == 0 {
		return 0
	}
	extra := len(siblings) - 1
	if extra < 0 {
		return 0
	}
	return extra
}

func (w *PrepareAnswersWorker) restoreVacancyCard(ctx context.Context, args PrepareAnswersArgs, ownerID uuid.UUID) {
	if w.Bot == nil || w.Matches == nil || args.ChatID == 0 || args.MessageID == 0 {
		return
	}
	msg := &tele.Message{
		ID:   args.MessageID,
		Chat: &tele.Chat{ID: args.ChatID},
	}
	matchID, err := uuid.Parse(args.MatchID)
	if err != nil {
		return
	}
	mv, err := w.Matches.GetOwnedWithVacancy(ctx, ownerID, matchID)
	if err != nil {
		slog.Error("restore vacancy card", "match_id", args.MatchID, "err", err)
		return
	}
	if mv == nil {
		if _, err := w.Bot.Edit(msg, "This job is no longer available.", tele.ModeHTML); err != nil {
			slog.Error("edit missing vacancy card", "match_id", args.MatchID, "err", err)
			return
		}
		_, _ = w.Bot.EditReplyMarkup(msg, nil)
		return
	}
	text := formatVacancyCard(*mv, args.Page < 0, clusterExtra(ctx, w.CVs, w.Matches, *mv))
	markup := vacancyCardKeyboard(*mv, args.Page, args.FromSaved)
	if _, err := w.Bot.Edit(msg, text, markup, tele.ModeHTML); err != nil {
		slog.Error("edit vacancy card", "match_id", args.MatchID, "err", err)
	}
}

func (w *PrepareAnswersWorker) notifyPrepareFailed(user *models.User, args PrepareAnswersArgs, failure error) {
	if w.Bot == nil {
		return
	}
	message := "Couldn't prepare answers. Try again."
	if errors.Is(failure, ErrAIUnavailable) {
		message = "Answers that need OpenAI are currently unavailable."
	}
	_, err := w.Bot.Send(&tele.User{ID: user.TelegramID}, message, tele.ModeHTML)
	if err != nil {
		slog.Error("notify prepare failed", "match_id", args.MatchID, "err", err)
	}
}
