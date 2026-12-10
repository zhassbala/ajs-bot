package match

import (
	"regexp"
	"strings"
	"unicode"

	"cv-extractor/internal/digest"
	"cv-extractor/internal/models"
	"cv-extractor/internal/providers"
)

// PreferenceSignals is computed once per (cv, vacancy) pair and consumed by
// both EligibilityFilter (hard) and Score (soft) so the matching logic per
// category lives in exactly one place.
type PreferenceSignals struct {
	ExcludedIndustryHit   string // reason string, "" if none
	LanguageMismatch      string // reason string, "" if none
	SalaryBelowAbsolute   bool
	SalaryDetail          string
	RegionConflict        bool // job locks candidates to countries/regions the user is outside
	RegionDetail          string
	TimezoneConflict      bool // job names a timezone more than a few hours from the user, with no country lock
	TimezoneDetail        string
	PreferredIndustryHits []string
	SalaryMeetsTarget     bool
}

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
	parts = append(parts, job.SensitiveCategories...)
	return strings.Join(parts, " ")
}

func containsWord(text, word string) bool {
	return matchesKeyword(text, word)
}

// matchesKeyword reports whether keyword appears as a whole word in text.
// A choice such as "react or vue" matches when any alternative does.
// Other multi-word keywords fall back to a substring search in lowercased text.
func matchesKeyword(text, keyword string) bool {
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	if keyword == "" {
		return false
	}
	text = strings.ToLower(strings.TrimSpace(text))
	for _, alternative := range keywordChoices(keyword) {
		if keywordHit(text, alternative) {
			return true
		}
	}
	return false
}

func keywordChoices(keyword string) []string {
	normalized := strings.NewReplacer(" | ", " or ", "|", " or ", " and/or ", " or ").Replace(keyword)
	if !strings.Contains(normalized, " or ") {
		return []string{strings.TrimSpace(keyword)}
	}
	parts := strings.Split(normalized, " or ")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	if len(out) < 2 {
		return []string{strings.TrimSpace(keyword)}
	}
	return out
}

func keywordHit(text, keyword string) bool {
	if strings.Contains(keyword, " ") {
		return strings.Contains(text, keyword)
	}
	_, ok := tokenize(text)[keyword]
	return ok
}

// skillNameSet converts a slice of SkillItems to a set (map) of lowercased names for O(1) lookup.
func skillNameSet(items []digest.SkillItem) map[string]struct{} {
	out := make(map[string]struct{})
	for _, it := range items {
		name := strings.ToLower(strings.TrimSpace(it.Name))
		if name != "" {
			out[name] = struct{}{}
		}
	}
	return out
}

// EvaluatePreferences evaluates all preference categories against a vacancy,
// returning signals that feed both hard-eligibility filtering and soft scoring.
func EvaluatePreferences(prefs digest.UserPreferences, vac models.Vacancy, job digest.JobContext) PreferenceSignals {
	sig := PreferenceSignals{}
	text := strings.ToLower(joinVacancyText(vac, job))

	// Check excluded industries (keyword match + sensitive_categories tag match)
	for _, excl := range prefs.Industries.Excluded {
		if containsWord(text, strings.ToLower(excl)) {
			sig.ExcludedIndustryHit = "excluded industry: " + excl
			break
		}
	}
	if sig.ExcludedIndustryHit == "" {
		// Also check sensitive_categories tags against excluded keywords
		for _, sensitive := range job.SensitiveCategories {
			for _, excl := range prefs.Industries.Excluded {
				if strings.ToLower(sensitive) == strings.ToLower(excl) ||
					strings.Contains(strings.ToLower(sensitive), strings.ToLower(excl)) {
					sig.ExcludedIndustryHit = "excluded category: " + sensitive
					break
				}
			}
			if sig.ExcludedIndustryHit != "" {
				break
			}
		}
	}

	// Check language requirements (only if user's spoken languages are known)
	if len(job.RequiredLanguages) > 0 && len(prefs.Languages.Spoken) > 0 {
		spoken := skillNameSet(prefs.Languages.Spoken)
		for _, reqLang := range job.RequiredLanguages {
			if _, ok := spoken[strings.ToLower(reqLang)]; !ok {
				sig.LanguageMismatch = "requires " + reqLang
				break
			}
		}
	}

	// Check salary (only if both sides state currencies and they match)
	if prefs.Salary.Currency != "" && job.SalaryCurrency != "" &&
		strings.EqualFold(prefs.Salary.Currency, job.SalaryCurrency) &&
		job.SalaryMax > 0 && job.SalaryMin > 0 {
		// Use the best-case (max) for absolute minimum check
		bestOffer := job.SalaryMax
		// Normalize to monthly for comparison
		jobMonthly := bestOffer
		if strings.EqualFold(job.SalaryPeriod, "annual") {
			jobMonthly = bestOffer / 12
		}
		userAbsoluteMonthly := prefs.Salary.AbsoluteMinimum
		if strings.EqualFold(prefs.Salary.Period, "annual") {
			userAbsoluteMonthly = prefs.Salary.AbsoluteMinimum / 12
		}

		if jobMonthly < userAbsoluteMonthly {
			sig.SalaryBelowAbsolute = true
			sig.SalaryDetail = "salary below absolute minimum"
		}

		// Check if salary meets target (use min or max if min unset)
		jobMin := job.SalaryMin
		if jobMin == 0 {
			jobMin = job.SalaryMax
		}
		targetMonthly := prefs.Salary.TargetMinimum
		if strings.EqualFold(prefs.Salary.Period, "annual") {
			targetMonthly = prefs.Salary.TargetMinimum / 12
		}
		jobMinMonthly := jobMin
		if strings.EqualFold(job.SalaryPeriod, "annual") {
			jobMinMonthly = jobMin / 12
		}
		if jobMinMonthly >= targetMonthly {
			sig.SalaryMeetsTarget = true
		}
	}

	// Location. A closed country/region list on the job is a hard mismatch
	// (the company will not hire outside it). A named timezone with no country
	// lock is only a conflict when the offset is more than a few hours off —
	// UTC+3 vs UTC+5 is not a conflict.
	if conflict, detail := regionLockConflict(prefs, vac, job); conflict {
		sig.RegionConflict = true
		sig.RegionDetail = detail
	} else if conflict, detail := timezoneOnlyConflict(prefs, job); conflict {
		sig.TimezoneConflict = true
		sig.TimezoneDetail = detail
	}

	// Check preferred industries
	for _, pref := range prefs.Industries.Preferred {
		prefName := strings.ToLower(strings.TrimSpace(pref.Name))
		for _, jobInd := range job.Industry {
			if prefName == jobInd {
				sig.PreferredIndustryHits = append(sig.PreferredIndustryHits, jobInd)
				break
			}
		}
	}

	return sig
}

