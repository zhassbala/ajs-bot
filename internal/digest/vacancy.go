package digest

import (
	"encoding/json"
	"fmt"
	"strings"

	"cv-extractor/internal/providers"
)

// JobContext is the LLM-extracted free-text layer for a vacancy.
type JobContext struct {
	RequiredStack       []string `json:"required_stack"`
	NiceStack           []string `json:"nice_stack"`
	Seniority           string   `json:"seniority"`
	Role                string   `json:"role"`
	Industry            []string `json:"industry"`
	EligibleRegions     []string `json:"eligible_regions"`
	TimezoneRequirement string   `json:"timezone_requirement"`
	VisaSponsorship     string   `json:"visa_sponsorship"`
	RelocationSupport   string   `json:"relocation_support"`
}

const jobContextSystemPrompt = `You are an expert technical recruiter extracting structured facts from a job posting.
Read the job description and extract only what is explicitly stated in the text.
Do not infer the candidate's fit; do not invent salary, benefits, or requirements that are not present.
Use lowercase for all stack/skill/role strings. For unknown or unstated fields, use "unknown".

Output raw JSON only, no markdown, no conversational text.

Schema:
{
  "required_stack": ["string"],     // technologies explicitly required
  "nice_stack": ["string"],         // technologies listed as nice-to-have or bonus
  "seniority": "string",            // Junior|Middle|Senior|Lead|unknown
  "role": "string",                 // normalized job title/role
  "industry": ["string"],           // industry/domain tags if mentioned (e.g. fintech, saas)
  "eligible_regions": ["string"],   // regions/countries explicitly mentioned as eligible
  "timezone_requirement": "string", // e.g. UTC±3, CET, none, unknown
  "visa_sponsorship": "yes|no|unknown",
  "relocation_support": "yes|no|unknown"
}`

var jobContextSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"required_stack":       stringArraySchema(),
		"nice_stack":           stringArraySchema(),
		"seniority":            map[string]any{"type": "string"},
		"role":                 map[string]any{"type": "string"},
		"industry":             stringArraySchema(),
		"eligible_regions":     stringArraySchema(),
		"timezone_requirement": map[string]any{"type": "string"},
		"visa_sponsorship":     map[string]any{"type": "string", "enum": []string{"yes", "no", "unknown"}},
		"relocation_support":   map[string]any{"type": "string", "enum": []string{"yes", "no", "unknown"}},
	},
	"required": []string{"required_stack", "nice_stack", "seniority", "role", "industry", "eligible_regions", "timezone_requirement", "visa_sponsorship", "relocation_support"},
}

// GenerateJobContext extracts a JobContext from the given vacancy text.
func GenerateJobContext(text string, model, apiURL string) (JobContext, []byte, error) {
	text = strings.TrimSpace(text)
	if len(text) > 6000 {
		runes := []rune(text)
		if len(runes) > 6000 {
			text = string(runes[:5999]) + "…"
		}
	}

	raw, err := CallOllama(jobContextSystemPrompt, "Extract structured facts from this job posting:\n\n"+text, jobContextSchema, model, apiURL)
	if err != nil {
		return JobContext{}, nil, err
	}

	var ctx JobContext
	if err := json.Unmarshal([]byte(raw), &ctx); err != nil {
		return JobContext{}, nil, fmt.Errorf("invalid job context JSON: %w\nraw: %s", err, raw)
	}

	ctx.Seniority = strings.ToLower(strings.TrimSpace(ctx.Seniority))
	ctx.Role = strings.ToLower(strings.TrimSpace(ctx.Role))
	ctx.RequiredStack = normalizeStrings(ctx.RequiredStack)
	ctx.NiceStack = normalizeStrings(ctx.NiceStack)
	ctx.Industry = normalizeStrings(ctx.Industry)
	ctx.EligibleRegions = normalizeStrings(ctx.EligibleRegions)

	pretty, err := json.Marshal(ctx)
	if err != nil {
		return JobContext{}, nil, err
	}
	return ctx, pretty, nil
}

func normalizeStrings(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{})
	for _, s := range in {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// VacancyText builds a single text blob from a RawVacancy for extraction.
func VacancyText(rv providers.RawVacancy) string {
	var parts []string
	if rv.Title != nil && *rv.Title != "" {
		parts = append(parts, *rv.Title)
	}
	if rv.Company != nil && *rv.Company != "" {
		parts = append(parts, "Company: "+*rv.Company)
	}
	if rv.Location != nil && *rv.Location != "" {
		parts = append(parts, "Location: "+*rv.Location)
	}
	if rv.Workplace != nil && *rv.Workplace != "" {
		parts = append(parts, "Workplace: "+*rv.Workplace)
	}
	if rv.EmploymentType != nil && *rv.EmploymentType != "" {
		parts = append(parts, "Employment type: "+*rv.EmploymentType)
	}
	if rv.Description != nil && *rv.Description != "" {
		parts = append(parts, *rv.Description)
	}
	return strings.Join(parts, "\n\n")
}
