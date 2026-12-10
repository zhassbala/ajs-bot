package providers

import (
	"encoding/json"
	"strings"
	"unicode/utf8"
)

const (
	// ModelPostingLimit is the vacancy text sent to one job-context call.
	ModelPostingLimit = 6000
	// StoredPostingLimit is how much structured posting text we keep on the vacancy.
	// The model call fits that text again, dropping the overview before requirements.
	StoredPostingLimit = 12000
)

type sectionKind int

const (
	kindOverview sectionKind = iota
	kindDuties
	kindStack
	kindNice
	kindTail
	kindPreamble
	kindRequired
	kindRequirementsField
)

type section struct {
	heading string
	lines   []string
	kind    sectionKind
}

// FitPosting turns the raw HTML description and requirements section into structured
// text. Overview is shortened before a requirements heading or the requirements
// section is dropped. With no headings, the tail is kept: qualifications usually sit there.
func FitPosting(descriptionHTML, requirementsHTML string, limit int) string {
	body := HTMLText(descriptionHTML)
	req := HTMLText(requirementsHTML)
	if req != "" {
		if !strings.Contains("\n"+req, "\n## ") {
			req = "## Requirements\n" + req
		}
		if body != "" {
			body += "\n" + req
		} else {
			body = req
		}
	}
	return FitPlain(body, limit)
}

// FitPlain fits already-structured posting text to limit runes.
func FitPlain(text string, limit int) string {
	text = strings.TrimSpace(text)
	if text == "" || limit <= 0 || utf8.RuneCountInString(text) <= limit {
		return text
	}
	if !strings.Contains("\n"+text, "\n## ") {
		return keepTail(text, limit)
	}
	return fitSections(classify(parseSections(text)), limit)
}

// VacancyBody is the posting text to extract. Raw Workable HTML wins over the
// stored plain description, which may have been cut at the start.
func VacancyBody(raw json.RawMessage, fallback string) string {
	if desc, req, ok := rawPosting(raw); ok {
		return FitPosting(desc, req, StoredPostingLimit)
	}
	return FitPlain(fallback, StoredPostingLimit)
}

// RawPostingSame reports whether both payloads carry the same Workable HTML.
// ok is false when neither side has posting HTML, so the plain description is the source.
func RawPostingSame(oldRaw, newRaw json.RawMessage) (same, ok bool) {
	oldDesc, oldReq, oldOK := rawPosting(oldRaw)
	newDesc, newReq, newOK := rawPosting(newRaw)
	if !oldOK && !newOK {
		return false, false
	}
	return oldDesc == newDesc && oldReq == newReq, true
}