// EligibilityFilter hard-disqualifies a vacancy.
//
// A required spoken language and a closed country list are the job's own constraints.
// They always exclude. A timezone gap never does: it lowers the score.
//
// Dealbreaker is only the user's hard no for two settings whose meaning is direct:
// an excluded industry, and a salary below the stated floor. Off means a score penalty.
func EligibilityFilter(prefs digest.UserPreferences, sig PreferenceSignals) (ok bool, reason string) {
	if prefs.Industries.Dealbreaker && sig.ExcludedIndustryHit != "" {
		return false, sig.ExcludedIndustryHit
	}
	if sig.LanguageMismatch != "" {
		return false, sig.LanguageMismatch
	}
	if prefs.Salary.Dealbreaker && sig.SalaryBelowAbsolute {
		return false, sig.SalaryDetail
	}
	if sig.RegionConflict {
		return false, sig.RegionDetail
	}
	return true, ""
}

// openRegionTerms mean the company is not locking candidates to a place.
var openRegionTerms = map[string]struct{}{
	"worldwide": {}, "anywhere": {}, "global": {}, "remote": {},
	"any": {}, "all": {}, "international": {}, "unrestricted": {},
}

// regionOffsets is the typical UTC offset span for a place name the extractor emits.
// Used only when the user set a timezone and not a region, so "US / Brazil only"
// can still be rejected for someone at UTC+5.
var regionOffsets = map[string][2]int{
	"united states": {-10, -4}, "usa": {-10, -4}, "us": {-10, -4}, "america": {-10, -4},
	"canada":        {-8, -3},
	"brazil":        {-5, -2},
	"latin america": {-8, -2}, "latam": {-8, -2}, "south america": {-5, -2},
	"mexico": {-8, -5},
	"europe": {-1, 3}, "eu": {-1, 3}, "european union": {-1, 3},
	"uk": {0, 1}, "united kingdom": {0, 1}, "britain": {0, 1},
	"germany": {1, 2}, "france": {1, 2}, "netherlands": {1, 2}, "spain": {1, 2}, "poland": {1, 2},
	"ukraine": {2, 3},
	"turkey":  {3, 3},
	"uae":     {4, 4}, "dubai": {4, 4},
	"india":     {5, 6},
	"singapore": {8, 8}, "china": {8, 8}, "japan": {9, 9}, "australia": {8, 11},
}

const timezoneSlackHours = 3

func regionLockConflict(prefs digest.UserPreferences, vac models.Vacancy, job digest.JobContext) (bool, string) {
	regions := closedRegions(job.EligibleRegions)
	// A remote listing's own location is where the company posted it, not a
	// residency rule. Keep a lock only when the model names somewhere else,
	// or when the posting itself says the applicant must be a resident.
	if remoteListing(vac) && regionsEchoLocation(regions, vac.Location) && !explicitResidency(vac) {
		regions = nil
	}
	if len(regions) == 0 && vac.Location != nil && !remoteListing(vac) {
		regions = closedRegions([]string{*vac.Location})
	}
	if len(regions) == 0 {
		return false, ""
	}

	userRegion := strings.ToLower(strings.TrimSpace(prefs.Location.Region.Value))
	if userRegion != "" {
		for _, r := range regions {
			if regionNamesMatch(userRegion, r) {
				return false, ""
			}
		}
		return true, "requires location: " + strings.Join(regions, ", ")
	}

	userOffset, ok := parseUTCOffset(prefs.Location.Timezone.Value)
	if !ok {
		return false, ""
	}
	for _, r := range regions {
		span, known := lookupRegionOffset(r)
		if !known {
			continue
		}
		if userOffset >= span[0] && userOffset <= span[1] {
			return false, ""
		}
	}
	// Every named region we recognize is outside the user's offset.
	// An unrecognized name is not treated as a conflict (extraction may be vague).
	recognized := 0
	for _, r := range regions {
		if _, known := lookupRegionOffset(r); known {
			recognized++
		}
	}
	if recognized == 0 {
		return false, ""
	}
	return true, "requires location: " + strings.Join(regions, ", ")
}

