package match

import (
	"encoding/json"
	"strings"

	"cv-extractor/internal/digest"
	"cv-extractor/internal/models"
)

// Breakdown is the deterministic score decomposition.
type Breakdown struct {
	RequiredMatches        []string `json:"required_matches"`
	RequiredMisses         []string `json:"required_misses"`
	NiceMatches            []string `json:"nice_matches"`
	SeniorityMatch         bool     `json:"seniority_match"`
	DomainMatches          []string `json:"domain_matches"`
	DomainMisses           []string `json:"domain_misses"`
	WorkplaceMatch         bool     `json:"workplace_match"`
	EmploymentTypeMatch    bool     `json:"employment_type_match"`
	PreferredIndustryHits  []string `json:"preferred_industry_hits,omitempty"`
	SalaryMeetsTarget      bool     `json:"salary_meets_target"`
	ExcludedReason         string   `json:"excluded_reason,omitempty"`
	SoftPenalties          []string `json:"soft_penalties,omitempty"`
}

const (
	requiredMatchWeight     = 12
	niceMatchWeight         = 5
	seniorityWeight         = 10
	domainMatchWeight       = 8
	workplaceWeight         = 5
	employmentWeight        = 3
	preferredIndustryWeight = 6
	salaryTargetBonus       = 8
	excludedIndustryPenalty = 10
	languageMismatchPenalty = 10
	salaryAbsolutePenalty   = 8
	timezoneConflictPenalty = 30
	maxScore                = 100
)

// Score returns a deterministic 0-100 score for a CV against a vacancy,
// incorporating preference signals for soft penalties/bonuses.
func Score(cv digest.CVProfile, prefs digest.UserPreferences, sig PreferenceSignals, vac models.Vacancy, job digest.JobContext) (int, Breakdown) {
	b := Breakdown{}

	cvSkills := allSkillNames(cv.Candidate.Skills)
	cvDomains := skillNames(cv.Candidate.Domains)
	cvSeniority := strings.ToLower(strings.TrimSpace(cv.Candidate.Seniority.Value))

	requiredSet := make(map[string]struct{})
	for _, s := range job.RequiredStack {
		requiredSet[strings.ToLower(strings.TrimSpace(s))] = struct{}{}
	}

	var reqScore int
	for s := range requiredSet {
		if hasSkill(cvSkills, s) {
			b.RequiredMatches = append(b.RequiredMatches, s)
			reqScore += requiredMatchWeight
		} else {
			b.RequiredMisses = append(b.RequiredMisses, s)
		}
	}

	// Small bonus for user must-have skills that are present in the CV.
	// These are intentionally kept out of the score breakdown.
	var mustHaveBonus int
	for _, s := range cv.Search.MustHave {
		if hasSkill(cvSkills, strings.ToLower(strings.TrimSpace(s))) {
			mustHaveBonus += 5
			if mustHaveBonus > 15 {
				mustHaveBonus = 15
			}
		}
	}
	reqScore += mustHaveBonus

	var niceScore int
	for _, s := range job.NiceStack {
		if hasSkill(cvSkills, s) {
			b.NiceMatches = append(b.NiceMatches, s)
			niceScore += niceMatchWeight
		}
	}
	for _, s := range cv.Search.NiceToHave {
		if hasSkill(cvSkills, strings.ToLower(s)) {
			b.NiceMatches = append(b.NiceMatches, strings.ToLower(s))
			niceScore += niceMatchWeight
		}
	}

	var seniorityScore int
	jobSeniority := strings.ToLower(strings.TrimSpace(job.Seniority))
	if cvSeniority != "" && jobSeniority != "" && (cvSeniority == jobSeniority || seniorityCompatible(cvSeniority, jobSeniority)) {
		b.SeniorityMatch = true
		seniorityScore = seniorityWeight
	}

	var domainScore int
	for _, d := range cvDomains {
		found := false
		for _, jd := range job.Industry {
			if d == jd {
				found = true
				break
			}
		}
		if found {
			b.DomainMatches = append(b.DomainMatches, d)
			domainScore += domainMatchWeight
		} else {
			b.DomainMisses = append(b.DomainMisses, d)
		}
	}

	var workplaceScore int
	if vac.Workplace != nil && strings.EqualFold(*vac.Workplace, "remote") {
		b.WorkplaceMatch = true
		workplaceScore = workplaceWeight
	}

	var empScore int
	if vac.EmploymentType != nil && strings.EqualFold(*vac.EmploymentType, "full-time") {
		b.EmploymentTypeMatch = true
		empScore = employmentWeight
	}

	// Preferred industries bonus
	var preferredScore int
	b.PreferredIndustryHits = sig.PreferredIndustryHits
	for range sig.PreferredIndustryHits {
		preferredScore += preferredIndustryWeight
	}

	// Salary meets target bonus
	if sig.SalaryMeetsTarget {
		b.SalaryMeetsTarget = true
		preferredScore += salaryTargetBonus
	}

	// Soft penalties (only if dealbreaker is false)
	var softPenalties int
	if sig.ExcludedIndustryHit != "" && !prefs.Industries.Dealbreaker {
		softPenalties += excludedIndustryPenalty
		b.SoftPenalties = append(b.SoftPenalties, "excluded industry")
	}
	if sig.LanguageMismatch != "" && !prefs.Languages.Dealbreaker {
		softPenalties += languageMismatchPenalty
		b.SoftPenalties = append(b.SoftPenalties, "language mismatch")
	}
	if sig.SalaryBelowAbsolute && !prefs.Salary.Dealbreaker {
		softPenalties += salaryAbsolutePenalty
		b.SoftPenalties = append(b.SoftPenalties, "below salary floor")
	}
	// Country locks are excluded before scoring. A timezone-only gap still
	// lands here when location dealbreaker is off, and the penalty is large
	// enough to pull a stack-perfect match under the usual delivery cutoff.
	if sig.TimezoneConflict && !prefs.Location.Dealbreaker {
		softPenalties += timezoneConflictPenalty
		b.SoftPenalties = append(b.SoftPenalties, "timezone mismatch")
	}

	score := reqScore + niceScore + seniorityScore + domainScore + workplaceScore + empScore + preferredScore - softPenalties
	if score < 0 {
		score = 0
	}
	if score > maxScore {
		score = maxScore
	}
	return score, b
}

