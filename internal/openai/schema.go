package openai

import (
	"bytes"
	"encoding/json"
	"slices"
	"sort"
)

// schema represents the subset of Structured Outputs used by the application.
// The same contract is used to validate the response before decoding it.
type schema struct {
	Type                 string            `json:"type"`
	Properties           map[string]schema `json:"properties,omitempty"`
	Required             []string          `json:"required,omitempty"`
	AdditionalProperties *bool             `json:"additionalProperties,omitempty"`
	Items                *schema           `json:"items,omitempty"`
	Enum                 []string          `json:"enum,omitempty"`
	min                  *float64
	max                  *float64
}

func object(properties map[string]schema) schema {
	required := make([]string, 0, len(properties))
	for property := range properties {
		required = append(required, property)
	}
	sort.Strings(required)
	additional := false
	return schema{Type: "object", Properties: properties, Required: required, AdditionalProperties: &additional}
}

func list(items schema) schema { return schema{Type: "array", Items: &items} }

func enum(values ...string) schema { return schema{Type: "string", Enum: values} }

func bounded(kind string, low, high float64) schema {
	return schema{Type: kind, min: &low, max: &high}
}

var (
	textSchema       = schema{Type: "string"}
	textList         = list(textSchema)
	nonNegativeCount = bounded("integer", 0, 100)
	confidenceSchema = bounded("number", 0, 1)
)

func (s schema) valid(raw json.RawMessage) bool {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return false
	}
	switch s.Type {
	case "object":
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil || len(fields) != len(s.Required) {
			return false
		}
		for name, child := range s.Properties {
			value, ok := fields[name]
			if !ok || !child.valid(value) {
				return false
			}
		}
		return true
	case "array":
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil {
			return false
		}
		for _, item := range items {
			if !s.Items.valid(item) {
				return false
			}
		}
		return true
	case "string":
		var value string
		return json.Unmarshal(raw, &value) == nil && (len(s.Enum) == 0 || slices.Contains(s.Enum, value))
	case "integer":
		var value int
		return json.Unmarshal(raw, &value) == nil && s.inRange(float64(value))
	case "number":
		var value float64
		return json.Unmarshal(raw, &value) == nil && s.inRange(value)
	default:
		return false
	}
}

func (s schema) inRange(value float64) bool {
	return (s.min == nil || value >= *s.min) && (s.max == nil || value <= *s.max)
}