func rawPosting(raw json.RawMessage) (desc, req string, ok bool) {
	if len(raw) == 0 || string(raw) == "{}" || string(raw) == "null" {
		return "", "", false
	}
	var payload struct {
		Description         string `json:"description"`
		RequirementsSection string `json:"requirementsSection"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return "", "", false
	}
	if strings.TrimSpace(payload.Description) == "" && strings.TrimSpace(payload.RequirementsSection) == "" {
		return "", "", false
	}
	return payload.Description, payload.RequirementsSection, true
}

func parseSections(text string) []section {
	var sections []section
	var cur section
	var any bool
	flush := func() {
		if !any && cur.heading == "" && len(cur.lines) == 0 {
			return
		}
		sections = append(sections, cur)
		cur = section{}
		any = false
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "## ") {
			flush()
			cur.heading = strings.TrimSpace(strings.TrimPrefix(line, "## "))
			any = true
			continue
		}
		cur.lines = append(cur.lines, line)
		any = true
	}
	flush()
	return sections
}

func classify(sections []section) []section {
	if len(sections) == 0 {
		return nil
	}
	var out []section
	for i, sec := range sections {
		if i == 0 && sec.heading == "" {
			out = append(out, splitPreamble(sec)...)
			continue
		}
		sec.kind = kindOf(sec.heading)
		out = append(out, sec)
	}
	hasRequired := false
	for _, sec := range out {
		if sec.kind >= kindRequired {
			hasRequired = true
			break
		}
	}
	if !hasRequired {
		for i := len(out) - 1; i >= 0; i-- {
			if out[i].kind == kindPreamble || boilerplate(out[i].heading) {
				continue
			}
			out[i].kind = kindTail
			break
		}
	}
	return out
}

func splitPreamble(sec section) []section {
	var head, rest []string
	for i, line := range sec.lines {
		if i == 0 || metaLine(line) {
			head = append(head, line)
			continue
		}
		rest = append(rest, line)
	}
	var out []section
	if len(head) > 0 {
		out = append(out, section{lines: head, kind: kindPreamble})
	}
	if len(rest) > 0 {
		out = append(out, section{lines: rest, kind: kindOverview})
	}
	return out
}

func metaLine(line string) bool {
	if strings.HasPrefix(line, "- ") {
		return false
	}
	lower := strings.ToLower(line)
	for _, prefix := range []string{"company:", "location:", "workplace:", "employment type:"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return utf8.RuneCountInString(line) <= 160 && strings.Contains(line, ":")
}

func kindOf(heading string) sectionKind {
	h := strings.ToLower(strings.TrimSpace(heading))
	switch {
	case h == "":
		return kindOverview
	case h == "requirements":
		return kindRequirementsField
	case containsAny(h, "nice to have", "nice-to-have", "bonus", "good to have", "plus point", "we'd love"):
		return kindNice
	case containsAny(h, "technology stack", "tech stack", "our stack", "the stack"):
		return kindStack
	case containsAny(h, "responsibilit", "what you'll do", "what you will do", "day to day", "day-to-day", "you will", "the role", "about the role"):
		return kindDuties
	case containsAny(h, "required", "requirement", "qualification", "looking for", "must have", "must-have",
		"technical skill", "technical expertise", "skills", "what you bring", "your profile", "about you",
		"who you", "what software", "framework"):
		return kindRequired
	default:
		return kindOverview
	}
}

func boilerplate(heading string) bool {
	h := strings.ToLower(heading)
	return containsAny(h, "about the company", "about us", "what we offer", "what's in it", "benefit", "perk", "interview", "confidential", "how to apply", "equal opportunity")
}

func containsAny(s string, parts ...string) bool {
	for _, part := range parts {
		if strings.Contains(s, part) {
			return true
		}
	}
	return false
}

func fitSections(sections []section, limit int) string {
	keep := make([]bool, len(sections))
	for i := range sections {
		keep[i] = sections[i].heading != "" || len(sections[i].lines) > 0
	}
	prev := -1
	for utf8.RuneCountInString(render(sections, keep)) > limit {
		n := utf8.RuneCountInString(render(sections, keep))
		if n == prev || !shrinkOnce(sections, keep) {
			break
		}
		prev = n
	}
	text := strings.TrimSpace(render(sections, keep))
	if utf8.RuneCountInString(text) > limit {
		text = truncateHead(text, limit)
	}
	return text
}

func shrinkOnce(sections []section, keep []bool) bool {
	idx := -1
	bestKind := 99
	bestLen := -1
	for i := range sections {
		if !keep[i] {
			continue
		}
		n := utf8.RuneCountInString(sections[i].render())
		if n == 0 {
			continue
		}
		k := int(sections[i].kind)
		if k < bestKind || (k == bestKind && n > bestLen) {
			idx, bestKind, bestLen = i, k, n
		}
	}
	if idx < 0 {
		return false
	}
	sec := &sections[idx]
	if sec.kind >= kindRequired {
		if len(sec.lines) > 0 {
			sec.lines = sec.lines[:len(sec.lines)-1]
			return true
		}
		if keptKind(sections, keep, kindRequired)+keptKind(sections, keep, kindRequirementsField) > 1 {
			keep[idx] = false
			return true
		}
		return false
	}
	if len(sec.lines) == 0 {
		keep[idx] = false
		return true
	}
	last := len(sec.lines) - 1
	if runes := []rune(sec.lines[last]); len(runes) > 160 {
		sec.lines[last] = strings.TrimSpace(string(runes[:len(runes)/2]))
		if sec.lines[last] == "" {
			sec.lines = sec.lines[:last]
		}
		return true
	}
	sec.lines = sec.lines[:last]
	if len(sec.lines) == 0 {
		keep[idx] = false
	}
	return true
}

func keptKind(sections []section, keep []bool, kind sectionKind) int {
	n := 0
	for i := range sections {
		if keep[i] && sections[i].kind == kind {
			n++
		}
	}
	return n
}

func render(sections []section, keep []bool) string {
	var parts []string
	for i := range sections {
		if !keep[i] {
			continue
		}
		if text := sections[i].render(); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

func (s section) render() string {
	var b strings.Builder
	if s.heading != "" {
		b.WriteString("## ")
		b.WriteString(s.heading)
		b.WriteByte('\n')
	}
	for _, line := range s.lines {
		if line == "" {
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}

func keepTail(text string, limit int) string {
	r := []rune(text)
	if len(r) <= limit {
		return text
	}
	if limit <= 1 {
		return "…"
	}
	return "…" + string(r[len(r)-(limit-1):])
}

func truncateHead(text string, limit int) string {
	r := []rune(text)
	if len(r) <= limit {
		return text
	}
	if limit <= 1 {
		return "…"
	}
	return string(r[:limit-1]) + "…"
}
