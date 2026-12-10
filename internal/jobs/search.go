package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"cv-extractor/internal/config"
	"cv-extractor/internal/db"
	"cv-extractor/internal/digest"
	"cv-extractor/internal/match"
	"cv-extractor/internal/providers"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

const (
	defaultManualDayRange   = 30
	defaultPeriodicDayRange = 7
)

// SearchJobsArgs is the River payload for the per-user search job.
type SearchJobsArgs struct {
	RunID             string   `json:"run_id,omitempty"`
	UserID            string   `json:"user_id"`
	CVID              string   `json:"cv_id,omitempty"`
	DayRange          int      `json:"day_range,omitempty"`
	Workplaces        []string `json:"workplaces,omitempty"`
	ProgressChatID    int64    `json:"progress_chat_id,omitempty"`
	ProgressMessageID int      `json:"progress_message_id,omitempty"`
}

func (SearchJobsArgs) Kind() string { return "search_jobs" }

type runScoringEnqueuer interface {
	EnqueueRunScoring(context.Context, pgx.Tx, uuid.UUID, uuid.UUID) error
}

// SearchWorker fetches source queries and checkpoints each successful import.
type SearchWorker struct {
	river.WorkerDefaults[SearchJobsArgs]
	CVs             *db.CVsRepo
	Vacancies       *db.VacanciesRepo
	Hidden          *db.HiddenCompaniesRepo
	Runs            *db.SearchRunsRepo
	Providers       []providers.Provider
	Enqueuer        runScoringEnqueuer
	CaptureShadow   bool
	Users           *db.UsersRepo
	AllowedUsername string
}

func (w *SearchWorker) Timeout(*river.Job[SearchJobsArgs]) time.Duration {
	return 15 * time.Minute
}

func (w *SearchWorker) Work(ctx context.Context, job *river.Job[SearchJobsArgs]) error {
	// Jobs already in River before SearchRun was introduced carry no run ID.
	if job.Args.RunID == "" {
		return nil
	}
	runID, err := uuid.Parse(job.Args.RunID)
	if err != nil {
		return fmt.Errorf("invalid run_id: %w", err)
	}
	run, err := w.Runs.GetByID(ctx, runID)
	if err != nil || run == nil {
		return err
	}
	if config.NormalizeTelegramUsername(w.AllowedUsername) != "" {
		owner, err := w.Users.GetByID(ctx, run.UserID)
		if err != nil {
			return err
		}
		if !ownerAllowed(owner, w.AllowedUsername) {
			return nil
		}
	}

	if run.ReadyAt != nil || run.PlannedAt != nil || run.FinishedAt != nil || !time.Now().Before(run.DeadlineAt) {
		return nil
	}
	searchCtx, cancel := context.WithDeadline(ctx, run.DeadlineAt)
	defer cancel()
	err = w.search(searchCtx, run, job.Args)
	if ctx.Err() == nil && searchCtx.Err() == context.DeadlineExceeded {
		return nil // The delivery job will enter partial delivery at the run deadline.
	}
	return err
}

type searchProfile struct {
	cvID    uuid.UUID
	profile digest.CVProfile
}

