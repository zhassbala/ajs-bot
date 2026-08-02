package forms

// Field represents a normalized application form field.
type Field struct {
	ID       string   `json:"id"`
	Label    string   `json:"label"`
	Type     string   `json:"type"`
	Required bool     `json:"required"`
	Options  []Option `json:"options,omitempty"`
	Single   bool     `json:"single_option,omitempty"`
}

// Option is a multiple-choice option.
type Option struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}
