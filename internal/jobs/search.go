package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"cv-extractor/internal/db"
	"cv-extractor/internal/digest"
	"cv-extractor/internal/match"
	"cv-extractor/internal/models"
	"cv-extractor/internal/providers"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	tele "gopkg.in/telebot.v3"
)

const (
	defaultManualDayRange   = 30
	defaultPeriodicDayRange = 7
)

// SearchJobsArgs is the River payload for the per-user search job.
type SearchJobsArgs struct {
	UserID            string   `json:"user_id"`
	CVID              string   `json:"cv_id,omitempty"`
	DayRange          int      `json:"day_range,omitempty"`
	Workplaces        []string `json:"workplaces,omitempty"`
	ProgressChatID    int64    `json:"progress_chat_id,omitempty"`
	ProgressMessageID int      `json:"progress_message_id,omitempty"`
}

func (SearchJobsArgs) Kind() string { return "search_jobs" }

// SearchWorker runs the automated search for a single user.
type SearchWorker struct {
	river.WorkerDefaults[SearchJobsArgs]
	CVs       *db.CVsRepo
	Vacancies *db.VacanciesRepo
	Matches   *db.MatchesRepo
	Hidden    *db.HiddenCompaniesRepo
	Providers []providers.Provider
	Enqueuer  JobEnqueuer
	Bot       *tele.Bot
}

func (w *SearchWorker) Timeout(*river.Job[SearchJobsArgs]) time.Duration {
	return 15 * time.Minute
}

func (w *SearchWorker) Work(ctx context.Context, job *river.Job[SearchJobsArgs]) error {
	userID, err := uuid.Parse(job.Args.UserID)
	if err != nil {
		return fmt.Errorf("invalid user_id: %w", err)
	}

	dayRange := job.Args.DayRange
	if dayRange <= 0 {
		dayRange = defaultManualDayRange
	}
	workplaces := job.Args.Workplaces
	if len(workplaces) == 0 {
		workplaces = []string{"remote"}
	}

	cvs, err := w.CVs.ListActiveReadyByUser(ctx, userID)
	if err != nil {
		w.updateProgress(job.Args, "Search failed while loading active CVs.")
		return fmt.Errorf("list active cvs: %w", err)
	}
	if len(cvs) == 0 {
		slog.Info("search: no active ready cvs", "user_id", userID)
		w.updateProgress(job.Args, "Search stopped: no active ready CVs.")
		return nil
	}

	if job.Args.CVID != "" {
		cvID, err := uuid.Parse(job.Args.CVID)
		if err != nil {
			return fmt.Errorf("invalid cv_id: %w", err)
		}
		var filtered []models.CV
		for _, c := range cvs {
			if c.ID == cvID {
				filtered = append(filtered, c)
				break
			}
		}
		cvs = filtered
	}
	if len(cvs) == 0 {
		return nil
	}

	queries := dedupeQueries(cvs)
	if len(queries) == 0 {
		slog.Info("search: no queries", "user_id", userID)
		w.updateProgress(job.Args, "Search stopped: active CVs have no search queries.")
		return nil
	}

	hidden := map[string]struct{}{}
	if w.Hidden != nil {
		var err error
		hidden, err = w.Hidden.KeysByUser(ctx, userID)
		if err != nil {
			w.updateProgress(job.Args, "Search failed while loading hidden companies. It will retry automatically.")
			return err
		}
	}

	sourceCalls := len(queries) * len(w.Providers)
	fetched := 0
	newMatches := 0
	sourceErrors := 0
	completedCalls := 0
	w.updateProgress(job.Args, fmt.Sprintf(
		"Searching %d queries across %d source(s)…", len(queries), len(w.Providers),
	))

	for _, q := range queries {
		for _, p := range w.Providers {
			raw, err := p.Search(ctx, providers.SearchQuery{
				Query:      q,
				DayRange:   dayRange,
				Workplaces: workplaces,
			})
			completedCalls++
			if err != nil {
				sourceErrors++
				slog.Error("search provider failed", "provider", p.Name(), "query", q, "err", err)
				w.updateSearchProgress(job.Args, completedCalls, sourceCalls, fetched, newMatches, sourceErrors)
				continue
			}
			fetched += len(raw)
			created, err := w.ingest(ctx, userID, cvs, p.Name(), raw, hidden)
			if err != nil {
				w.updateProgress(job.Args, "Search failed while saving vacancies. It will retry automatically.")
				return err
			}
			newMatches += created
			w.updateSearchProgress(job.Args, completedCalls, sourceCalls, fetched, newMatches, sourceErrors)
		}
	}

	if sourceCalls > 0 && sourceErrors == sourceCalls {
		w.updateProgress(job.Args, "Search sources are currently unavailable. Retrying automatically…")
		return fmt.Errorf("all %d provider searches failed", sourceCalls)
	}

	w.updateProgress(job.Args, fmt.Sprintf(
		"Search complete: fetched %d results, queued %d new matches. Scoring…", fetched, newMatches,
	))
	if err := w.Enqueuer.EnqueueDeliverDigest(ctx, userID, &DeliverArgs{
		ProgressChatID:    job.Args.ProgressChatID,
		ProgressMessageID: job.Args.ProgressMessageID,
		Fetched:           fetched,
		NewMatches:        newMatches,
		SourceErrors:      sourceErrors,
	}); err != nil {
		w.updateProgress(job.Args, "Search finished, but delivery could not be queued. Retrying automatically…")
		return fmt.Errorf("enqueue deliver digest: %w", err)
	}
	return nil
}

