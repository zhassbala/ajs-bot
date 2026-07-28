package main

import (
	"context"
	"fmt"

	"cv-extractor/internal/admin"
	"cv-extractor/internal/jobs"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func runRequeue(ctx context.Context, pool *pgxpool.Pool, store *admin.Store, args []string) {
	if len(args) < 1 {
		fatal(fmt.Errorf("requeue requires a cv-uuid"))
	}
	cvID, err := uuid.Parse(args[0])
	if err != nil {
		fatal(fmt.Errorf("invalid cv uuid: %w", err))
	}

	cv, err := store.GetCV(ctx, cvID)
	if err != nil {
		fatal(err)
	}
	if cv == nil {
		fatal(fmt.Errorf("cv not found: %s", cvID))
	}

	client, err := jobs.NewInsertOnlyClient(pool)
	if err != nil {
		fatal(err)
	}
	enqueuer := &jobs.RiverEnqueuer{Client: client}

	if err := store.ResetCVForRequeue(ctx, cvID); err != nil {
		fatal(err)
	}
	if err := enqueuer.EnqueueDigestCV(ctx, nil, cvID); err != nil {
		fatal(fmt.Errorf("enqueue digest: %w", err))
	}
	fmt.Printf("requeued digest for cv %s (was %s → pending)\n", cvID, cv.Status)
}
