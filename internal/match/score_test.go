package match

import (
	"testing"

	"cv-extractor/internal/digest"
	"cv-extractor/internal/models"
)

func TestScore(t *testing.T) {
	cv := digest.CVProfile{
		Candidate: digest.Candidate{
			PrimaryRole: digest.ConfidentString{Value: "backend engineer"},
			Seniority:   digest.ConfidentString{Value: "senior"},
			Skills: digest.SkillCategories{
				Languages:  []digest.SkillItem{{Name: "go"}, {Name: "python"}},
				Databases:  []digest.SkillItem{{Name: "postgres"}},
				Frameworks: []digest.SkillItem{{Name: "gin"}},
			},
			Domains: []digest.SkillItem{{Name: "fintech"}},
		},
		Search: digest.SearchPrefs{
			MustHave: []string{"go"},
		},
	}

	vac := models.Vacancy{
		Title:          strPtr("Senior Go Engineer"),
		Company:        strPtr("FinCo"),
		Workplace:      strPtr("remote"),
		EmploymentType: strPtr("Full-time"),
	}
	job := digest.JobContext{
		RequiredStack: []string{"go", "postgres"},
		NiceStack:     []string{"gin"},
		Seniority:     "senior",
		Role:          "backend engineer",
		Industry:      []string{"fintech"},
	}

	prefs := digest.DefaultUserPreferences()
	sig := EvaluatePreferences(prefs, vac, job)
	score, bd := Score(cv, prefs, sig, vac, job)
	if score <= 0 || score > 100 {
		t.Fatalf("score out of range: %d", score)
	}
	if len(bd.RequiredMatches) == 0 {
		t.Fatal("expected required matches")
	}
	if !bd.SeniorityMatch {
		t.Fatal("expected seniority match")
	}
	if !bd.WorkplaceMatch {
		t.Fatal("expected workplace match")
	}
	if len(bd.DomainMatches) == 0 {
		t.Fatal("expected domain match")
	}
}

func TestScoreNoSubstringSkillMatch(t *testing.T) {
	cv := digest.CVProfile{
		Candidate: digest.Candidate{
			Skills: digest.SkillCategories{
				Languages: []digest.SkillItem{{Name: "go"}},
			},
		},
	}
	vac := models.Vacancy{Title: strPtr("Golang Engineer")}
	job := digest.JobContext{RequiredStack: []string{"golang"}}

	prefs := digest.DefaultUserPreferences()
	sig := EvaluatePreferences(prefs, vac, job)
	score, bd := Score(cv, prefs, sig, vac, job)
	if score < 0 || score > 100 {
		t.Fatalf("score out of range: %d", score)
	}
	if len(bd.RequiredMatches) != 0 {
		t.Fatalf("expected no required matches, got %v", bd.RequiredMatches)
	}
	if len(bd.RequiredMisses) != 1 || bd.RequiredMisses[0] != "golang" {
		t.Fatalf("expected required miss 'golang', got %v", bd.RequiredMisses)
	}
}

func TestRequiredCoveragePenalizesMisses(t *testing.T) {
	cv := digest.CVProfile{
		Candidate: digest.Candidate{
			Skills: digest.SkillCategories{Languages: []digest.SkillItem{{Name: "go"}}},
		},
	}
	prefs := digest.DefaultUserPreferences()
	full := digest.JobContext{RequiredStack: []string{"go"}}
	partial := digest.JobContext{RequiredStack: []string{"go", "java", "rust", "python", "kubernetes", "aws", "react", "typescript"}}
	vac := models.Vacancy{Title: strPtr("Engineer")}
	fullScore, _ := Score(cv, prefs, EvaluatePreferences(prefs, vac, full), vac, full)
	partialScore, partialBreakdown := Score(cv, prefs, EvaluatePreferences(prefs, vac, partial), vac, partial)
	if fullScore <= partialScore {
		t.Fatalf("one required hit should beat one hit of eight: full=%d partial=%d", fullScore, partialScore)
	}
	if len(partialBreakdown.RequiredMatches) != 1 || len(partialBreakdown.RequiredMisses) != 7 {
		t.Fatalf("coverage counts: matches=%v misses=%v", partialBreakdown.RequiredMatches, partialBreakdown.RequiredMisses)
	}
}

