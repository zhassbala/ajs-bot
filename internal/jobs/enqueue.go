package jobs

import (
	"context"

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
}

func (e *RiverEnqueuer) EnqueueDigestCV(ctx context.Context, tx pgx.Tx, cvID uuid.UUID) error {
	args := DigestCVArgs{CVID: cvID.String()}
	if tx != nil {
		_, err := e.Client.InsertTx(ctx, tx, args, nil)
		return err
	}
	_, err := e.Client.Insert(ctx, args, nil)
	return err
}

func (e *RiverEnqueuer) EnqueueSearchJobs(ctx context.Context, userID uuid.UUID, opts *SearchJobsArgs) error {
	args := SearchJobsArgs{UserID: userID.String()}
	if opts != nil {
		args = *opts
		args.UserID = userID.String()
	}
	_, err := e.Client.Insert(ctx, args, &river.InsertOpts{Queue: river.QueueDefault})
	return err
}

func (e *RiverEnqueuer) EnqueuePrepareAnswers(ctx context.Context, matchID uuid.UUID, opts *PrepareAnswersOpts) error {
	args := PrepareAnswersArgs{MatchID: matchID.String(), Page: -1}
	if opts != nil {
		args.ChatID = opts.ChatID
		args.MessageID = opts.MessageID
		args.Page = opts.Page
	}
	_, err := e.Client.Insert(ctx, args, &river.InsertOpts{Queue: QueueScoring})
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

// DigestCVArgs is the River job payload for CV digestion.
type DigestCVArgs struct {
	CVID string `json:"cv_id"`
}

func (DigestCVArgs) Kind() string { return "digest_cv" }
