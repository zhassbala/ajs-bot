package jobs

import (
	"cv-extractor/internal/digest"
	"cv-extractor/internal/models"
	"cv-extractor/internal/providers"
)

// extractionText is the single job-context input. Raw HTML is fitted so a stored
// description that was cut at 6000 characters is not what the model sees.
func extractionText(v *models.Vacancy) string {
	if v == nil {
		return ""
	}
	fallback := ""
	if v.Description != nil {
		fallback = *v.Description
	}
	body := providers.VacancyBody(v.Raw, fallback)
	rv := providers.RawVacancy{
		Title: v.Title, Company: v.Company, Location: v.Location,
		Workplace: v.Workplace, EmploymentType: v.EmploymentType,
	}
	if body != "" {
		rv.Description = &body
	}
	return digest.VacancyText(rv)
}
