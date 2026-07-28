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

// DigestCVArgs is the River job payload for CV digestion.
type DigestCVArgs struct {
	CVID string `json:"cv_id"`
}

func (DigestCVArgs) Kind() string { return "digest_cv" }

// Future: SearchJobs worker will read cvs.context (search.queries, search.exclude_keywords).
// See search.go stub.