func (w *SearchWorker) ingest(ctx context.Context, userID uuid.UUID, cvs []models.CV, providerName string, raw []providers.RawVacancy, hidden map[string]struct{}) (int, error) {
	if len(raw) == 0 {
		return 0, nil
	}

	_, err := w.Vacancies.UpsertBatch(ctx, providerName, raw)
	if err != nil {
		return 0, fmt.Errorf("upsert vacancies: %w", err)
	}

	externalIDs := make([]string, 0, len(raw))
	for _, rv := range raw {
		externalIDs = append(externalIDs, rv.ExternalID)
	}
	idMap, err := w.Vacancies.ListByProviderExternalIDs(ctx, providerName, externalIDs)
	if err != nil {
		return 0, fmt.Errorf("map vacancy ids: %w", err)
	}

	cvProfiles := make(map[uuid.UUID]digest.CVProfile)
	for _, cv := range cvs {
		if len(cv.Context) == 0 {
			continue
		}
		var p digest.CVProfile
		if err := json.Unmarshal(cv.Context, &p); err != nil {
			slog.Warn("search: corrupt cv context", "cv_id", cv.ID, "err", err)
			continue
		}
		cvProfiles[cv.ID] = p
	}

	toExtract := make(map[uuid.UUID]struct{})
	createdMatches := 0
	for _, rv := range raw {
		vacID, ok := idMap[rv.ExternalID]
		if !ok {
			continue
		}
		if rv.Company != nil {
			if _, skip := hidden[providers.CompanyKey(*rv.Company)]; skip {
				continue
			}
		}
		for _, cv := range cvs {
			profile, ok := cvProfiles[cv.ID]
			if !ok {
				continue
			}
			if !match.RawVacancyFilter(profile, rv) {
				continue
			}
			created, err := w.Matches.CreateBatch(ctx, cv.ID, []uuid.UUID{vacID})
			if err != nil {
				return 0, fmt.Errorf("create match: %w", err)
			}
			if created > 0 {
				createdMatches += int(created)
				toExtract[vacID] = struct{}{}
			}
		}
	}

	if len(toExtract) > 0 {
		ids := make([]uuid.UUID, 0, len(toExtract))
		for id := range toExtract {
			ids = append(ids, id)
		}
		if err := w.Enqueuer.EnqueueExtractVacancyBatch(ctx, ids); err != nil {
			return 0, fmt.Errorf("enqueue extract vacancies: %w", err)
		}
	}
	return createdMatches, nil
}

func (w *SearchWorker) updateSearchProgress(args SearchJobsArgs, completed, total, fetched, queued, failures int) {
	text := fmt.Sprintf(
		"Searching… %d/%d source queries\nFetched: %d · New matches: %d",
		completed, total, fetched, queued,
	)
	if failures > 0 {
		text += fmt.Sprintf("\nSource errors: %d (continuing)", failures)
	}
	w.updateProgress(args, text)
}

func (w *SearchWorker) updateProgress(args SearchJobsArgs, text string) {
	if w.Bot == nil || args.ProgressChatID == 0 || args.ProgressMessageID == 0 {
		return
	}
	msg := &tele.Message{
		ID:   args.ProgressMessageID,
		Chat: &tele.Chat{ID: args.ProgressChatID},
	}
	_, _ = w.Bot.Edit(msg, text)
}

func dedupeQueries(cvs []models.CV) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, cv := range cvs {
		if len(cv.Context) == 0 {
			continue
		}
		var p digest.CVProfile
		if err := json.Unmarshal(cv.Context, &p); err != nil {
			continue
		}
		for _, q := range p.Search.Queries {
			q = cleanQuery(q)
			if q == "" {
				continue
			}
			if _, ok := seen[q]; ok {
				continue
			}
			seen[q] = struct{}{}
			out = append(out, q)
		}
	}
	return out
}

func cleanQuery(q string) string {
	q = strings.TrimSpace(q)
	return strings.Join(strings.Fields(q), " ")
}