func TestMustHaveOnCVDoesNotRaiseScore(t *testing.T) {
	base := digest.CVProfile{
		Candidate: digest.Candidate{
			Skills: digest.SkillCategories{Languages: []digest.SkillItem{{Name: "go"}}},
		},
	}
	withMust := base
	withMust.Search.MustHave = []string{"go", "postgres", "kubernetes"}
	prefs := digest.DefaultUserPreferences()
	vac := models.Vacancy{Title: strPtr("Go Engineer"), Workplace: strPtr("remote")}
	job := digest.JobContext{RequiredStack: []string{"go"}}
	without, _ := Score(base, prefs, EvaluatePreferences(prefs, vac, job), vac, job)
	with, _ := Score(withMust, prefs, EvaluatePreferences(prefs, vac, job), vac, job)
	if without != with {
		t.Fatalf("must-have list changed the score from %d to %d", without, with)
	}
}

func TestAlternativeRequirementIsOneSlot(t *testing.T) {
	withReact := digest.CVProfile{Candidate: digest.Candidate{Skills: digest.SkillCategories{
		Languages: []digest.SkillItem{{Name: "c#"}, {Name: ".net"}, {Name: "react"}},
	}}}
	withoutReact := digest.CVProfile{Candidate: digest.Candidate{Skills: digest.SkillCategories{
		Languages: []digest.SkillItem{{Name: "c#"}, {Name: ".net"}},
	}}}
	job := digest.JobContext{RequiredStack: []string{"c#", ".net", "angular | react"}}
	prefs := digest.DefaultUserPreferences()
	vac := models.Vacancy{Title: strPtr("Fullstack")}
	_, hit := Score(withReact, prefs, EvaluatePreferences(prefs, vac, job), vac, job)
	if len(hit.RequiredMatches) != 3 || len(hit.RequiredMisses) != 0 {
		t.Fatalf("one of angular|react should close the requirement: matches=%v misses=%v", hit.RequiredMatches, hit.RequiredMisses)
	}
	_, miss := Score(withoutReact, prefs, EvaluatePreferences(prefs, vac, job), vac, job)
	if len(miss.RequiredMatches) != 2 || len(miss.RequiredMisses) != 1 || miss.RequiredMisses[0] != "angular | react" {
		t.Fatalf("missing both alternatives is one miss: matches=%v misses=%v", miss.RequiredMatches, miss.RequiredMisses)
	}
}

func TestSupportRoleDoesNotOutrankDeveloperMatch(t *testing.T) {
	cv := digest.CVProfile{Candidate: digest.Candidate{
		PrimaryRole: digest.ConfidentString{Value: "frontend engineer"},
		Skills: digest.SkillCategories{Languages: []digest.SkillItem{
			{Name: "sql"}, {Name: "react"}, {Name: "typescript"}, {Name: "javascript"},
		}},
	}}
	prefs := digest.DefaultUserPreferences()
	supportJob := digest.JobContext{
		Role:          "product support engineer",
		RequiredStack: []string{"sql"},
		NiceStack:     []string{"javascript | typescript | react | node"},
	}
	supportVac := models.Vacancy{Title: strPtr("Product Support Engineer"), Workplace: strPtr("remote"), EmploymentType: strPtr("Full-time")}
	devJob := digest.JobContext{Role: "frontend engineer", RequiredStack: []string{"react", "typescript"}}
	devVac := models.Vacancy{Title: strPtr("React Team Lead"), Workplace: strPtr("remote"), EmploymentType: strPtr("Full-time")}
	supportScore, supportBreakdown := Score(cv, prefs, EvaluatePreferences(prefs, supportVac, supportJob), supportVac, supportJob)
	devScore, _ := Score(cv, prefs, EvaluatePreferences(prefs, devVac, devJob), devVac, devJob)
	if supportScore >= devScore {
		t.Fatalf("support role outranks the stack match: support=%d dev=%d", supportScore, devScore)
	}
	if len(supportBreakdown.SoftPenalties) != 1 || supportBreakdown.SoftPenalties[0] != "support role" {
		t.Fatalf("penalty = %v", supportBreakdown.SoftPenalties)
	}
}

