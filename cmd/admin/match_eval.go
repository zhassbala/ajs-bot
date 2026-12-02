package main

import (
	"context"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"cv-extractor/internal/admin"

	"github.com/google/uuid"
)

func runMatchEval(ctx context.Context, store *admin.Store, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("match-eval requires report, label, or calibrate")
	}
	switch args[0] {
	case "report":
		options := flag.NewFlagSet("match-eval report", flag.ContinueOnError)
		days := options.Int("days", 30, "days of search history")
		format := options.String("format", "text", "text or csv")
		if err := options.Parse(args[1:]); err != nil {
			return err
		}
		if options.NArg() != 0 || *days < 1 || *days > 3650 || *format != "text" && *format != "csv" {
			return errors.New("use report --days 1..3650 --format text|csv")
		}
		since := time.Now().AddDate(0, 0, -*days)
		if *format == "csv" {
			return writeEvaluationCSV(ctx, store, since, out)
		}
		return writeEvaluationReport(ctx, store, since, *days, out)
	case "label":
		if len(args) != 3 {
			return errors.New("use label <pair-id> <fit|borderline|not_fit>")
		}
		id, err := uuid.Parse(args[1])
		if err != nil {
			return errors.New("invalid pair ID")
		}
		if !isEvaluationLabel(args[2]) {
			return errors.New("label must be fit, borderline, or not_fit")
		}
		if err := store.LabelEvaluation(ctx, id, args[2]); err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "%s labeled %s\n", id, args[2])
		return err
	default:
		return fmt.Errorf("unknown match-eval command %q", args[0])
	}
}

func isEvaluationLabel(label string) bool {
	return label == "fit" || label == "borderline" || label == "not_fit"
}

func textOrEmpty[T any](value *T) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(*value)
}

func writeEvaluationCSV(ctx context.Context, store *admin.Store, since time.Time, out io.Writer) error {
	w := csv.NewWriter(out)
	if err := w.Write(strings.Fields(
		"pair_id run_id cv_id vacancy_id match_id source sample go_decision state model rubric_version minimum_score go_score " +
			"shadow_score required_unknown geography work_authorization divergence manual_label attempts unknown_usage unknown_cost " +
			"latency_ms input_tokens cached_input_tokens output_tokens reasoning_output_tokens total_tokens cost_usd saves skips",
	)); err != nil {
		return err
	}
	if err := store.Evaluations(ctx, since, func(row admin.EvaluationRow) error {
		return w.Write([]string{
			row.ID.String(), row.RunID.String(), row.CVID.String(), row.VacancyID.String(), textOrEmpty(row.MatchID),
			row.Source, row.Sample, row.GoDecision, row.State, row.Model, row.Rubric, fmt.Sprint(row.MinimumScore),
			textOrEmpty(row.GoScore), textOrEmpty(row.ShadowScore), textOrEmpty(row.RequiredUnknown),
			textOrEmpty(row.Geography), textOrEmpty(row.WorkAuthorization), strings.Join(row.Divergence, "|"),
			textOrEmpty(row.ManualLabel), fmt.Sprint(row.Attempts), fmt.Sprint(row.UnknownUsage), fmt.Sprint(row.UnknownCost),
			textOrEmpty(row.LatencyMS), textOrEmpty(row.InputTokens), textOrEmpty(row.CachedInput), textOrEmpty(row.OutputTokens),
			textOrEmpty(row.ReasoningOutputTokens), textOrEmpty(row.TotalTokens), textOrEmpty(row.CostUSD),
			fmt.Sprint(row.Saves), fmt.Sprint(row.Skips),
		})
	}); err != nil {
		return err
	}
	w.Flush()
	return w.Error()
}

