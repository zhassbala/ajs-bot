package main

import (
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"cv-extractor/internal/admin"
)

func printCounts(counts []admin.Count, order []string) {
	m := admin.CountMap(counts)
	var total int64
	parts := make([]string, 0, len(order))
	seen := map[string]bool{}
	for _, k := range order {
		seen[k] = true
		n := m[k]
		total += n
		parts = append(parts, fmt.Sprintf("%s=%d", k, n))
	}
	for _, c := range counts {
		if !seen[c.Key] {
			total += c.Count
			parts = append(parts, fmt.Sprintf("%s=%d", c.Key, c.Count))
		}
	}
	fmt.Printf("  %s\n", strings.Join(parts, "  "))
	fmt.Printf("  total=%d\n", total)
}

func printCVs(list []admin.CVRow) {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tSTATUS\tAGE\tTITLE\tERROR")
	for _, cv := range list {
		errMsg := ""
		if cv.ErrorMessage != nil {
			errMsg = admin.Truncate(*cv.ErrorMessage, 50)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
			cv.ID, cv.Status, admin.FormatAge(cv.Age), admin.Truncate(cv.Title, 28), errMsg)
	}
	_ = w.Flush()
}

func printJobs(list []admin.JobRow) {
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tSTATE\tKIND\tATTEMPT\tCV_ID\tCREATED\tLAST_ERR")
	for _, j := range list {
		cv := "-"
		if j.CVID != nil {
			cv = *j.CVID
			if len(cv) > 8 {
				cv = cv[:8] + "…"
			}
		}
		lastErr := ""
		errs := admin.ParseJobErrors(j.Errors)
		if len(errs) > 0 {
			lastErr = admin.Truncate(errs[len(errs)-1].Error, 40)
		}
		fmt.Fprintf(w, "%d\t%s\t%s\t%d/%d\t%s\t%s\t%s\n",
			j.ID, j.State, j.Kind, j.Attempt, j.MaxAttempts, cv,
			j.CreatedAt.Local().Format("01-02 15:04"), lastErr)
	}
	_ = w.Flush()
}

func printJobErrors(j admin.JobRow) {
	errs := admin.ParseJobErrors(j.Errors)
	if len(errs) == 0 {
		return
	}
	fmt.Printf("\n  errors for job %d:\n", j.ID)
	for _, e := range errs {
		fmt.Printf("    attempt %d @ %s: %s\n",
			e.Attempt, e.At.Local().Format(time.RFC3339), e.Error)
	}
}
