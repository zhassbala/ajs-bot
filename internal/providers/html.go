package providers

import (
	"html"
	"regexp"
	"strings"
	"unicode/utf8"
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

var (
	brRE         = regexp.MustCompile(`(?i)<br\s*/?>`)
	blockEndRE   = regexp.MustCompile(`(?i)</(?:p|div|h[1-6]|tr|table|blockquote|section|article|ul|ol|li)>`)
	headingRE    = regexp.MustCompile(`(?i)<h[1-6][^>]*>`)
	liRE         = regexp.MustCompile(`(?i)<li[^>]*>`)
	strongParaRE = regexp.MustCompile(`(?i)<p[^>]*>\s*<(?:strong|b)[^>]*>(.*?)</(?:strong|b)>\s*</p>`)
	tagRE        = regexp.MustCompile(`<[^>]+>`)
)

// HTMLText keeps headings and list items on their own lines. StripHTML is the
// flat form used where a single line is enough.
func HTMLText(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	s = html.UnescapeString(s)
	s = strongParaRE.ReplaceAllString(s, "\n## $1\n")
	s = headingRE.ReplaceAllString(s, "\n## ")
	s = liRE.ReplaceAllString(s, "\n- ")
	s = brRE.ReplaceAllString(s, "\n")
	s = blockEndRE.ReplaceAllString(s, "\n")
	s = tagRE.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(whitespaceRE.ReplaceAllString(line, " "))
		if strings.HasPrefix(line, "## ") && utf8.RuneCountInString(line) > 100 {
			line = strings.TrimSpace(strings.TrimPrefix(line, "## "))
		}
		if line == "" {
			continue
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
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
