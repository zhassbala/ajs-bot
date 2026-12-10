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

func TestMustHaveChoiceIsNotALiteralPhrase(t *testing.T) {
	cv := digest.CVProfile{Search: digest.SearchPrefs{
		MustHave: []string{"frontend engineering", "javascript or typescript", "react or vue"},
	}}
	reactJob := providers.RawVacancy{
		Title:       strPtr("Senior Frontend Developer"),
		Description: strPtr("Strong React and TypeScript skills. HTML and CSS."),
	}
	if reason := VacancyPrefilterReason(cv, reactJob); reason != "" {
		t.Fatalf("react posting dropped: %s", reason)
	}
	vueJob := providers.RawVacancy{Description: strPtr("We build interfaces with Vue.")}
	if reason := VacancyPrefilterReason(cv, vueJob); reason != "" {
		t.Fatalf("vue posting dropped: %s", reason)
	}
	other := providers.RawVacancy{Description: strPtr("Java spring developer needed")}
	if reason := VacancyPrefilterReason(cv, other); reason != "missing_must_have" {
		t.Fatalf("unrelated posting reason = %q", reason)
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

// TestEvaluatePreferences tests preference signal evaluation.
func TestEvaluatePreferences(t *testing.T) {
	cases := []struct {
		name       string
		prefs      digest.UserPreferences
		vac        models.Vacancy
		job        digest.JobContext
		wantExcl   bool
		wantLang   bool
		wantSalary bool
	}{
		{
			name: "excluded industry keyword match",
			prefs: digest.UserPreferences{
				Industries: digest.IndustryPreferences{
					Excluded: []string{"adult", "gambling"},
				},
			},
			vac: models.Vacancy{
				Description: strPtr("Online gambling platform"),
			},
			job:      digest.JobContext{},
			wantExcl: true,
		},
		{
			name: "excluded industry by sensitive category",
			prefs: digest.UserPreferences{
				Industries: digest.IndustryPreferences{
					Excluded: []string{"adult_content"},
				},
			},
			vac: models.Vacancy{},
			job: digest.JobContext{
				SensitiveCategories: []string{"adult_content"},
			},
			wantExcl: true,
		},
		{
			name: "language mismatch",
			prefs: digest.UserPreferences{
				Languages: digest.LanguagePreferences{
					Spoken: []digest.SkillItem{{Name: "english"}},
				},
			},
			vac: models.Vacancy{},
			job: digest.JobContext{
				RequiredLanguages: []string{"german"},
			},
			wantLang: true,
		},
		{
			name: "language match",
			prefs: digest.UserPreferences{
				Languages: digest.LanguagePreferences{
					Spoken: []digest.SkillItem{{Name: "english"}, {Name: "german"}},
				},
			},
			vac: models.Vacancy{},
			job: digest.JobContext{
				RequiredLanguages: []string{"german"},
			},
			wantLang: false,
		},
		{
			name: "salary below absolute minimum",
			prefs: digest.UserPreferences{
				Salary: digest.SalaryPreference{
					Currency:        "usd",
					Period:          "monthly",
					AbsoluteMinimum: 3500,
				},
			},
			vac: models.Vacancy{},
			job: digest.JobContext{
				SalaryMin:      2000,
				SalaryMax:      3000,
				SalaryCurrency: "usd",
				SalaryPeriod:   "monthly",
			},
			wantSalary: true,
		},
		{
			name: "salary meets absolute minimum",
			prefs: digest.UserPreferences{
				Salary: digest.SalaryPreference{
					Currency:        "usd",
					Period:          "monthly",
					AbsoluteMinimum: 3000,
				},
			},
			vac: models.Vacancy{},
			job: digest.JobContext{
				SalaryMin:      3500,
				SalaryMax:      4500,
				SalaryCurrency: "usd",
				SalaryPeriod:   "monthly",
			},
			wantSalary: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sig := EvaluatePreferences(tc.prefs, tc.vac, tc.job)
			if (sig.ExcludedIndustryHit != "") != tc.wantExcl {
				t.Fatalf("excluded industry hit: got %v, want %v", sig.ExcludedIndustryHit != "", tc.wantExcl)
			}
			if (sig.LanguageMismatch != "") != tc.wantLang {
				t.Fatalf("language mismatch: got %v, want %v", sig.LanguageMismatch != "", tc.wantLang)
			}
			if sig.SalaryBelowAbsolute != tc.wantSalary {
				t.Fatalf("salary below absolute: got %v, want %v", sig.SalaryBelowAbsolute, tc.wantSalary)
			}
		})
	}
}

func TestLocationAndLanguageConstraints(t *testing.T) {
	utc5 := digest.UserPreferences{
		Location: digest.LocationPreferences{
			Timezone:    digest.ConfidentString{Value: "utc+5"},
			Dealbreaker: false,
		},
		Languages: digest.LanguagePreferences{
			Spoken:      []digest.SkillItem{{Name: "english"}, {Name: "russian"}},
			Dealbreaker: false,
		},
	}

	usBrazil := digest.JobContext{EligibleRegions: []string{"united states", "brazil", "latin america"}}
	sig := EvaluatePreferences(utc5, models.Vacancy{}, usBrazil)
	if !sig.RegionConflict {
		t.Fatal("expected country lock for US/Brazil against utc+5")
	}
	if ok, reason := EligibilityFilter(utc5, sig); ok {
		t.Fatalf("country lock should exclude with dealbreaker off, reason=%q", reason)
	}

	nearTZ := digest.JobContext{TimezoneRequirement: "utc+3"}
	sig = EvaluatePreferences(utc5, models.Vacancy{}, nearTZ)
	if sig.RegionConflict || sig.TimezoneConflict {
		t.Fatalf("utc+3 with no country lock should not conflict with utc+5: %+v", sig)
	}
	if ok, _ := EligibilityFilter(utc5, sig); !ok {
		t.Fatal("utc+3 unrestricted job should stay eligible")
	}

	farTZ := digest.JobContext{TimezoneRequirement: "est"}
	sig = EvaluatePreferences(utc5, models.Vacancy{}, farTZ)
	if sig.RegionConflict || !sig.TimezoneConflict {
		t.Fatalf("est should be a timezone-only conflict: %+v", sig)
	}
	if ok, _ := EligibilityFilter(utc5, sig); !ok {
		t.Fatal("timezone-only gap should stay eligible when dealbreaker is off")
	}

	remoteSpain := models.Vacancy{Workplace: strPtr("remote"), Location: strPtr("Spain")}
	sig = EvaluatePreferences(digest.UserPreferences{
		Location: digest.LocationPreferences{Region: digest.ConfidentString{Value: "Almaty, Kazakhstan", Confidence: 1}},
	}, remoteSpain, digest.JobContext{EligibleRegions: []string{"spain"}})
	if sig.RegionConflict {
		t.Fatal("remote listing location should not be a residency lock")
	}

	greekOnly := models.Vacancy{
		Workplace:   strPtr("remote"),
		Location:    strPtr("Athens, Greece"),
		Description: strPtr("Applicants must be currently resident in Greece."),
	}
	sig = EvaluatePreferences(digest.UserPreferences{
		Location: digest.LocationPreferences{Region: digest.ConfidentString{Value: "Almaty, Kazakhstan", Confidence: 1}},
	}, greekOnly, digest.JobContext{EligibleRegions: []string{"greece"}})
	if !sig.RegionConflict {
		t.Fatal("explicit Greek residency on a remote listing should stay locked")
	}
	if ok, _ := EligibilityFilter(digest.UserPreferences{
		Location: digest.LocationPreferences{Region: digest.ConfidentString{Value: "Almaty, Kazakhstan", Confidence: 1}},
	}, sig); ok {
		t.Fatal("explicit residency should exclude")
	}

	onsiteSpain := models.Vacancy{Workplace: strPtr("on-site"), Location: strPtr("Spain")}
	sig = EvaluatePreferences(digest.UserPreferences{
		Location: digest.LocationPreferences{Region: digest.ConfidentString{Value: "Almaty, Kazakhstan", Confidence: 1}},
	}, onsiteSpain, digest.JobContext{EligibleRegions: []string{"spain"}})
	if !sig.RegionConflict {
		t.Fatal("on-site country should stay a residency lock")
	}

	remoteUSCanada := models.Vacancy{Workplace: strPtr("remote"), Location: strPtr("United States")}
	sig = EvaluatePreferences(utc5, remoteUSCanada, digest.JobContext{EligibleRegions: []string{"united states", "canada"}})
	if !sig.RegionConflict {
		t.Fatal("remote role limited to extra countries should stay locked")
	}

	ukrainian := digest.JobContext{RequiredLanguages: []string{"ukrainian"}}
	sig = EvaluatePreferences(utc5, models.Vacancy{}, ukrainian)
	if sig.LanguageMismatch == "" {
		t.Fatal("expected ukrainian requirement to mismatch english/russian")
	}
	if ok, _ := EligibilityFilter(utc5, sig); ok {
		t.Fatal("required language should exclude with dealbreaker off")
	}
}

// TestEligibilityFilter tests hard eligibility filtering based on dealbreakers.
func TestEligibilityFilter(t *testing.T) {
	cases := []struct {
		name         string
		prefs        digest.UserPreferences
		sig          PreferenceSignals
		wantEligible bool
	}{
		{
			name: "dealbreaker true, excluded hit → ineligible",
			prefs: digest.UserPreferences{
				Industries: digest.IndustryPreferences{Dealbreaker: true},
			},
			sig:          PreferenceSignals{ExcludedIndustryHit: "adult"},
			wantEligible: false,
		},
		{
			name: "dealbreaker false, excluded hit → eligible (soft penalty instead)",
			prefs: digest.UserPreferences{
				Industries: digest.IndustryPreferences{Dealbreaker: false},
			},
			sig:          PreferenceSignals{ExcludedIndustryHit: "adult"},
			wantEligible: true,
		},
		{
			name: "required language excludes even with dealbreaker off",
			prefs: digest.UserPreferences{
				Languages: digest.LanguagePreferences{Dealbreaker: false},
			},
			sig:          PreferenceSignals{LanguageMismatch: "requires ukrainian"},
			wantEligible: false,
		},
		{
			name: "country lock excludes even with dealbreaker off",
			prefs: digest.UserPreferences{
				Location: digest.LocationPreferences{Dealbreaker: false},
			},
			sig:          PreferenceSignals{RegionConflict: true, RegionDetail: "requires location: united states"},
			wantEligible: false,
		},
		{
			name: "timezone-only gap is eligible when dealbreaker is off",
			prefs: digest.UserPreferences{
				Location: digest.LocationPreferences{Dealbreaker: false},
			},
			sig:          PreferenceSignals{TimezoneConflict: true, TimezoneDetail: "timezone utc-5"},
			wantEligible: true,
		},
		{
			name: "timezone-only gap stays eligible even if an old location dealbreaker is set",
			prefs: digest.UserPreferences{
				Location: digest.LocationPreferences{Dealbreaker: true},
			},
			sig:          PreferenceSignals{TimezoneConflict: true, TimezoneDetail: "timezone utc-5"},
			wantEligible: true,
		},
		{
			name: "dealbreaker true, salary below absolute → ineligible",
			prefs: digest.UserPreferences{
				Salary: digest.SalaryPreference{Dealbreaker: true},
			},
			sig:          PreferenceSignals{SalaryBelowAbsolute: true},
			wantEligible: false,
		},
		{
			name: "no violations → eligible",
			prefs: digest.UserPreferences{
				Industries: digest.IndustryPreferences{Dealbreaker: true},
				Languages:  digest.LanguagePreferences{Dealbreaker: true},
				Salary:     digest.SalaryPreference{Dealbreaker: true},
			},
			sig:          PreferenceSignals{},
			wantEligible: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, _ := EligibilityFilter(tc.prefs, tc.sig)
			if ok != tc.wantEligible {
				t.Fatalf("eligibility: got %v, want %v", ok, tc.wantEligible)
			}
		})
	}
}

