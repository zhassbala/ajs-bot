package main

import (
	"context"
	"fmt"
	"time"

	"cv-extractor/internal/admin"
	"cv-extractor/internal/db"

	"github.com/jackc/pgx/v5/pgxpool"
)

func runStatus(ctx context.Context, pool *pgxpool.Pool, store *admin.Store, args []string) {
	older := flagDuration(args, "older", 15*time.Minute)
	ov, err := store.Overview(ctx, older)
	if err != nil {
		fatal(err)
	}

	fmt.Println("=== WORKER ===")
	if ov.Leader == nil {
		fmt.Println("  status:  DOWN  (no river_leader row — worker not started)")
	} else if ov.Leader.Alive {
		remaining := time.Until(ov.Leader.ExpiresAt)
		fmt.Println("  status:  UP")
		fmt.Printf("  leader:  %s\n", ov.Leader.LeaderID)
		fmt.Printf("  elected: %s\n", ov.Leader.ElectedAt.Local().Format(time.RFC3339))
		fmt.Printf("  expires: %s  (in %s)\n", ov.Leader.ExpiresAt.Local().Format(time.RFC3339), admin.FormatAge(remaining))
	} else {
		fmt.Println("  status:  DOWN  (leader lease expired)")
		fmt.Printf("  leader:  %s\n", ov.Leader.LeaderID)
		fmt.Printf("  expired: %s\n", ov.Leader.ExpiresAt.Local().Format(time.RFC3339))
	}
	fmt.Printf("  running jobs: %d\n", ov.RunningCount)

	fmt.Println()
	fmt.Println("=== CVS ===")
	printCounts(ov.CVCounts, []string{"pending", "processing", "ready", "failed"})

	fmt.Println()
	fmt.Println("=== RIVER JOBS ===")
	printCounts(ov.JobCounts, []string{
		"available", "running", "retryable", "scheduled", "pending",
		"completed", "discarded", "cancelled",
	})

	total, search, err := db.NewLLMBudgetRepo(pool).Today(ctx)
	if err != nil {
		fatal(err)
	}
	fmt.Println()
	fmt.Println("=== OPENAI ATTEMPTS TODAY (Asia/Almaty) ===")
	fmt.Printf("  overall %d/%d · main search %d/%d\n", total, db.LLMDailyLimit, search, db.LLMSearchLimit)

	progress, err := store.SearchProgress(ctx)
	if err != nil {
		fatal(err)
	}
	fmt.Println()
	fmt.Println("=== RECENT SEARCHES ===")
	for _, run := range progress {
		fmt.Printf("  %s  %-10s  deadline %s  fetched %d · new %d · unfinished %d\n",
			run.ID, run.Status, run.DeadlineAt.Format(time.RFC3339), run.Fetched, run.New, run.Unfinished)
	}

	fmt.Println()
	fmt.Println("=== ALERTS ===")
	alerts := 0
	if ov.Leader == nil || !ov.Leader.Alive {
		fmt.Println("  ! worker appears DOWN — pending digests will not process")
		alerts++
	}
	jobMap := admin.CountMap(ov.JobCounts)
	if n := jobMap["retryable"]; n > 0 {
		fmt.Printf("  ! %d retryable job(s) — digests failing/backing off (see: jobs --state retryable)\n", n)
		alerts++
	}
	if n := jobMap["discarded"]; n > 0 {
		fmt.Printf("  ! %d discarded job(s) — exhausted retries (see: jobs --state discarded)\n", n)
		alerts++
	}
	if ov.OldestAvail != nil && *ov.OldestAvail > older {
		fmt.Printf("  ! oldest available job is %s old (threshold %s)\n",
			admin.FormatAge(*ov.OldestAvail), admin.FormatAge(older))
		alerts++
	}
	if len(ov.StuckCVs) > 0 {
		fmt.Printf("  ! %d CV(s) stuck in pending/processing > %s\n",
			len(ov.StuckCVs), admin.FormatAge(older))
		alerts++
		for _, cv := range ov.StuckCVs {
			errMsg := ""
			if cv.ErrorMessage != nil {
				errMsg = "  err=" + admin.Truncate(*cv.ErrorMessage, 60)
			}
			fmt.Printf("      %s  %-11s  age=%-8s  %s%s\n",
				cv.ID, cv.Status, admin.FormatAge(cv.Age), admin.Truncate(cv.Title, 30), errMsg)
		}
	}
	failed := admin.CountMap(ov.CVCounts)["failed"]
	if failed > 0 {
		fmt.Printf("  ! %d failed CV(s) — run: go run ./cmd/admin cvs --status failed\n", failed)
		alerts++
	}
	if alerts == 0 {
		fmt.Println("  (none)")
	}

	if len(ov.ActiveJobs) > 0 {
		fmt.Println()
		fmt.Println("=== ACTIVE DIGEST JOBS ===")
		printJobs(ov.ActiveJobs)
	}
}