func (w *SearchWorker) search(ctx context.Context, run *db.SearchRun, args SearchJobsArgs) error {
	dayRange := args.DayRange
	if dayRange <= 0 {
		dayRange = defaultManualDayRange
	}
	workplaces := args.Workplaces
	if len(workplaces) == 0 {
		workplaces = []string{"remote"}
	}

	selectedCV := uuid.Nil
	if args.CVID != "" {
		var err error
		selectedCV, err = uuid.Parse(args.CVID)
		if err != nil {
			return fmt.Errorf("invalid cv_id: %w", err)
		}
	}

	cvs, err := w.CVs.ListActiveReadyByUser(ctx, run.UserID)
	if err != nil {
		return fmt.Errorf("list active CVs: %w", err)
	}
	var profiles []searchProfile
	for _, cv := range cvs {
		if selectedCV != uuid.Nil && cv.ID != selectedCV {
			continue
		}
		var profile digest.CVProfile
		if err := json.Unmarshal(cv.Context, &profile); err != nil {
			slog.Warn("search: invalid CV context", "cv_id", cv.ID)
			continue
		}
		profiles = append(profiles, searchProfile{cvID: cv.ID, profile: profile})
	}
	queries := dedupeQueries(profiles)
	if len(queries) == 0 {
		return w.Runs.MarkReady(ctx, run.ID)
	}

	var hidden map[string]struct{}
	if w.Hidden != nil {
		hidden, err = w.Hidden.KeysByUser(ctx, run.UserID)
		if err != nil {
			return fmt.Errorf("list hidden companies: %w", err)
		}
	}

	for _, query := range queries {
		hash := sha256.Sum256([]byte(query))
		queryKey := hex.EncodeToString(hash[:])
		for _, provider := range w.Providers {
			if err := ctx.Err(); err != nil {
				return err
			}
			source := providers.NormalizeSource(provider.Name())
			recorded, err := w.Runs.CallRecorded(ctx, run.ID, source, queryKey)
			if err != nil {
				return err
			}
			if recorded {
				continue
			}
			raw, searchErr := provider.Search(ctx, providers.SearchQuery{
				Query: query, DayRange: dayRange, Workplaces: workplaces,
			})
			if err := ctx.Err(); err != nil {
				return err
			}
			if searchErr != nil {
				slog.Warn("search source failed", "run_id", run.ID, "source", source)
			}
			err = w.Runs.RecordCall(ctx, run.ID, source, queryKey, func(tx pgx.Tx) (db.SearchCall, error) {
				call, err := w.ingest(ctx, tx, run.ID, source, raw, profiles, hidden)
				call.Failed = searchErr != nil
				return call, err
			})
			if err != nil {
				return fmt.Errorf("import source results: %w", err)
			}
		}
	}
	return w.Runs.MarkReady(ctx, run.ID)
}

func (w *SearchWorker) ingest(ctx context.Context, tx pgx.Tx, runID uuid.UUID, source string, raw []providers.RawVacancy, profiles []searchProfile, hidden map[string]struct{}) (db.SearchCall, error) {
	imported, err := w.Vacancies.ImportBatchTx(ctx, tx, source, raw)
	if err != nil {
		return db.SearchCall{}, err
	}
	call := db.SearchCall{Fetched: len(raw), NewVacancies: imported.New, UpdatedVacancies: imported.Updated}
	ids := make([]uuid.UUID, 0, len(imported.IDs))
	for _, id := range imported.IDs {
		ids = append(ids, id)
	}
	if err := w.Runs.TrackVacancies(ctx, tx, runID, source, ids); err != nil {
		return db.SearchCall{}, err
	}

	var scoring []uuid.UUID
	queued := make(map[uuid.UUID]struct{})
	for _, rv := range raw {
		id, ok := imported.IDs[strings.TrimSpace(rv.ExternalID)]
		if !ok {
			continue
		}
		if rv.Company != nil {
			if _, skip := hidden[providers.CompanyKey(*rv.Company)]; skip {
				slog.Info("vacancy skipped before scoring", "run_id", runID, "vacancy_id", id, "reason", "hidden_company")
				continue
			}
		}
		for _, cv := range profiles {
			minimum := cv.profile.Search.MinimumMatchScore
			if minimum <= 0 {
				minimum = 60
			}
			minimum = min(minimum, 100)
			if reason := match.VacancyPrefilterReason(cv.profile, rv); reason != "" {
				slog.Info("vacancy skipped before scoring", "run_id", runID, "vacancy_id", id, "cv_id", cv.cvID, "reason", reason)
				if w.CaptureShadow {
					if err := w.Runs.TrackPrefiltered(ctx, tx, runID, cv.cvID, id, minimum); err != nil {
						return db.SearchCall{}, err
					}
				}
				continue
			}
			created, needsScoring, err := w.Runs.TrackMatch(ctx, tx, runID, cv.cvID, id, minimum)
			if err != nil {
				return db.SearchCall{}, err
			}
			if created {
				call.NewMatches++
			}
			if _, exists := queued[id]; needsScoring && !exists {
				scoring = append(scoring, id)
				queued[id] = struct{}{}
			}
		}
	}
	for _, id := range scoring {
		newTask, err := w.Runs.QueueScoring(ctx, tx, runID, id)
		if err != nil {
			return db.SearchCall{}, err
		}
		if newTask {
			if err := w.Enqueuer.EnqueueRunScoring(ctx, tx, runID, id); err != nil {
				return db.SearchCall{}, err
			}
		}
	}
	return call, nil
}

func dedupeQueries(profiles []searchProfile) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, cv := range profiles {
		for _, query := range cv.profile.Search.Queries {
			query = strings.Join(strings.Fields(query), " ")
			if query == "" {
				continue
			}
			if _, exists := seen[query]; exists {
				continue
			}
			seen[query] = struct{}{}
			out = append(out, query)
		}
	}
	return out
}
