package digest

import (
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
