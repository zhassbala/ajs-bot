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
	TriageManual        TriageKind = "manual"
)

type FormContact struct {
	FirstName string
	LastName  string
	Email     string
	Phone     string
	LinkedIn  string
	GitHub    string
}

// TriageFormFields retains the contact-link contract for existing callers.
func TriageFormFields(fields []forms.Field, contactLinkedIn, contactGitHub string) []TriageResult {
	return TriageFormFieldsWithContact(fields, FormContact{LinkedIn: contactLinkedIn, GitHub: contactGitHub})
}

func TriageFormFieldsWithContact(fields []forms.Field, contact FormContact) []TriageResult {
	out := make([]TriageResult, 0, len(fields))
	for _, f := range fields {
		out = append(out, triageField(f, contact))
	}
	return out
}

func triageField(f forms.Field, contact FormContact) TriageResult {
	kind := strings.ToLower(strings.TrimSpace(f.Type))
	id := strings.ToLower(strings.TrimSpace(f.ID))
	label := strings.ToLower(strings.TrimSpace(f.Label))
	if kind == "file" || id == "resume" {
		return TriageResult{Field: f, Kind: TriageSkip}
	}

	var answer string
	switch {
	case id == "firstname" || id == "first_name" || label == "first name" || label == "given name":
		answer = contact.FirstName
	case id == "lastname" || id == "last_name" || label == "last name" || label == "family name":
		answer = contact.LastName
	case label == "full name":
		answer = strings.TrimSpace(contact.FirstName + " " + contact.LastName)
	case id == "email" || kind == "email" || label == "email address" || label == "email":
		answer = contact.Email
	case id == "phone" || kind == "phone" || label == "phone number":
		answer = contact.Phone
	case strings.Contains(label, "linkedin") || id == "linkedin":
		answer = contact.LinkedIn
	case strings.Contains(label, "github") || id == "github":
		answer = contact.GitHub
	default:
		return TriageResult{Field: f, Kind: TriageLLM}
	}
	if strings.TrimSpace(answer) == "" || len(f.Options) > 0 {
		return TriageResult{Field: f, Kind: TriageManual}
	}
	return TriageResult{Field: f, Kind: TriageDeterministic, Deterministic: answer}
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
