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
		RequiredStack: []string{"go"},
		SalaryMin:     3000,
		SalaryMax:     3500,
		SalaryCurrency: "usd",
		SalaryPeriod:  "monthly",
	}
	job2 := digest.JobContext{
		RequiredStack: []string{"go"},
		SalaryMin:     5000,
		SalaryMax:     6000,
		SalaryCurrency: "usd",
		SalaryPeriod:  "monthly",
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
