package digest

import (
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
