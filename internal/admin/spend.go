package admin

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"strings"
	"time"

	"cv-extractor/internal/db"

	"github.com/jackc/pgx/v5"
)

// SpendRow is one model and operation on one Asia/Almaty budget day.
type SpendRow struct {
	Day                                                           time.Time
	Operation, Model                                              string
	Calls, UnknownUsage, UnknownCost                              int64
	InputTokens, CachedInputTokens, OutputTokens, ReasoningTokens int64
	TotalTokens                                                   int64
	CostUSD                                                       float64
	LatencyMS                                                     int64
}

// SpendReport is the stored OpenAI bill. Cost is calculated locally from token counts.
type SpendReport struct {
	Days                    int
	Rows                    []SpendRow
	TodayTotal, TodaySearch int
}

func (s *Store) Spend(ctx context.Context, days int) (SpendReport, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT day, operation, model, COUNT(*),
			COUNT(*) FILTER (WHERE total_tokens IS NULL),
			COUNT(*) FILTER (WHERE cost_usd IS NULL),
			COALESCE(SUM(input_tokens), 0), COALESCE(SUM(cached_input_tokens), 0),
			COALESCE(SUM(output_tokens), 0), COALESCE(SUM(reasoning_output_tokens), 0),
			COALESCE(SUM(total_tokens), 0), round(COALESCE(SUM(cost_usd), 0), 6)::float8,
			COALESCE(SUM(latency_ms), 0)
		FROM llm_calls
		WHERE day >= ((clock_timestamp() AT TIME ZONE 'Asia/Almaty')::date - ($1::int - 1))
		GROUP BY day, operation, model
		ORDER BY day, operation, model`, days)
	if err != nil {
		return SpendReport{}, err
	}
	report := SpendReport{Days: days}
	report.Rows, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (SpendRow, error) {
		var item SpendRow
		err := row.Scan(&item.Day, &item.Operation, &item.Model, &item.Calls,
			&item.UnknownUsage, &item.UnknownCost, &item.InputTokens, &item.CachedInputTokens,
			&item.OutputTokens, &item.ReasoningTokens, &item.TotalTokens, &item.CostUSD, &item.LatencyMS)
		return item, err
	})
	if err != nil {
		return SpendReport{}, err
	}
	report.TodayTotal, report.TodaySearch, err = db.NewLLMBudgetRepo(s.pool).Today(ctx)
	return report, err
}

func FormatSpend(report SpendReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "OpenAI spend, past %d days (Asia/Almaty)\n", report.Days)
	fmt.Fprintf(&b, "Today %d/%d attempts · search %d/%d\n",
		report.TodayTotal, db.LLMDailyLimit, report.TodaySearch, db.LLMSearchLimit)
	if len(report.Rows) == 0 {
		fmt.Fprintf(&b, "No reserved calls\n")
		return b.String()
	}
	fmt.Fprintf(&b, "\n%-12s %-8s %-14s %6s %12s %10s %8s %8s %10s %8s %8s\n",
		"day", "op", "model", "calls", "cost_usd", "input", "cached", "output", "reasoning", "unknown", "avg_ms")
	var calls, unknownUsage, unknownCost int64
	var cost float64
	for _, row := range report.Rows {
		avg := int64(0)
		if row.Calls > 0 {
			avg = row.LatencyMS / row.Calls
		}
		fmt.Fprintf(&b, "%-12s %-8s %-14s %6d %12.6f %10d %8d %8d %10d %8d %8d\n",
			row.Day.Format("2006-01-02"), row.Operation, row.Model, row.Calls, row.CostUSD,
			row.InputTokens, row.CachedInputTokens, row.OutputTokens, row.ReasoningTokens, row.UnknownCost, avg)
		calls += row.Calls
		unknownUsage += row.UnknownUsage
		unknownCost += row.UnknownCost
		cost += row.CostUSD
	}
	fmt.Fprintf(&b, "\nTotal $%.6f · %d calls · unknown usage %d · unknown cost %d\n", cost, calls, unknownUsage, unknownCost)
	return b.String()
}

func WriteSpendCSV(report SpendReport, out io.Writer) error {
	w := csv.NewWriter(out)
	header := []string{
		"day", "operation", "model", "calls", "unknown_usage", "unknown_cost",
		"input_tokens", "cached_input_tokens", "output_tokens", "reasoning_output_tokens",
		"total_tokens", "cost_usd", "latency_ms",
	}
	if err := w.Write(header); err != nil {
		return err
	}
	for _, row := range report.Rows {
		if err := w.Write([]string{
			row.Day.Format("2006-01-02"), row.Operation, row.Model, fmt.Sprint(row.Calls),
			fmt.Sprint(row.UnknownUsage), fmt.Sprint(row.UnknownCost),
			fmt.Sprint(row.InputTokens), fmt.Sprint(row.CachedInputTokens), fmt.Sprint(row.OutputTokens),
			fmt.Sprint(row.ReasoningTokens), fmt.Sprint(row.TotalTokens), fmt.Sprintf("%.6f", row.CostUSD),
			fmt.Sprint(row.LatencyMS),
		}); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
