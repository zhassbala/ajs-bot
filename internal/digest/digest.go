package digest

import (
	"bytes"
	"fmt"
	"html"
	"path/filepath"
	"strings"

	"github.com/ledongthuc/pdf"
)

// CVProfile is the layered Search Profile produced from a PDF (one-time CV digest).
type CVProfile struct {
	Candidate   Candidate            `json:"candidate"`
	Search      SearchPrefs          `json:"search"`
	Contact     ContactInfo          `json:"contact"`
	Preferences ExtractedPreferences `json:"preferences"`
}

// Candidate holds factual information extracted from the CV.
type Candidate struct {
	PrimaryRole     ConfidentString `json:"primary_role"`
	Seniority       ConfidentString `json:"seniority"`
	YearsExperience ConfidentInt    `json:"years_experience"`
	Skills          SkillCategories `json:"skills"`
	Domains         []SkillItem     `json:"domains"`
}

// SkillCategories buckets skills for easier filtering.
type SkillCategories struct {
	Languages  []SkillItem `json:"languages"`
	Frameworks []SkillItem `json:"frameworks"`
	Databases  []SkillItem `json:"databases"`
	Cloud      []SkillItem `json:"cloud"`
	Testing    []SkillItem `json:"testing"`
	DevOps     []SkillItem `json:"devops"`
	Tools      []SkillItem `json:"tools"`
}

// SearchPrefs is the opinionated search/ranking layer derived from the CV.
type SearchPrefs struct {
	Queries           []string `json:"queries"`
	MustHave          []string `json:"must_have"`
	NiceToHave        []string `json:"nice_to_have"`
	ExcludeKeywords   []string `json:"exclude_keywords"`
	MinimumMatchScore int      `json:"minimum_match_score"`
}

// ConfidentString is a string value with an extraction confidence in [0, 1].
type ConfidentString struct {
	Value      string  `json:"value"`
	Confidence float64 `json:"confidence"`
}

// ConfidentInt is an int value with an extraction confidence in [0, 1].
type ConfidentInt struct {
	Value      int     `json:"value"`
	Confidence float64 `json:"confidence"`
}

// SkillItem is a normalized skill/domain name with confidence.
type SkillItem struct {
	Name       string  `json:"name"`
	Confidence float64 `json:"confidence"`
}

// ContactInfo holds contact details extracted from a CV (empty strings if absent).
type ContactInfo struct {
	Email    string `json:"email"`
	Phone    string `json:"phone"`
	LinkedIn string `json:"linkedin"`
	GitHub   string `json:"github"`
}

// HasAny reports whether any contact field was extracted.
func (c ContactInfo) HasAny() bool {
	return strings.TrimSpace(c.Email) != "" ||
		strings.TrimSpace(c.Phone) != "" ||
		strings.TrimSpace(c.LinkedIn) != "" ||
		strings.TrimSpace(c.GitHub) != ""
}

// SkillNames returns lowercase names from a skill list (for display).
func SkillNames(items []SkillItem) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		if n := strings.TrimSpace(it.Name); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// SkillsFromCSV parses comma-separated names into SkillItems with confidence 1.0.
func SkillsFromCSV(text string) []SkillItem {
	parts := splitCSV(text)
	out := make([]SkillItem, 0, len(parts))
	for _, p := range parts {
		out = append(out, SkillItem{Name: strings.ToLower(p), Confidence: 1.0})
	}
	return out
}

func splitCSV(text string) []string {
	var out []string
	for _, p := range strings.Split(text, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ExtractText routes to the correct reader based on file extension.
func ExtractText(path string) (string, error) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".pdf":
		return readPDF(path)
	case ".txt":
		return "", fmt.Errorf("txt not used in app path; use pdf")
	default:
		return "", fmt.Errorf("unsupported file format: %s", ext)
	}
}

