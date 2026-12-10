package match

import (
	"encoding/json"
	"math"
	"strings"

	"cv-extractor/internal/digest"
	"cv-extractor/internal/models"
)

// Breakdown is the deterministic score decomposition.
type Breakdown struct {
	RequiredMatches       []string `json:"required_matches"`
	RequiredMisses        []string `json:"required_misses"`
	NiceMatches           []string `json:"nice_matches"`
	SeniorityMatch        bool     `json:"seniority_match"`
	DomainMatches         []string `json:"domain_matches"`
	DomainMisses          []string `json:"domain_misses"`
	WorkplaceMatch        bool     `json:"workplace_match"`
	EmploymentTypeMatch   bool     `json:"employment_type_match"`
	PreferredIndustryHits []string `json:"preferred_industry_hits,omitempty"`
	SalaryMeetsTarget     bool     `json:"salary_meets_target"`
	ExcludedReason        string   `json:"excluded_reason,omitempty"`
	SoftPenalties         []string `json:"soft_penalties,omitempty"`
}

const (
	requiredCoverageWeight  = 60
	niceMatchWeight         = 5
	domainMatchWeight       = 8
	workplaceWeight         = 5
	employmentWeight        = 3
	preferredIndustryWeight = 6
	salaryTargetBonus       = 8
	excludedIndustryPenalty = 10
	salaryAbsolutePenalty   = 8
	timezoneConflictPenalty = 30
	supportRolePenalty      = 30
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

	for s := range requiredSet {
		if requirementMet(cvSkills, s) {
			b.RequiredMatches = append(b.RequiredMatches, s)
		} else {
			b.RequiredMisses = append(b.RequiredMisses, s)
		}
	}
	reqScore := requiredCoverage(len(b.RequiredMatches), len(requiredSet))

	var niceScore int
	for _, s := range job.NiceStack {
		if requirementMet(cvSkills, s) {
			b.NiceMatches = append(b.NiceMatches, s)
			niceScore += niceMatchWeight
		}
	}

	// Grade labels are not comparable across companies. A middle profile applying
	// to a senior role is normal when the required skills match, so the label
	// is recorded and does not change the score.
	jobSeniority := strings.ToLower(strings.TrimSpace(job.Seniority))
	if cvSeniority != "" && jobSeniority != "" && (cvSeniority == jobSeniority || seniorityCompatible(cvSeniority, jobSeniority)) {
		b.SeniorityMatch = true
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
	if sig.SalaryBelowAbsolute && !prefs.Salary.Dealbreaker {
		softPenalties += salaryAbsolutePenalty
		b.SoftPenalties = append(b.SoftPenalties, "below salary floor")
	}
	// Country locks are excluded before scoring. A timezone gap only lowers the score.
	if sig.TimezoneConflict {
		softPenalties += timezoneConflictPenalty
		b.SoftPenalties = append(b.SoftPenalties, "timezone mismatch")
	}
	// A support posting can list one shared tool and take the whole 60-point pool.
	// For a developer profile that is a different job, so it cannot outrank a stack match.
	title := ""
	if vac.Title != nil {
		title = *vac.Title
	}
	if supportRoleForDeveloper(cv.Candidate.PrimaryRole.Value, title, job.Role) {
		softPenalties += supportRolePenalty
		b.SoftPenalties = append(b.SoftPenalties, "support role")
	}

	score := reqScore + niceScore + domainScore + workplaceScore + empScore + preferredScore - softPenalties
	if score < 0 {
		score = 0
	}
	if score > maxScore {
		score = maxScore
	}
	return score, b
}

func supportRoleForDeveloper(cvRole, title, jobRole string) bool {
	if !developerRole(cvRole) {
		return false
	}
	return supportPosting(title) || supportPosting(jobRole)
}

func developerRole(role string) bool {
	role = strings.ToLower(role)
	for _, marker := range []string{"developer", "engineer", "frontend", "front-end", "backend", "back-end", "fullstack", "full-stack", "full stack", "software"} {
		if strings.Contains(role, marker) {
			return true
		}
	}
	return false
}

func supportPosting(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	if text == "" {
		return false
	}
	for _, craft := range []string{"software engineer", "software developer", "frontend", "front-end", "backend", "back-end", "fullstack", "full-stack", "full stack", "developer"} {
		if strings.Contains(text, craft) {
			return false
		}
	}
	for _, marker := range []string{
		"product support", "customer support", "technical support", "application support",
		"it support", "help desk", "helpdesk", "service desk", "customer success",
		"support specialist", "support analyst", "desktop support", "support engineer",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func requiredCoverage(matched, total int) int {
	if total <= 0 || matched <= 0 {
		return 0
	}
	if matched > total {
		matched = total
	}
	return int(math.Round(float64(requiredCoverageWeight) * float64(matched) / float64(total)))
}

func requirementMet(skills []string, want string) bool {
	for _, alt := range strings.Split(want, "|") {
		if hasSkill(skills, strings.TrimSpace(alt)) {
			return true
		}
	}
	return false
}

func hasSkill(skills []string, want string) bool {
	want = strings.ToLower(strings.TrimSpace(want))
	if want == "" {
		return false
	}
	for _, skill := range skills {
		skill = strings.ToLower(strings.TrimSpace(skill))
		if skill == want || matchesKeyword(skill, want) {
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