// TestMergeExtractedPreferences tests that merge doesn't overwrite existing user data.
func TestMergeExtractedPreferences(t *testing.T) {
	base := digest.UserPreferences{
		Languages: digest.LanguagePreferences{
			Spoken: []digest.SkillItem{{Name: "english"}},
		},
		Salary: digest.SalaryPreference{
			Currency:        "usd",
			AbsoluteMinimum: 3500,
			Dealbreaker:     true,
		},
	}

	extracted := digest.ExtractedPreferences{
		SpokenLanguages:     []digest.SkillItem{{Name: "german"}},
		PreferredIndustries: []digest.SkillItem{{Name: "fintech"}},
	}

	merged := digest.MergeExtractedPreferences(base, extracted)

	// Base spoken languages should NOT be overwritten
	if len(merged.Languages.Spoken) != 1 || merged.Languages.Spoken[0].Name != "english" {
		t.Fatalf("base languages overwritten: got %v", merged.Languages.Spoken)
	}

	// Salary and dealbreaker should be unchanged
	if merged.Salary.Currency != "usd" || merged.Salary.AbsoluteMinimum != 3500 {
		t.Fatalf("salary overwritten")
	}

	// Preferred industries should be filled (was empty)
	if len(merged.Industries.Preferred) != 1 || merged.Industries.Preferred[0].Name != "fintech" {
		t.Fatalf("preferred industries not merged")
	}
}
