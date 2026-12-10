package digest

import (
	"strings"
)

// LanguagePreferences groups spoken language settings with a dealbreaker toggle.
type LanguagePreferences struct {
	Spoken      []SkillItem `json:"spoken"`      // e.g. english, german — LLM-extractable
	Dealbreaker bool        `json:"dealbreaker"` // ignored: a required language you do not speak always hides the job
}

// LocationPreferences groups region/timezone settings with a dealbreaker toggle.
type LocationPreferences struct {
	Region      ConfidentString `json:"region"`
	Timezone    ConfidentString `json:"timezone"`
	Dealbreaker bool            `json:"dealbreaker"` // ignored: a closed country list always hides, a timezone gap only lowers the score
}

// IndustryPreferences groups preferred and excluded industries with a dealbreaker toggle.
type IndustryPreferences struct {
	Preferred   []SkillItem `json:"preferred"`   // LLM-extractable from repeated work history
	Excluded    []string    `json:"excluded"`    // user-authored (e.g. "adult", "gambling")
	Dealbreaker bool        `json:"dealbreaker"` // default true
}

// SalaryPreference groups salary expectations with a dealbreaker toggle.
// TargetMinimum drives a scoring bonus ("ideally $5k+"),
// AbsoluteMinimum is the hard floor ("could go for $3.5k if other things are good").
// Comparisons only happen when the job posting states a number in a matching currency/period.
type SalaryPreference struct {
	Currency        string  `json:"currency"`         // e.g. "usd"; empty = skip comparisons
	Period          string  `json:"period"`           // "monthly" | "annual"
	TargetMinimum   float64 `json:"target_minimum"`   // e.g. 5000
	AbsoluteMinimum float64 `json:"absolute_minimum"` // e.g. 3500
	Dealbreaker     bool    `json:"dealbreaker"`      // default true: below AbsoluteMinimum hard-excludes
}

// ExtractedPreferences is the CV-derivable subset (LLM output during CV digest).
// Salary and excluded-industries are never LLM-extracted from a CV.
type ExtractedPreferences struct {
	SpokenLanguages     []SkillItem     `json:"spoken_languages"`
	Region              ConfidentString `json:"region"`
	Timezone            ConfidentString `json:"timezone"`
	PreferredIndustries []SkillItem     `json:"preferred_industries"`
}

// UserPreferences is the full persisted set stored on users.preferences.
type UserPreferences struct {
	Languages     LanguagePreferences `json:"languages"`
	Location      LocationPreferences `json:"location"`
	Industries    IndustryPreferences `json:"industries"`
	Salary        SalaryPreference    `json:"salary"`
	PersonalNotes string              `json:"personal_notes"`
}

// DefaultUserPreferences returns sane dealbreaker defaults for a brand-new user.
func DefaultUserPreferences() UserPreferences {
	return UserPreferences{
		Languages:  LanguagePreferences{Dealbreaker: true},
		Industries: IndustryPreferences{Dealbreaker: true},
		Salary:     SalaryPreference{Dealbreaker: true},
		// Location.Dealbreaker defaults false (zero value).
	}
}

// MergeExtractedPreferences merges extracted CV preferences into an existing user preferences,
// only filling fields that are currently empty on base (so re-uploading a CV never clobbers
// what the user already set manually). Salary, excluded industries, and dealbreaker flags
// are never touched by CV re-uploads.
func MergeExtractedPreferences(base UserPreferences, extracted ExtractedPreferences) UserPreferences {
	merged := base

	// Only fill if currently empty
	if len(merged.Languages.Spoken) == 0 {
		merged.Languages.Spoken = extracted.SpokenLanguages
	}

	if strings.TrimSpace(merged.Location.Region.Value) == "" {
		merged.Location.Region = extracted.Region
	}

	if strings.TrimSpace(merged.Location.Timezone.Value) == "" {
		merged.Location.Timezone = extracted.Timezone
	}

	if len(merged.Industries.Preferred) == 0 {
		merged.Industries.Preferred = extracted.PreferredIndustries
	}

	return merged
}

// MissingPreferenceFields returns human-readable labels of empty preference categories
// to prompt the user to fill them in.
func MissingPreferenceFields(p UserPreferences) []string {
	var missing []string

	if len(p.Languages.Spoken) == 0 {
		missing = append(missing, "spoken languages")
	}

	if strings.TrimSpace(p.Location.Region.Value) == "" &&
		strings.TrimSpace(p.Location.Timezone.Value) == "" {
		missing = append(missing, "location/timezone")
	}

	if len(p.Industries.Excluded) == 0 {
		missing = append(missing, "excluded industries")
	}

	if p.Salary.Currency == "" || p.Salary.AbsoluteMinimum == 0 {
		missing = append(missing, "salary expectations")
	}

	if strings.TrimSpace(p.PersonalNotes) == "" {
		missing = append(missing, "personal preferences")
	}

	return missing
}
