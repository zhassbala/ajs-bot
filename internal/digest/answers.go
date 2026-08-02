package digest

import (
	"encoding/json"
	"fmt"
	"strings"

	"cv-extractor/internal/forms"
)

// AnswerKind classifies whether an answer was generated or needs user input.
type AnswerKind string

const (
	AnswerKindAnswered       AnswerKind = "answered"
	AnswerKindNeedsUserInput AnswerKind = "needs_user_input"
)

// FormAnswer is a single generated answer for a form field.
type FormAnswer struct {
	FieldID         string     `json:"field_id"`
	Answer          string     `json:"answer"`
	SelectedOptions []string   `json:"selected_options,omitempty"`
	Kind            AnswerKind `json:"kind"`
}

const answersSystemPrompt = `You are filling a job application form using only facts from the candidate's CV and the job description.
For each field, return an answer string. For multiple-choice fields, also return selected option values from the provided options list.
If the answer is not in the CV or job description (e.g. current salary, notice period, salary expectations), you MUST return kind="needs_user_input" and leave answer empty.
For cover-letter / motivation paragraphs, write a concise, tailored paragraph from the CV and job facts.
Output raw JSON only. No markdown, no conversational text.

Return a JSON array of objects, one per field, matching the schema below.

Schema per field:
{ "field_id": "string", "answer": "string", "selected_options": ["string"], "kind": "answered|needs_user_input" }` + "\n\n" +
	`Hard rules:
1. Only answer from the provided CV context and job context.
2. If the question asks for something not in the CV (salary, notice period, references, work authorization, expected salary), return kind="needs_user_input".
3. For "multiple" fields, selected_options must be values from the provided options array.
4. For boolean fields, answer should be "true" or "false" only when clearly stated; otherwise needs_user_input.`

// GenerateAnswers produces FormAnswer values for triaged form fields.
func GenerateAnswers(cvContext CVProfile, jobContext JobContext, fields []forms.Field, model, apiURL string) ([]FormAnswer, []byte, error) {
	if len(fields) == 0 {
		return nil, []byte("[]"), nil
	}

	prompt := buildAnswersPrompt(cvContext, jobContext, fields)
	schema := answersSchema(fields)

	raw, err := CallOllama(answersSystemPrompt, prompt, schema, model, apiURL)
	if err != nil {
		return nil, nil, err
	}

	var answers []FormAnswer
	if err := json.Unmarshal([]byte(raw), &answers); err != nil {
		return nil, nil, fmt.Errorf("invalid answers JSON: %w\nraw: %s", err, raw)
	}

	answers = validateAnswers(answers, fields)
	pretty, err := json.Marshal(answers)
	if err != nil {
		return nil, nil, err
	}
	return answers, pretty, nil
}

func buildAnswersPrompt(cvContext CVProfile, jobContext JobContext, fields []forms.Field) string {
	var b strings.Builder
	cvJSON, _ := json.Marshal(cvContext)
	jobJSON, _ := json.Marshal(jobContext)
	fmt.Fprintf(&b, "CV context:\n%s\n\nJob context:\n%s\n\nForm fields to answer:\n", cvJSON, jobJSON)
	for _, f := range fields {
		fmt.Fprintf(&b, "- id=%s type=%s required=%t label=%s", f.ID, f.Type, f.Required, f.Label)
		if len(f.Options) > 0 {
			var opts []string
			for _, o := range f.Options {
				opts = append(opts, fmt.Sprintf("%s=%s", o.Value, o.Name))
			}
			fmt.Fprintf(&b, " options=[%s]", strings.Join(opts, ", "))
		}
		b.WriteString("\n")
	}
	return b.String()
}

func answersSchema(fields []forms.Field) map[string]any {
	itemSchema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"field_id":         map[string]any{"type": "string"},
			"answer":           map[string]any{"type": "string"},
			"selected_options": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"kind":             map[string]any{"type": "string", "enum": []string{"answered", "needs_user_input"}},
		},
		"required": []string{"field_id", "answer", "kind"},
	}
	return map[string]any{
		"type":  "array",
		"items": itemSchema,
	}
}

func validateAnswers(answers []FormAnswer, fields []forms.Field) []FormAnswer {
	fieldMap := make(map[string]forms.Field, len(fields))
	for _, f := range fields {
		fieldMap[f.ID] = f
	}

	out := make([]FormAnswer, 0, len(answers))
	for _, a := range answers {
		f, ok := fieldMap[a.FieldID]
		if !ok {
			continue
		}
		if a.Kind != AnswerKindAnswered && a.Kind != AnswerKindNeedsUserInput {
			a.Kind = AnswerKindNeedsUserInput
		}
		if a.Kind == AnswerKindAnswered {
			if len(f.Options) > 0 && len(a.SelectedOptions) > 0 {
				valid := make(map[string]struct{}, len(f.Options))
				for _, o := range f.Options {
					valid[o.Value] = struct{}{}
				}
				var kept []string
				for _, sel := range a.SelectedOptions {
					if _, ok := valid[sel]; ok {
						kept = append(kept, sel)
					}
				}
				a.SelectedOptions = kept
				if len(a.SelectedOptions) == 0 && f.Required {
					a.Kind = AnswerKindNeedsUserInput
				}
			}
			if strings.TrimSpace(a.Answer) == "" && len(a.SelectedOptions) == 0 && f.Required {
				a.Kind = AnswerKindNeedsUserInput
			}
		}
		out = append(out, a)
	}
	return out
}

// RenderAnswers formats generated answers as a Telegram-friendly HTML string with <pre> blocks.
func RenderAnswers(answers []FormAnswer, fields []forms.Field) string {
	if len(answers) == 0 {
		return ""
	}

	fieldMap := make(map[string]forms.Field, len(fields))
	for _, f := range fields {
		fieldMap[f.ID] = f
	}
	var answered []FormAnswer
	var needs []FormAnswer
	for _, a := range answers {
		if a.Kind == AnswerKindNeedsUserInput {
			needs = append(needs, a)
		} else {
			answered = append(answered, a)
		}
	}

	var b strings.Builder
	if len(answered) > 0 {
		b.WriteString("<b>Prepared answers</b>\n\n")
		for _, a := range answered {
			label := "Question"
			if f, ok := fieldMap[a.FieldID]; ok && f.Label != "" {
				label = f.Label
			}
			fmt.Fprintf(&b, "<b>%s</b>\n", esc(label))
			if len(a.SelectedOptions) > 0 {
				fmt.Fprintf(&b, "<pre>%s</pre>\n\n", esc(strings.Join(a.SelectedOptions, ", ")))
			} else {
				fmt.Fprintf(&b, "<pre>%s</pre>\n\n", esc(a.Answer))
			}
		}
	}
	if len(needs) > 0 {
		b.WriteString("<b>Answer yourself</b>\n\n")
		for _, a := range needs {
			label := "Question"
			if f, ok := fieldMap[a.FieldID]; ok && f.Label != "" {
				label = f.Label
			}
			fmt.Fprintf(&b, "• %s\n", esc(label))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
