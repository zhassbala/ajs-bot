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
	SensitiveCategories []string `json:"sensitive_categories"`
	RequiredLanguages   []string `json:"required_languages"`
	EligibleRegions     []string `json:"eligible_regions"`
	TimezoneRequirement string   `json:"timezone_requirement"`
	VisaSponsorship     string   `json:"visa_sponsorship"`
	RelocationSupport   string   `json:"relocation_support"`
	SalaryMin           float64  `json:"salary_min"`
	SalaryMax           float64  `json:"salary_max"`
	SalaryCurrency      string   `json:"salary_currency"`
	SalaryPeriod        string   `json:"salary_period"`
}

const jobContextSystemPrompt = `You are an expert technical recruiter extracting structured facts from a job posting.
Read the job description and extract only what is explicitly stated in the text.
Do not infer the candidate's fit; do not invent salary, benefits, or requirements that are not present.
Use lowercase for all stack/skill/role strings. For unknown or unstated fields, use "unknown" (strings) or 0 (numbers) or empty arrays.

Output raw JSON only, no markdown, no conversational text.

Schema:
{
  "required_stack": ["string"],     // technologies explicitly required
  "nice_stack": ["string"],         // technologies listed as nice-to-have or bonus
  "seniority": "string",            // Junior|Middle|Senior|Lead|unknown
  "role": "string",                 // normalized job title/role
  "industry": ["string"],           // industry/domain tags if mentioned (e.g. fintech, saas)
  "sensitive_categories": ["string"], // flag any that clearly apply using your general knowledge of the company/product/brand even when posting is euphemistic: "adult_content" (porn/camming/adult dating platforms like Chaturbate, OnlyFans), "gambling" (betting/casino platforms), "weapons_defense" (firearms/military weapons manufacturers), "tobacco_vaping", "crypto_speculative" (speculative crypto/trading). Leave empty if none apply.
  "required_languages": ["string"], // natural/spoken languages (NOT programming languages) explicitly required or required to be fluent (e.g. "must speak German fluently", "English C1 required"). Lowercase language names (e.g. "german", "english"). Do not include languages listed as merely a plus.
  "eligible_regions": ["string"],   // regions/countries explicitly mentioned as eligible
  "timezone_requirement": "string", // e.g. UTC±3, CET, none, unknown
  "visa_sponsorship": "yes|no|unknown",
  "relocation_support": "yes|no|unknown",
  "salary_min": 0,                  // minimum salary if explicitly stated, 0 if not stated
  "salary_max": 0,                  // maximum salary if explicitly stated, 0 if not stated
  "salary_currency": "string",      // e.g. "usd", "eur", empty if not stated
  "salary_period": "string"         // "monthly", "annual", or empty if not stated
}`

var jobContextSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"required_stack":        stringArraySchema(),
		"nice_stack":            stringArraySchema(),
		"seniority":             map[string]any{"type": "string"},
		"role":                  map[string]any{"type": "string"},
		"industry":              stringArraySchema(),
		"sensitive_categories":  stringArraySchema(),
		"required_languages":    stringArraySchema(),
		"eligible_regions":      stringArraySchema(),
		"timezone_requirement":  map[string]any{"type": "string"},
		"visa_sponsorship":      map[string]any{"type": "string", "enum": []string{"yes", "no", "unknown"}},
		"relocation_support":    map[string]any{"type": "string", "enum": []string{"yes", "no", "unknown"}},
		"salary_min":            map[string]any{"type": "number"},
		"salary_max":            map[string]any{"type": "number"},
		"salary_currency":       map[string]any{"type": "string"},
		"salary_period":         map[string]any{"type": "string"},
	},
	"required": []string{"required_stack", "nice_stack", "seniority", "role", "industry", "sensitive_categories", "required_languages", "eligible_regions", "timezone_requirement", "visa_sponsorship", "relocation_support", "salary_min", "salary_max", "salary_currency", "salary_period"},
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
	ctx.SensitiveCategories = normalizeStrings(ctx.SensitiveCategories)
	ctx.RequiredLanguages = normalizeStrings(ctx.RequiredLanguages)
	ctx.EligibleRegions = normalizeStrings(ctx.EligibleRegions)
	ctx.SalaryCurrency = strings.ToLower(strings.TrimSpace(ctx.SalaryCurrency))
	ctx.SalaryPeriod = strings.ToLower(strings.TrimSpace(ctx.SalaryPeriod))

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