func timezoneOnlyConflict(prefs digest.UserPreferences, job digest.JobContext) (bool, string) {
	userOffset, ok := parseUTCOffset(prefs.Location.Timezone.Value)
	if !ok {
		return false, ""
	}
	jobOffset, ok := parseUTCOffset(job.TimezoneRequirement)
	if !ok {
		return false, ""
	}
	delta := userOffset - jobOffset
	if delta < 0 {
		delta = -delta
	}
	if delta <= timezoneSlackHours {
		return false, ""
	}
	return true, "timezone " + strings.TrimSpace(job.TimezoneRequirement)
}

func remoteListing(vac models.Vacancy) bool {
	return vac.Workplace != nil && strings.EqualFold(strings.TrimSpace(*vac.Workplace), "remote")
}

var residencyStatement = regexp.MustCompile(`(?i)\bresidents?\b`)

func explicitResidency(vac models.Vacancy) bool {
	if vac.Description == nil {
		return false
	}
	return residencyStatement.MatchString(*vac.Description)
}

// regionsEchoLocation reports that every named region is just the listing location.
func regionsEchoLocation(regions []string, location *string) bool {
	if len(regions) == 0 || location == nil {
		return false
	}
	loc := strings.ToLower(strings.TrimSpace(*location))
	if loc == "" {
		return false
	}
	for _, region := range regions {
		if region != loc && !strings.Contains(loc, region) && !strings.Contains(region, loc) {
			return false
		}
	}
	return true
}

func closedRegions(in []string) []string {
	var out []string
	for _, r := range in {
		r = strings.ToLower(strings.TrimSpace(r))
		if r == "" || r == "unknown" || r == "none" {
			continue
		}
		if _, open := openRegionTerms[r]; open {
			return nil
		}
		out = append(out, r)
	}
	return out
}

func regionNamesMatch(user, job string) bool {
	if user == job || strings.Contains(job, user) || strings.Contains(user, job) {
		return true
	}
	return false
}

func lookupRegionOffset(name string) ([2]int, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if span, ok := regionOffsets[name]; ok {
		return span, true
	}
	// Longest key wins so "latin america" doesn't collapse to "us"/"america".
	bestLen := 0
	var best [2]int
	found := false
	for key, span := range regionOffsets {
		if len(key) < 4 {
			continue
		}
		if strings.Contains(name, key) && len(key) > bestLen {
			best = span
			bestLen = len(key)
			found = true
		}
	}
	return best, found
}

// parseUTCOffset reads offsets like "utc+5", "UTC-3", "gmt+5:30", "cet".
// "none", "unknown", and empty are not offsets.
func parseUTCOffset(raw string) (int, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || s == "none" || s == "unknown" || s == "flexible" || s == "any" {
		return 0, false
	}
	switch s {
	case "cet", "bst":
		return 1, true
	case "eet":
		return 2, true
	case "pst", "pt":
		return -8, true
	case "mst":
		return -7, true
	case "cst", "ct":
		return -6, true
	case "est", "et":
		return -5, true
	}
	s = strings.ReplaceAll(s, " ", "")
	s = strings.TrimPrefix(s, "utc")
	s = strings.TrimPrefix(s, "gmt")
	if s == "" {
		return 0, false
	}
	sign := 1
	switch s[0] {
	case '+':
		s = s[1:]
	case '-':
		sign = -1
		s = s[1:]
	default:
		return 0, false
	}
	if s == "" {
		return 0, false
	}
	hours := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			break
		}
		hours = hours*10 + int(s[i]-'0')
		if i == len(s)-1 || (i+1 < len(s) && s[i+1] == ':') {
			if hours > 14 {
				return 0, false
			}
			return sign * hours, true
		}
	}
	if hours > 14 {
		return 0, false
	}
	return sign * hours, hours > 0 || strings.Contains(raw, "0")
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
	return VacancyPrefilterReason(cv, rv) == ""
}

// VacancyPrefilterReason reports why a listing is dropped before a paid extraction.
// An empty reason means the listing proceeds. The reason is a stable code, not CV text.
func VacancyPrefilterReason(cv digest.CVProfile, rv providers.RawVacancy) string {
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
			return "exclude_keyword"
		}
	}
	if len(cv.Search.MustHave) == 0 {
		return ""
	}
	for _, kw := range cv.Search.MustHave {
		if containsWord(text, strings.ToLower(kw)) {
			return ""
		}
	}
	return "missing_must_have"
}
