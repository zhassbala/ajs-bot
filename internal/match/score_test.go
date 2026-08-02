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

	score, bd := Score(cv, vac, job)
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

	score, bd := Score(cv, vac, job)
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

	score, bd := Score(cv, vac, job)
	if score < 0 || score > 100 {
		t.Fatalf("score out of range: %d", score)
	}
	if len(bd.RequiredMatches) != 0 {
		t.Fatal("expected no required matches")
	}
}
