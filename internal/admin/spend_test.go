package admin

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"cv-extractor/internal/db"
)

func TestFormatSpendTotals(t *testing.T) {
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	report := SpendReport{
		Days: 1, TodayTotal: 21, TodaySearch: 20,
		Rows: []SpendRow{
			{Day: day, Operation: "cv", Model: "gpt-6-luna", Calls: 1, InputTokens: 1514, OutputTokens: 1755, ReasoningTokens: 829, TotalTokens: 3269, CostUSD: 0.001029, LatencyMS: 13442},
			{Day: day, Operation: "search", Model: "gpt-6-luna", Calls: 20, InputTokens: 20300, OutputTokens: 8151, ReasoningTokens: 5563, CostUSD: 0.006106, LatencyMS: 72000},
		},
	}
	text := FormatSpend(report)
	for _, want := range []string{
		"Today 21/100 attempts · search 20/70",
		"0.001029",
		"0.006106",
		"Total $0.007135 · 21 calls · unknown usage 0 · unknown cost 0",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("report missing %q:\n%s", want, text)
		}
	}
	if !strings.Contains(text, db.LLMOperationSearch) {
		t.Fatal("report missing search rows")
	}

	var buf bytes.Buffer
	if err := WriteSpendCSV(report, &buf); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 || !strings.Contains(lines[2], "0.006106") {
		t.Fatalf("csv = %q", buf.String())
	}
}
