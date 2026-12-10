package openai

import (
	"strings"
	"unicode/utf8"
)

// cleanStack drops practices and umbrella topics and collapses aliases to the
// same form the CV prompt uses. A posting choice ("angular or react") stays one
// item, satisfied later by any alternative. Anything still odd is left in place
// so a miss log shows it.
func cleanStack(items []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, item := range items {
		for _, part := range expandStackItem(item) {
			if part == "" || seen[part] {
				continue
			}
			seen[part] = true
			out = append(out, part)
		}
	}
	return out
}

func subtractListed(items, covered []string) []string {
	have := map[string]bool{}
	for _, item := range covered {
		have[item] = true
		for _, alt := range strings.Split(item, "|") {
			have[strings.TrimSpace(alt)] = true
		}
	}
	var out []string
	for _, item := range items {
		if have[item] {
			continue
		}
		alts := strings.Split(item, "|")
		all := true
		for _, alt := range alts {
			if !have[strings.TrimSpace(alt)] {
				all = false
				break
			}
		}
		if all {
			continue
		}
		out = append(out, item)
	}
	return out
}

var skillAlias = map[string]string{
	"react.js": "react", "reactjs": "react", "react js": "react",
	"html5": "html", "html 5": "html",
	"css3": "css", "css 3": "css",
	"node.js": "node", "nodejs": "node", "node js": "node",
	"rest api": "rest", "rest apis": "rest", "restful api": "rest", "restful apis": "rest",
	".net core": ".net", "net core": ".net", "dotnet": ".net", "asp.net": ".net", "asp.net core": ".net",
	"es6": "javascript", "es6+": "javascript",
}

var junkSkills = []string{
	"accessibility", "web performance", "wcag", "responsive layout", "semantic html", "semantic html5",
	"bem", "solid", "dry", "agile", "scrum", "microservices", "distributed systems",
	"software architecture", "authentication", "authorization", "authorisation",
	"headless cms", "design systems", "design system", "component libraries", "component library",
}

func expandStackItem(item string) []string {
	item = strings.Trim(strings.ToLower(strings.TrimSpace(item)), ".;")
	if item == "" {
		return nil
	}
	if parts, ok := splitAND(item); ok {
		var out []string
		for _, part := range parts {
			out = append(out, expandChoice(part)...)
		}
		return out
	}
	return expandChoice(item)
}

func splitAND(item string) ([]string, bool) {
	if !strings.Contains(item, " and ") || strings.Contains(item, "|") {
		return nil, false
	}
	parts := splitList(item, " and ")
	if len(parts) < 2 {
		return nil, false
	}
	for _, part := range parts {
		if !choiceOrSkill(part) {
			return nil, false
		}
	}
	return parts, true
}

func choiceOrSkill(item string) bool {
	if strings.Contains(item, " or ") || strings.Contains(item, " and/or ") || strings.Contains(item, "|") {
		parts := orParts(item)
		if len(parts) < 2 {
			return false
		}
		for _, part := range parts {
			part = aliasSkill(part)
			if !skillLike(part) && !isJunkSkill(part) {
				return false
			}
		}
		return true
	}
	part := aliasSkill(item)
	return skillLike(part) || isJunkSkill(part)
}

func expandChoice(item string) []string {
	item = strings.TrimSpace(item)
	if strings.Contains(item, "|") || strings.Contains(item, " or ") || strings.Contains(item, " and/or ") {
		var kept []string
		seen := map[string]bool{}
		for _, part := range orParts(item) {
			part = aliasSkill(part)
			if part == "" || isJunkSkill(part) || !skillLike(part) || seen[part] {
				continue
			}
			seen[part] = true
			kept = append(kept, part)
		}
		if len(kept) >= 2 {
			return []string{strings.Join(kept, " | ")}
		}
		if len(kept) == 1 {
			return kept
		}
		return keepOne(item)
	}
	if strings.Contains(item, ",") {
		parts := splitList(item, ",")
		var kept []string
		for _, part := range parts {
			part = aliasSkill(part)
			if part == "" || isJunkSkill(part) {
				continue
			}
			if !skillLike(part) {
				return keepOne(item)
			}
			kept = append(kept, part)
		}
		if len(kept) >= 2 {
			return kept
		}
		if len(kept) == 1 {
			return kept
		}
	}
	return keepOne(item)
}

func keepOne(item string) []string {
	item = aliasSkill(item)
	if item == "" || isJunkSkill(item) {
		return nil
	}
	return []string{item}
}

func orParts(item string) []string {
	item = strings.ReplaceAll(item, " and/or ", " or ")
	item = strings.ReplaceAll(item, "|", " or ")
	item = strings.ReplaceAll(item, ",", " or ")
	return splitList(item, " or ")
}

func splitList(item, sep string) []string {
	raw := strings.Split(item, sep)
	out := make([]string, 0, len(raw))
	for _, part := range raw {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func aliasSkill(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Trim(s, " ;")
	if aliased, ok := skillAlias[s]; ok {
		return aliased
	}
	return s
}

func isJunkSkill(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, junk := range junkSkills {
		if s == junk || strings.HasPrefix(s, junk+" ") {
			return true
		}
	}
	return false
}

func skillLike(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || utf8.RuneCountInString(s) > 40 {
		return false
	}
	if strings.Contains(s, "similar") || strings.Contains(s, "e.g") || strings.Contains(s, "such as") {
		return false
	}
	switch s {
	case "similar", "etc", "other", "others", "either", "both", "eg":
		return false
	}
	words := strings.Fields(s)
	return len(words) >= 1 && len(words) <= 4
}