func writeEvaluationReport(ctx context.Context, store *admin.Store, since time.Time, days int, out io.Writer) error {
	states, divergences, labels := map[string]int{}, map[string]int{}, map[string]int{}
	var latency []int64
	var pairs int
	var unknownUsage, unknownCost, attempts int64
	var cost float64
	err := store.Evaluations(ctx, since, func(row admin.EvaluationRow) error {
		pairs++
		states[row.State]++
		for _, reason := range row.Divergence {
			divergences[reason]++
		}
		if row.ManualLabel != nil {
			labels[*row.ManualLabel]++
		}
		if row.LatencyMS != nil {
			latency = append(latency, *row.LatencyMS)
		}
		unknownUsage += row.UnknownUsage
		unknownCost += row.UnknownCost
		attempts += row.Attempts
		if row.CostUSD != nil {
			cost += *row.CostUSD
		}
		return nil
	})
	if err != nil {
		return err
	}
	searches, err := store.FinishedSearchesSince(ctx, since)
	if err != nil {
		return err
	}
	sources, err := store.SourceStats(ctx, since)
	if err != nil {
		return err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Shadow evaluation, past %d days\n", days)
	fmt.Fprintf(&b, "Finished searches %d · sampled pairs %d · attempts %d\n", searches, pairs, attempts)
	fmt.Fprintf(&b, "Completed %d · cached %d · budget skips %d · failed %d · no requirements %d · pending %d\n",
		states["complete"], states["cache_hit"], states["budget_skipped"], states["failed"], states["no_requirements"], states["pending"])
	fmt.Fprintf(&b, "Usage unknown %d attempts · price unknown %d attempts\n", unknownUsage, unknownCost)
	fmt.Fprintf(&b, "Known extra OpenAI cost $%.6f", cost)
	if searches > 0 {
		fmt.Fprintf(&b, " · $%.6f per finished search", cost/float64(searches))
	}
	fmt.Fprintln(&b)
	if len(latency) > 0 {
		slices.Sort(latency)
		index := (len(latency)*95+99)/100 - 1
		fmt.Fprintf(&b, "p95 pair call time %d ms across %d pairs with recorded latency\n", latency[index], len(latency))
	} else {
		fmt.Fprintln(&b, "p95 pair call time unavailable")
	}
	fmt.Fprintf(&b, "Manual labels · fit %d · borderline %d · not_fit %d\n", labels["fit"], labels["borderline"], labels["not_fit"])
	fmt.Fprintf(&b, "Required evidence unknown on %d pairs\n", divergences["required_unknown"])
	delete(divergences, "required_unknown")
	reasons := make([]string, 0, len(divergences))
	for reason := range divergences {
		reasons = append(reasons, reason)
	}
	slices.SortFunc(reasons, func(a, b string) int {
		if divergences[a] == divergences[b] {
			return strings.Compare(a, b)
		}
		return divergences[b] - divergences[a]
	})
	for _, reason := range reasons {
		fmt.Fprintf(&b, "  %s %d\n", reason, divergences[reason])
	}

	if len(sources) > 0 {
		fmt.Fprintln(&b, "\nSources")
	}
	for _, source := range sources {
		fmt.Fprintf(&b, "  %s · received %d · updated %d · unique %d · retained %d · delivered %d · additional %d · failed queries %d\n",
			source.Source, source.Received, source.Updated, source.Unique, source.Retained, source.Delivered,
			source.Incremental, source.FailedQueries)
		fmt.Fprintf(&b, "    Unique saved roles %d · saves %d · skips %d · known OpenAI cost $%.6f · price unknown %d attempts",
			source.Useful, source.Saves, source.Skips, source.OpenAICost, source.UnknownCost)
		if source.Useful > 0 {
			fmt.Fprintf(&b, " · $%.6f known cost per saved role", source.OpenAICost/float64(source.Useful))
		}
		fmt.Fprintln(&b)
	}
	_, err = io.WriteString(out, b.String())
	return err
}

func runCalibration(args []string, out io.Writer) error {
	options := flag.NewFlagSet("match-eval calibrate", flag.ContinueOnError)
	input := options.String("input", "testdata/match-eval/calibration.csv", "synthetic labeled pairs in CSV format")
	if err := options.Parse(args); err != nil {
		return err
	}
	if options.NArg() != 0 {
		return errors.New("use calibrate --input <csv>")
	}
	f, err := os.Open(*input)
	if err != nil {
		return err
	}
	defer f.Close()
	return writeCalibrationReport(f, out)
}

func writeCalibrationReport(input io.Reader, out io.Writer) error {
	r := csv.NewReader(input)
	header, err := r.Read()
	if err != nil {
		return err
	}
	if !slices.Equal(header, strings.Fields("fixture_id go_stage go_score threshold shadow_score required_unknown manual_label scenario")) {
		return errors.New("unexpected calibration CSV header")
	}

	type comparisons struct {
		falseExclusions, falseAdmissions, borderlinePassed int
	}
	var goResult, shadowResult comparisons
	var pairs, prefiltered, prefilteredFit, unknown int
	labels := make(map[string]int)
	ids := make(map[string]bool)
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if rec[0] == "" || ids[rec[0]] {
			return fmt.Errorf("missing or duplicate fixture ID %q", rec[0])
		}
		ids[rec[0]] = true
		threshold, errThreshold := strconv.Atoi(rec[3])
		shadow, errShadow := strconv.Atoi(rec[4])
		unknownRequired, errUnknown := strconv.Atoi(rec[5])
		if errThreshold != nil || threshold < 0 || threshold > 100 || errShadow != nil || shadow < 0 || shadow > 100 ||
			errUnknown != nil || unknownRequired < 0 || !isEvaluationLabel(rec[6]) {
			return fmt.Errorf("invalid fixture values for %q", rec[0])
		}
		goPassed := false
		switch rec[1] {
		case "scored":
			score, err := strconv.Atoi(rec[2])
			if err != nil || score < 0 || score > 100 {
				return fmt.Errorf("invalid Go score for %q", rec[0])
			}
			goPassed = score >= threshold
		case "prefiltered", "excluded":
			if rec[2] != "" {
				return fmt.Errorf("expected no Go score for %q", rec[0])
			}
		default:
			return fmt.Errorf("invalid Go stage for %q", rec[0])
		}
		pairs++
		label := rec[6]
		labels[label]++
		if unknownRequired > 0 {
			unknown++
		}
		if rec[1] == "prefiltered" {
			prefiltered++
			if label == "fit" {
				prefilteredFit++
			}
		}
		shadowPassed := shadow >= threshold
		if label == "fit" {
			if !goPassed {
				goResult.falseExclusions++
			}
			if !shadowPassed {
				shadowResult.falseExclusions++
			}
		}
		if label == "not_fit" {
			if goPassed {
				goResult.falseAdmissions++
			}
			if shadowPassed {
				shadowResult.falseAdmissions++
			}
		}
		if label == "borderline" {
			if goPassed {
				goResult.borderlinePassed++
			}
			if shadowPassed {
				shadowResult.borderlinePassed++
			}
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%d synthetic pairs with simulated scores · fit %d · borderline %d · not_fit %d\n",
		pairs, labels["fit"], labels["borderline"], labels["not_fit"])
	fmt.Fprintf(&b, "Go rules · false exclusions %d · false admissions %d · borderline admitted %d\n",
		goResult.falseExclusions, goResult.falseAdmissions, goResult.borderlinePassed)
	fmt.Fprintf(&b, "Shadow · false exclusions %d · false admissions %d · borderline admitted %d\n",
		shadowResult.falseExclusions, shadowResult.falseAdmissions, shadowResult.borderlinePassed)
	fmt.Fprintf(&b, "Prefiltered %d pairs, including %d labeled fit · unknown required evidence on %d pairs\n",
		prefiltered, prefilteredFit, unknown)
	_, err = io.WriteString(out, b.String())
	return err
}