func TestGradeDoesNotChangeScore(t *testing.T) {
	skills := digest.SkillCategories{Languages: []digest.SkillItem{{Name: "react"}, {Name: "typescript"}}}
	middle := digest.CVProfile{Candidate: digest.Candidate{Seniority: digest.ConfidentString{Value: "middle"}, Skills: skills}}
	senior := digest.CVProfile{Candidate: digest.Candidate{Seniority: digest.ConfidentString{Value: "senior"}, Skills: skills}}
	prefs := digest.DefaultUserPreferences()
	vac := models.Vacancy{Title: strPtr("Senior Frontend Developer"), Workplace: strPtr("remote"), EmploymentType: strPtr("Full-time")}
	job := digest.JobContext{RequiredStack: []string{"react", "typescript"}, Seniority: "senior"}
	middleScore, middleBreakdown := Score(middle, prefs, EvaluatePreferences(prefs, vac, job), vac, job)
	seniorScore, seniorBreakdown := Score(senior, prefs, EvaluatePreferences(prefs, vac, job), vac, job)
	if middleScore != seniorScore {
		t.Fatalf("grade changed the score: middle=%d senior=%d", middleScore, seniorScore)
	}
	if middleBreakdown.SeniorityMatch || !seniorBreakdown.SeniorityMatch {
		t.Fatalf("seniority flag: middle=%v senior=%v", middleBreakdown.SeniorityMatch, seniorBreakdown.SeniorityMatch)
	}
}

func TestScoreNoOverlap(t *testing.T) {
	cv := digest.CVProfile{
		Candidate: digest.Candidate{
			Skills: digest.SkillCategories{
				Languages: []digest.SkillItem{{Name: "python"}},
			},
		},
		Search: digest.SearchPrefs{},
	}
	vac := models.Vacancy{Title: strPtr("Java Engineer")}
	job := digest.JobContext{RequiredStack: []string{"java"}}

	prefs := digest.DefaultUserPreferences()
	sig := EvaluatePreferences(prefs, vac, job)
	score, bd := Score(cv, prefs, sig, vac, job)
	if score < 0 || score > 100 {
		t.Fatalf("score out of range: %d", score)
	}
	if len(bd.RequiredMatches) != 0 {
		t.Fatal("expected no required matches")
	}
}

// TestPreferredIndustryBonus tests that preferred industries add a scoring bonus.
func TestPreferredIndustryBonus(t *testing.T) {
	cv := digest.CVProfile{
		Candidate: digest.Candidate{
			Skills: digest.SkillCategories{
				Languages: []digest.SkillItem{{Name: "go"}},
			},
		},
	}

	vac := models.Vacancy{Title: strPtr("Go Engineer")}
	job := digest.JobContext{
		RequiredStack: []string{"go"},
		Industry:      []string{"fintech"},
	}

	// Without preferred industry
	prefs1 := digest.DefaultUserPreferences()
	sig1 := EvaluatePreferences(prefs1, vac, job)
	score1, _ := Score(cv, prefs1, sig1, vac, job)

	// With preferred industry
	prefs2 := digest.DefaultUserPreferences()
	prefs2.Industries.Preferred = []digest.SkillItem{{Name: "fintech"}}
	sig2 := EvaluatePreferences(prefs2, vac, job)
	score2, _ := Score(cv, prefs2, sig2, vac, job)

	if score2 <= score1 {
		t.Fatalf("expected preferred industry bonus: score1=%d, score2=%d", score1, score2)
	}
}

// TestSalaryMeetsTargetBonus tests that salary meeting target adds a bonus.
func TestSalaryMeetsTargetBonus(t *testing.T) {
	cv := digest.CVProfile{
		Candidate: digest.Candidate{
			Skills: digest.SkillCategories{
				Languages: []digest.SkillItem{{Name: "go"}},
			},
		},
	}

	vac1 := models.Vacancy{Title: strPtr("Go Engineer")}
	vac2 := models.Vacancy{Title: strPtr("Go Engineer")}
	job1 := digest.JobContext{
		RequiredStack:  []string{"go"},
		SalaryMin:      3000,
		SalaryMax:      3500,
		SalaryCurrency: "usd",
		SalaryPeriod:   "monthly",
	}
	job2 := digest.JobContext{
		RequiredStack:  []string{"go"},
		SalaryMin:      5000,
		SalaryMax:      6000,
		SalaryCurrency: "usd",
		SalaryPeriod:   "monthly",
	}

	prefs := digest.DefaultUserPreferences()
	prefs.Salary = digest.SalaryPreference{
		Currency:        "usd",
		Period:          "monthly",
		TargetMinimum:   5000,
		AbsoluteMinimum: 3500,
	}

	sig1 := EvaluatePreferences(prefs, vac1, job1)
	score1, _ := Score(cv, prefs, sig1, vac1, job1)

	sig2 := EvaluatePreferences(prefs, vac2, job2)
	score2, _ := Score(cv, prefs, sig2, vac2, job2)

	if score2 <= score1 {
		t.Fatalf("expected salary target bonus: score1=%d, score2=%d", score1, score2)
	}
}
