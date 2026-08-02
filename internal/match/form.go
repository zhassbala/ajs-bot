package match

import (
	"encoding/json"
	"strings"

	"cv-extractor/internal/forms"
)

// FormField aliases forms.Field for backward-compatible callers.
type FormField = forms.Field

// Option aliases forms.Option.
type Option = forms.Option

// TriageResult classifies a field as handled by the LLM or by deterministic rules.
type TriageResult struct {
	Field           forms.Field
	Kind            TriageKind
	Deterministic   string   // pre-filled answer if Kind == Deterministic
	SelectedOptions []string // pre-filled option values
}

type TriageKind string

const (
	TriageSkip          TriageKind = "skip"
	TriageDeterministic TriageKind = "deterministic"
	TriageLLM           TriageKind = "llm"
)

// Standard personal field IDs that are filled by the auto-applier or user profile.
var standardPersonalIDs = map[string]struct{}{
	"firstname": {},
	"lastname":  {},
	"email":     {},
	"phone":     {},
	"resume":    {},
}

// TriageFormFields classifies form fields for answer generation.
// TriageFormFields classifies form fields for answer generation.
// contactLinkedIn and contactGitHub are optional pre-filled values from the user profile.
func TriageFormFields(fields []forms.Field, contactLinkedIn, contactGitHub string) []TriageResult {
	var out []TriageResult
	for _, f := range fields {
		out = append(out, triageField(f, contactLinkedIn, contactGitHub))
	}
	return out
}

func triageField(f forms.Field, contactLinkedIn, contactGitHub string) TriageResult {
	ft := strings.ToLower(strings.TrimSpace(f.Type))
	fid := strings.ToLower(strings.TrimSpace(f.ID))

	// Skip file fields and standard personal fields.
	if ft == "file" {
		return TriageResult{Field: f, Kind: TriageSkip}
	}
	if _, ok := standardPersonalIDs[fid]; ok {
		return TriageResult{Field: f, Kind: TriageSkip}
	}
	if ft == "email" || ft == "phone" {
		return TriageResult{Field: f, Kind: TriageSkip}
	}

	// Deterministic fills for LinkedIn / GitHub URL questions.
	label := strings.ToLower(f.Label)
	if ft == "text" || ft == "paragraph" {
		if strings.Contains(label, "linkedin") && strings.TrimSpace(contactLinkedIn) != "" {
			return TriageResult{Field: f, Kind: TriageDeterministic, Deterministic: contactLinkedIn}
		}
		if strings.Contains(label, "github") && strings.TrimSpace(contactGitHub) != "" {
			return TriageResult{Field: f, Kind: TriageDeterministic, Deterministic: contactGitHub}
		}
	}

	// Everything else goes to the LLM.
	return TriageResult{Field: f, Kind: TriageLLM}
}

// ParseWorkableForm parses a Workable form response into a flat list of FormFields.
func ParseWorkableForm(raw json.RawMessage) ([]forms.Field, error) {
	var sections []struct {
		Name   string `json:"name"`
		Fields []struct {
			ID       string `json:"id"`
			Label    string `json:"label"`
			Type     string `json:"type"`
			Required bool   `json:"required"`
			Options  []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"options"`
			SingleOption bool `json:"singleOption"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(raw, &sections); err != nil {
		return nil, err
	}

	var out []forms.Field
	for _, sec := range sections {
		for _, f := range sec.Fields {
			field := forms.Field{
				ID:       f.ID,
				Label:    f.Label,
				Type:     f.Type,
				Required: f.Required,
				Single:   f.SingleOption,
			}
			for _, o := range f.Options {
				field.Options = append(field.Options, forms.Option{Name: o.Name, Value: o.Value})
			}
			out = append(out, field)
		}
	}
	return out, nil
}
