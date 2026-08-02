package providers

import (
	"html"
	"regexp"
	"strings"
)

var whitespaceRE = regexp.MustCompile(`\s+`)

// StripHTML removes HTML tags and decodes entities, then collapses whitespace.
func StripHTML(s string) string {
	d := html.UnescapeString(s)
	d = stripTags(d)
	d = whitespaceRE.ReplaceAllString(d, " ")
	return strings.TrimSpace(d)
}

func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// CollapseWhitespace normalizes runs of whitespace to a single space and trims.
func CollapseWhitespace(s string) string {
	s = whitespaceRE.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// TruncateText truncates a string to max runes, adding an ellipsis if truncated.
func TruncateText(s string, max int) string {
	if max <= 0 {
		return s
	}
	var runes []rune
	for _, r := range s {
		runes = append(runes, r)
		if len(runes) >= max {
			break
		}
	}
	if len(runes) == max && len([]rune(s)) > max {
		return string(runes[:max-1]) + "…"
	}
	return s
}
