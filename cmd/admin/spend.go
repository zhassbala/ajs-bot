package main

import (
	"context"
	"errors"
	"flag"
	"io"

	"cv-extractor/internal/admin"
)

func runSpend(ctx context.Context, store *admin.Store, args []string, out io.Writer) error {
	options := flag.NewFlagSet("spend", flag.ContinueOnError)
	days := options.Int("days", 30, "budget days in Asia/Almaty, including today")
	format := options.String("format", "text", "text or csv")
	if err := options.Parse(args); err != nil {
		return err
	}
	if options.NArg() != 0 || *days < 1 || *days > 3650 || *format != "text" && *format != "csv" {
		return errors.New("use spend --days 1..3650 --format text|csv")
	}
	report, err := store.Spend(ctx, *days)
	if err != nil {
		return err
	}
	if *format == "csv" {
		return admin.WriteSpendCSV(report, out)
	}
	_, err = io.WriteString(out, admin.FormatSpend(report))
	return err
}
