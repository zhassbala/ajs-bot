package match

import (
	"strings"
	"unicode"

	"cv-extractor/internal/digest"
	"cv-extractor/internal/models"
	"cv-extractor/internal/providers"
)

// RuleFilter returns true if the vacancy passes the CV's search rules.
// It drops the vacancy if any exclude keyword is found, and requires at least one must-have.
func RuleFilter(cv digest.CVProfile, vac models.Vacancy, job digest.JobContext) bool {
	text := strings.ToLower(joinVacancyText(vac, job))

	for _, kw := range cv.Search.ExcludeKeywords {
		if containsWord(text, strings.ToLower(kw)) {
			return false
		}
	}

	if len(cv.Search.MustHave) == 0 {
		return true
	}
	for _, kw := range cv.Search.MustHave {
		if containsWord(text, strings.ToLower(kw)) {
			return true
		}
	}
	return false
}

func joinVacancyText(vac models.Vacancy, job digest.JobContext) string {
	var parts []string
	if vac.Title != nil {
		parts = append(parts, *vac.Title)
	}
	if vac.Company != nil {
		parts = append(parts, *vac.Company)
	}
	if vac.Description != nil {
		parts = append(parts, *vac.Description)
	}
	if vac.Workplace != nil {
		parts = append(parts, *vac.Workplace)
	}
	if vac.EmploymentType != nil {
		parts = append(parts, *vac.EmploymentType)
	}
	if vac.Location != nil {
		parts = append(parts, *vac.Location)
	}
	parts = append(parts, job.Role)
	parts = append(parts, job.RequiredStack...)
	parts = append(parts, job.NiceStack...)
	parts = append(parts, job.Industry...)
	return strings.Join(parts, " ")
}

func containsWord(text, word string) bool {
	return matchesKeyword(text, word)
}

// matchesKeyword reports whether keyword appears as a whole word in text.
// For multi-word keywords, it falls back to a substring search in lowercased text.
func matchesKeyword(text, keyword string) bool {
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	if keyword == "" {
		return false
	}
	text = strings.ToLower(strings.TrimSpace(text))
	if strings.Contains(keyword, " ") {
		return strings.Contains(text, keyword)
	}
	tokens := tokenize(text)
	_, ok := tokens[keyword]
	return ok
}

func tokenize(text string) map[string]struct{} {
	tokens := make(map[string]struct{})
	start := -1
	for i, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			tokens[text[start:i]] = struct{}{}
			start = -1
		}
	}
	if start >= 0 {
		tokens[text[start:]] = struct{}{}
	}
	return tokens
}

// RawVacancyFilter applies RuleFilter using a RawVacancy before DB insertion.
func RawVacancyFilter(cv digest.CVProfile, rv providers.RawVacancy) bool {
	var textParts []string
	if rv.Title != nil {
		textParts = append(textParts, *rv.Title)
	}
	if rv.Company != nil {
		textParts = append(textParts, *rv.Company)
	}
	if rv.Description != nil {
		textParts = append(textParts, *rv.Description)
	}
	if rv.Workplace != nil {
		textParts = append(textParts, *rv.Workplace)
	}
	if rv.EmploymentType != nil {
		textParts = append(textParts, *rv.EmploymentType)
	}
	if rv.Location != nil {
		textParts = append(textParts, *rv.Location)
	}
	text := strings.ToLower(strings.Join(textParts, " "))

	for _, kw := range cv.Search.ExcludeKeywords {
		if containsWord(text, strings.ToLower(kw)) {
			return false
		}
	}
	if len(cv.Search.MustHave) == 0 {
		return true
	}
	for _, kw := range cv.Search.MustHave {
		if containsWord(text, strings.ToLower(kw)) {
			return true
		}
	}
	return false
}
