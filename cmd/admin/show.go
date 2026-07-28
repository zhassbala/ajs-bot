package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"cv-extractor/internal/admin"

	"github.com/google/uuid"
)

func runShow(ctx context.Context, store *admin.Store, args []string) {
	if len(args) < 1 || strings.HasPrefix(args[0], "-") {
		fatal(fmt.Errorf("show requires a cv-uuid or job-id"))
	}
	idArg := args[0]

	if jobID, err := strconv.ParseInt(idArg, 10, 64); err == nil {
		showJob(ctx, store, jobID)
		return
	}

	cvID, err := uuid.Parse(idArg)
	if err != nil {
		fatal(fmt.Errorf("invalid id %q: want cv uuid or numeric job id", idArg))
	}
	showCV(ctx, store, cvID)
}

func showCV(ctx context.Context, store *admin.Store, id uuid.UUID) {
	cv, err := store.GetCV(ctx, id)
	if err != nil {
		fatal(err)
	}
	if cv == nil {
		fatal(fmt.Errorf("cv not found: %s", id))
	}

	fmt.Println("=== CV ===")
	fmt.Printf("  id:      %s\n", cv.ID)
	fmt.Printf("  user:    %s\n", cv.UserID)
	fmt.Printf("  title:   %s\n", cv.Title)
	fmt.Printf("  status:  %s\n", cv.Status)
	fmt.Printf("  age:     %s (since last update)\n", admin.FormatAge(cv.Age))
	fmt.Printf("  created: %s\n", cv.CreatedAt.Local().Format(time.RFC3339))
	fmt.Printf("  updated: %s\n", cv.UpdatedAt.Local().Format(time.RFC3339))
	if cv.ErrorMessage != nil {
		fmt.Printf("  error:   %s\n", *cv.ErrorMessage)
	}

	jobList, err := store.ListJobsForCV(ctx, id, 20)
	if err != nil {
		fatal(err)
	}
	fmt.Println()
	fmt.Println("=== RELATED RIVER JOBS ===")
	if len(jobList) == 0 {
		fmt.Println("  (none — never enqueued, or cleaned up)")
		return
	}
	printJobs(jobList)
	for _, j := range jobList {
		printJobErrors(j)
	}
}

func showJob(ctx context.Context, store *admin.Store, id int64) {
	j, err := store.GetJob(ctx, id)
	if err != nil {
		fatal(err)
	}
	if j == nil {
		fatal(fmt.Errorf("job not found: %d", id))
	}

	fmt.Println("=== RIVER JOB ===")
	fmt.Printf("  id:          %d\n", j.ID)
	fmt.Printf("  kind:        %s\n", j.Kind)
	fmt.Printf("  state:       %s\n", j.State)
	fmt.Printf("  attempt:     %d / %d\n", j.Attempt, j.MaxAttempts)
	if j.CVID != nil {
		fmt.Printf("  cv_id:       %s\n", *j.CVID)
	}
	fmt.Printf("  created:     %s\n", j.CreatedAt.Local().Format(time.RFC3339))
	fmt.Printf("  scheduled:   %s\n", j.ScheduledAt.Local().Format(time.RFC3339))
	if j.AttemptedAt != nil {
		fmt.Printf("  attempted:   %s\n", j.AttemptedAt.Local().Format(time.RFC3339))
	}
	if j.FinalizedAt != nil {
		fmt.Printf("  finalized:   %s\n", j.FinalizedAt.Local().Format(time.RFC3339))
	}
	if len(j.AttemptedBy) > 0 {
		fmt.Printf("  attempted_by: %s\n", strings.Join(j.AttemptedBy, ", "))
	}
	printJobErrors(*j)

	if j.CVID != nil {
		cvID, err := uuid.Parse(*j.CVID)
		if err == nil {
			fmt.Println()
			cv, err := store.GetCV(ctx, cvID)
			if err != nil {
				fatal(err)
			}
			if cv != nil {
				fmt.Println("=== LINKED CV ===")
				fmt.Printf("  status: %s  title: %s\n", cv.Status, cv.Title)
				if cv.ErrorMessage != nil {
					fmt.Printf("  error:  %s\n", *cv.ErrorMessage)
				}
			}
		}
	}
}
