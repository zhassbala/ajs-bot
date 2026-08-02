package match

import (
	"testing"

	"cv-extractor/internal/digest"
	"cv-extractor/internal/models"
	"cv-extractor/internal/providers"
)

func TestRuleFilter(t *testing.T) {
	mustHave := []string{"go", "postgres"}
	exclude := []string{"php", "wordpress"}
	desc := "We are hiring a Go backend engineer with postgres experience"
	phpDesc := "We need a php wordpress developer"

	cv := digest.CVProfile{
		Search: digest.SearchPrefs{
			MustHave:        mustHave,
			ExcludeKeywords: exclude,
		},
	}

	cases := []struct {
		name string
		vac  models.Vacancy
		job  digest.JobContext
		want bool
	}{
		{
			name: "passes must-have",
			vac:  models.Vacancy{Description: strPtr(desc)},
			job:  digest.JobContext{},
			want: true,
		},
		{
			name: "fails exclude",
			vac:  models.Vacancy{Description: strPtr(phpDesc)},
			job:  digest.JobContext{},
			want: false,
		},
		{
			name: "fails no must-have",
			vac:  models.Vacancy{Description: strPtr("Java spring developer needed")},
			job:  digest.JobContext{},
			want: false,
		},
		{
			name: "must-have in job context",
			vac:  models.Vacancy{Description: strPtr("backend engineer")},
			job:  digest.JobContext{RequiredStack: []string{"go"}},
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RuleFilter(cv, tc.vac, tc.job)
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRawVacancyFilter(t *testing.T) {
	cv := digest.CVProfile{
		Search: digest.SearchPrefs{
			MustHave:        []string{"go"},
			ExcludeKeywords: []string{"php"},
		},
	}

	cases := []struct {
		name string
		rv   providers.RawVacancy
		want bool
	}{
		{
			name: "passes",
			rv:   providers.RawVacancy{Description: strPtr("Go developer")},
			want: true,
		},
		{
			name: "exclude",
			rv:   providers.RawVacancy{Description: strPtr("PHP developer")},
			want: false,
		},
		{
			name: "no must-have",
			rv:   providers.RawVacancy{Description: strPtr("Java developer")},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RawVacancyFilter(cv, tc.rv)
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRuleFilterWholeWord(t *testing.T) {
	excludeCV := digest.CVProfile{
		Search: digest.SearchPrefs{
			ExcludeKeywords: []string{"go"},
		},
	}
	mustHaveCV := digest.CVProfile{
		Search: digest.SearchPrefs{
			MustHave: []string{"go"},
		},
	}

	cases := []struct {
		name string
		cv   digest.CVProfile
		vac  models.Vacancy
		job  digest.JobContext
		want bool
	}{
		{
			name: "excluded single token does not match substring",
			cv:   excludeCV,
			vac:  models.Vacancy{Description: strPtr("We are hiring a Golang developer at Google")},
			job:  digest.JobContext{},
			want: true,
		},
		{
			name: "excluded token matches exact word",
			cv:   excludeCV,
			vac:  models.Vacancy{Description: strPtr("We need a Go engineer")},
			job:  digest.JobContext{},
			want: false,
		},
		{
			name: "must-have single token does not match substring",
			cv:   mustHaveCV,
			vac:  models.Vacancy{Description: strPtr("We are hiring a Golang developer")},
			job:  digest.JobContext{},
			want: false,
		},
		{
			name: "must-have token matches exact word",
			cv:   mustHaveCV,
			vac:  models.Vacancy{Description: strPtr("We need a Go engineer")},
			job:  digest.JobContext{},
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RuleFilter(tc.cv, tc.vac, tc.job)
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func strPtr(s string) *string { return &s }