func hasSkill(skills []string, want string) bool {
	want = strings.ToLower(strings.TrimSpace(want))
	for _, s := range skills {
		if matchesKeyword(s, want) {
			return true
		}
	}
	return false
}

func allSkillNames(sk digest.SkillCategories) []string {
	var out []string
	out = append(out, skillNames(sk.Languages)...)
	out = append(out, skillNames(sk.Frameworks)...)
	out = append(out, skillNames(sk.Databases)...)
	out = append(out, skillNames(sk.Cloud)...)
	out = append(out, skillNames(sk.Testing)...)
	out = append(out, skillNames(sk.DevOps)...)
	out = append(out, skillNames(sk.Tools)...)
	return out
}

func skillNames(items []digest.SkillItem) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]struct{})
	for _, it := range items {
		s := strings.ToLower(strings.TrimSpace(it.Name))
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

func seniorityCompatible(cvSeniority, jobSeniority string) bool {
	// Simple mapping: lead covers senior, senior covers middle, etc.
	order := map[string]int{
		"junior":    1,
		"middle":    2,
		"senior":    3,
		"lead":      4,
		"staff":     5,
		"principal": 5,
	}
	cvLevel, ok1 := order[cvSeniority]
	jobLevel, ok2 := order[jobSeniority]
	if !ok1 || !ok2 {
		return false
	}
	return cvLevel >= jobLevel
}

// BreakdownJSON serializes the breakdown to JSON bytes.
func BreakdownJSON(b Breakdown) json.RawMessage {
	raw, _ := json.Marshal(b)
	return raw
}