func readPDF(path string) (string, error) {
	f, r, err := pdf.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	var buf bytes.Buffer
	b, err := r.GetPlainText()
	if err != nil {
		return "", err
	}
	if _, err := buf.ReadFrom(b); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// FormatProfile returns a human-readable summary for Telegram (confidence omitted).
func FormatProfile(p CVProfile) string {
	var b strings.Builder

	role := strings.TrimSpace(p.Candidate.PrimaryRole.Value)
	seniority := strings.TrimSpace(p.Candidate.Seniority.Value)
	switch {
	case role != "" && seniority != "":
		fmt.Fprintf(&b, "<b>%s</b> · %s", esc(role), esc(seniority))
	case role != "":
		fmt.Fprintf(&b, "<b>%s</b>", esc(role))
	case seniority != "":
		fmt.Fprintf(&b, "<b>%s</b>", esc(seniority))
	}
	if p.Candidate.YearsExperience.Value > 0 {
		if b.Len() > 0 {
			fmt.Fprintf(&b, " · %d yrs", p.Candidate.YearsExperience.Value)
		} else {
			fmt.Fprintf(&b, "%d years experience", p.Candidate.YearsExperience.Value)
		}
	}
	if b.Len() > 0 {
		b.WriteString("\n")
	}

	sk := p.Candidate.Skills
	var skills strings.Builder
	writeSkillLine(&skills, "Languages", sk.Languages)
	writeSkillLine(&skills, "Frameworks", sk.Frameworks)
	writeSkillLine(&skills, "Databases", sk.Databases)
	writeSkillLine(&skills, "Cloud", sk.Cloud)
	writeSkillLine(&skills, "Testing", sk.Testing)
	writeSkillLine(&skills, "DevOps", sk.DevOps)
	writeSkillLine(&skills, "Tools", sk.Tools)
	writeSkillLine(&skills, "Domains", p.Candidate.Domains)
	if skills.Len() > 0 {
		b.WriteString("\n<b>Skills</b>\n")
		b.WriteString(skills.String())
	}

	hasSearch := len(p.Search.Queries) > 0 ||
		len(p.Search.MustHave) > 0 ||
		len(p.Search.NiceToHave) > 0 ||
		len(p.Search.ExcludeKeywords) > 0
	if hasSearch {
		b.WriteString("\n<b>Search</b>\n")
		if len(p.Search.MustHave) > 0 {
			fmt.Fprintf(&b, "Must have: %s\n", codeList(p.Search.MustHave))
		}
		if len(p.Search.NiceToHave) > 0 {
			fmt.Fprintf(&b, "Nice to have: %s\n", codeList(p.Search.NiceToHave))
		}
		if len(p.Search.ExcludeKeywords) > 0 {
			fmt.Fprintf(&b, "Exclude: %s\n", codeList(p.Search.ExcludeKeywords))
		}
		if len(p.Search.Queries) > 0 {
			b.WriteString("Queries:\n")
			for _, q := range p.Search.Queries {
				fmt.Fprintf(&b, "• %s\n", esc(q))
			}
		}
	}

	if p.Contact.HasAny() {
		b.WriteString("\n<b>Contact</b>\n")
		if e := strings.TrimSpace(p.Contact.Email); e != "" {
			fmt.Fprintf(&b, "📧 %s\n", esc(e))
		}
		if ph := strings.TrimSpace(p.Contact.Phone); ph != "" {
			fmt.Fprintf(&b, "📱 %s\n", esc(ph))
		}
		if li := strings.TrimSpace(p.Contact.LinkedIn); li != "" {
			fmt.Fprintf(&b, "💼 %s\n", esc(li))
		}
		if gh := strings.TrimSpace(p.Contact.GitHub); gh != "" {
			fmt.Fprintf(&b, "🐙 %s\n", esc(gh))
		}
	}

	if len(p.Preferences.SpokenLanguages) > 0 || p.Preferences.Region.Value != "" ||
		p.Preferences.Timezone.Value != "" || len(p.Preferences.PreferredIndustries) > 0 {
		b.WriteString("\n<b>Extracted Preferences</b>\n")
		writeSkillLine(&b, "Spoken languages", p.Preferences.SpokenLanguages)
		if p.Preferences.Region.Value != "" {
			fmt.Fprintf(&b, "Region: %s\n", esc(p.Preferences.Region.Value))
		}
		if p.Preferences.Timezone.Value != "" {
			fmt.Fprintf(&b, "Timezone: %s\n", esc(p.Preferences.Timezone.Value))
		}
		writeSkillLine(&b, "Preferred industries", p.Preferences.PreferredIndustries)
	}

	return strings.TrimRight(b.String(), "\n")
}

func writeSkillLine(b *strings.Builder, label string, items []SkillItem) {
	names := SkillNames(items)
	if len(names) == 0 {
		return
	}
	fmt.Fprintf(b, "%s: %s\n", label, codeList(names))
}

func codeList(items []string) string {
	parts := make([]string, 0, len(items))
	for _, s := range items {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		parts = append(parts, "<code>"+esc(s)+"</code>")
	}
	return strings.Join(parts, " · ")
}

// FormatContactInfo returns a short contact block for Telegram prompts.
func FormatContactInfo(c ContactInfo) string {
	var b strings.Builder
	if e := strings.TrimSpace(c.Email); e != "" {
		fmt.Fprintf(&b, "📧 %s\n", esc(e))
	}
	if ph := strings.TrimSpace(c.Phone); ph != "" {
		fmt.Fprintf(&b, "📱 %s\n", esc(ph))
	}
	if li := strings.TrimSpace(c.LinkedIn); li != "" {
		fmt.Fprintf(&b, "💼 %s\n", esc(li))
	}
	if gh := strings.TrimSpace(c.GitHub); gh != "" {
		fmt.Fprintf(&b, "🐙 %s\n", esc(gh))
	}
	return strings.TrimRight(b.String(), "\n")
}

func esc(s string) string {
	return html.EscapeString(s)
}
