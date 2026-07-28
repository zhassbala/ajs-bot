package main

import (
	"context"
	"fmt"
	"time"

	"cv-extractor/internal/admin"
)

func runJobs(ctx context.Context, store *admin.Store, args []string) {
	state := flagString(args, "state", "")
	kind := flagString(args, "kind", "")
	limit := flagInt(args, "limit", 20)

	list, err := store.ListJobs(ctx, state, kind, limit)
	if err != nil {
		fatal(err)
	}
	if len(list) == 0 {
		fmt.Println("(no jobs)")
		return
	}
	printJobs(list)
}

func runCVs(ctx context.Context, store *admin.Store, args []string) {
	status := flagString(args, "status", "")
	limit := flagInt(args, "limit", 20)

	list, err := store.ListCVs(ctx, status, limit)
	if err != nil {
		fatal(err)
	}
	if len(list) == 0 {
		fmt.Println("(no cvs)")
		return
	}
	printCVs(list)
}

func runStuck(ctx context.Context, store *admin.Store, args []string) {
	older := flagDuration(args, "older", 15*time.Minute)
	limit := flagInt(args, "limit", 50)

	list, err := store.ListStuckCVs(ctx, older, limit)
	if err != nil {
		fatal(err)
	}
	if len(list) == 0 {
		fmt.Printf("(no stuck cvs older than %s)\n", admin.FormatAge(older))
		return
	}
	fmt.Printf("stuck pending/processing older than %s:\n\n", admin.FormatAge(older))
	printCVs(list)
}
