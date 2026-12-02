package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"cv-extractor/internal/db"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

// JobEnqueuer abstracts job submission so Redis/asynq can replace River later.
type JobEnqueuer interface {
	EnqueueDigestCV(ctx context.Context, tx pgx.Tx, cvID uuid.UUID) error
	EnqueueSearchJobs(ctx context.Context, userID uuid.UUID, opts *SearchJobsArgs) error
	EnqueuePrepareAnswers(ctx context.Context, matchID uuid.UUID, opts *PrepareAnswersOpts) error
	EnqueueDeliverDigest(ctx context.Context, userID uuid.UUID, opts *DeliverArgs) error
	EnqueueExtractVacancyBatch(ctx context.Context, vacancyIDs []uuid.UUID) error
}

// RiverEnqueuer implements JobEnqueuer using River.
type RiverEnqueuer struct {
	Client *river.Client[pgx.Tx]
	Runs   *db.SearchRunsRepo
}

func (e *RiverEnqueuer) EnqueueDigestCV(ctx context.Context, tx pgx.Tx, cvID uuid.UUID) error {
	args := DigestCVArgs{CVID: cvID.String()}
	opts := &river.InsertOpts{MaxAttempts: 3}
	if tx != nil {
		_, err := e.Client.InsertTx(ctx, tx, args, opts)
		return err
	}
	_, err := e.Client.Insert(ctx, args, opts)
	return err
}

var ErrSearchActive = errors.New("search already active")

type ActiveSearchError struct {
	Run db.SearchRun
}

func (e *ActiveSearchError) Error() string { return fmt.Sprintf("search %s already active", e.Run.ID) }

func (e *ActiveSearchError) Unwrap() error { return ErrSearchActive }

func (e *RiverEnqueuer) EnqueueSearchJobs(ctx context.Context, userID uuid.UUID, opts *SearchJobsArgs) error {
	if e.Runs == nil {
		return errors.New("search runs repository is required")
	}
	args := SearchJobsArgs{UserID: userID.String()}
	if opts != nil {
		args = *opts
		args.UserID = userID.String()
	}
	run, started, err := e.Runs.Start(ctx, userID, args.ProgressChatID, args.ProgressMessageID, func(tx pgx.Tx, run db.SearchRun) error {
		args.RunID = run.ID.String()
		if _, err := e.Client.InsertTx(ctx, tx, args, &river.InsertOpts{MaxAttempts: 3}); err != nil {
			return fmt.Errorf("enqueue search: %w", err)
		}
		delivery := DeliverArgs{
			RunID:             args.RunID,
			UserID:            args.UserID,
			ProgressChatID:    args.ProgressChatID,
			ProgressMessageID: args.ProgressMessageID,
		}
		if _, err := e.Client.InsertTx(ctx, tx, delivery, &river.InsertOpts{Queue: QueueDelivery, MaxAttempts: 5}); err != nil {
			return fmt.Errorf("enqueue delivery: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !started {
		return &ActiveSearchError{Run: *run}
	}
	return nil
}

func (e *RiverEnqueuer) EnqueuePrepareAnswers(ctx context.Context, matchID uuid.UUID, opts *PrepareAnswersOpts) error {
	args := PrepareAnswersArgs{MatchID: matchID.String(), Page: -1}
	if opts != nil {
		if opts.UserID != uuid.Nil {
			args.UserID = opts.UserID.String()
		}
		args.ChatID = opts.ChatID
		args.MessageID = opts.MessageID
		args.Page = opts.Page
		args.FromSaved = opts.FromSaved
	}
	_, err := e.Client.Insert(ctx, args, &river.InsertOpts{Queue: QueueScoring, MaxAttempts: 3})
	return err
}

func (e *RiverEnqueuer) EnqueueDeliverDigest(ctx context.Context, userID uuid.UUID, opts *DeliverArgs) error {
	args := DeliverArgs{UserID: userID.String()}
	if opts != nil {
		args = *opts
		args.UserID = userID.String()
	}
	_, err := e.Client.Insert(ctx, args, &river.InsertOpts{Queue: river.QueueDefault})
	return err
}

func (e *RiverEnqueuer) EnqueueExtractVacancyBatch(ctx context.Context, vacancyIDs []uuid.UUID) error {
	for _, id := range vacancyIDs {
		args := ExtractVacancyArgs{VacancyID: id.String()}
		if _, err := e.Client.Insert(ctx, args, &river.InsertOpts{Queue: QueueScoring}); err != nil {
			return err
		}
	}
	return nil
}

func (e *RiverEnqueuer) EnqueueRunScoring(ctx context.Context, tx pgx.Tx, runID, vacancyID uuid.UUID) error {
	args := ExtractVacancyArgs{RunID: runID.String(), VacancyID: vacancyID.String()}
	_, err := e.Client.InsertTx(ctx, tx, args, &river.InsertOpts{Queue: QueueScoring, MaxAttempts: 3})
	return err
}

// DigestCVArgs is the River job payload for CV digestion.
type DigestCVArgs struct {
	CVID    string `json:"cv_id"`
	retryAt time.Time
}

func (DigestCVArgs) Kind() string { return "digest_cv" }
