package admin

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func ParseJobErrors(raw []byte) []AttemptError {
	if len(raw) == 0 || string(raw) == "NULL" {
		return nil
	}
	// pgx returns jsonb[] as a text representation sometimes; try JSON array first.
	var errs []AttemptError
	if err := json.Unmarshal(raw, &errs); err == nil {
		return errs
	}
	return nil
}

func Truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

func FormatAge(d time.Duration) string {
	if d < 0 {
		d = -d
	}
	if d < time.Second {
		return "<1s"
	}
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		m := int(d.Minutes())
		s := int(d.Seconds()) % 60
		if s == 0 {
			return fmt.Sprintf("%dm", m)
		}
		return fmt.Sprintf("%dm%ds", m, s)
	}
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	if m == 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh%dm", h, m)
}

func CountMap(counts []Count) map[string]int64 {
	m := make(map[string]int64, len(counts))
	for _, c := range counts {
		m[c.Key] = c.Count
	}
	return m
}
