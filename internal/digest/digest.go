package digest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/ledongthuc/pdf"
)

// CVProfile is the layered Search Profile the SLM populates (one-time CV digest).
type CVProfile struct {
	Candidate   Candidate              `json:"candidate"`
	Search      SearchPrefs            `json:"search"`
	Contact     ContactInfo            `json:"contact"`
	Preferences ExtractedPreferences   `json:"preferences"`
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

type ollamaRequest struct {
	Model    string          `json:"model"`
	Messages []ollamaMessage `json:"messages"`
	Format   any             `json:"format"`
	Stream   bool            `json:"stream"`
	Options  map[string]any  `json:"options"`
}

type ollamaMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ollamaResponse struct {
	Message ollamaMessage `json:"message"`
}

func confidentStringSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"value":      map[string]any{"type": "string"},
			"confidence": map[string]any{"type": "number"},
		},
		"required": []string{"value", "confidence"},
	}
}

func confidentIntSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"value":      map[string]any{"type": "integer"},
			"confidence": map[string]any{"type": "number"},
		},
		"required": []string{"value", "confidence"},
	}
}

func skillItemSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name":       map[string]any{"type": "string"},
			"confidence": map[string]any{"type": "number"},
		},
		"required": []string{"name", "confidence"},
	}
}

func skillArraySchema() map[string]any {
	return map[string]any{
		"type":  "array",
		"items": skillItemSchema(),
	}
}

func stringArraySchema() map[string]any {
	return map[string]any{
		"type":  "array",
		"items": map[string]any{"type": "string"},
	}
}

var cvProfileSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"candidate": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"primary_role":     confidentStringSchema(),
				"seniority":        confidentStringSchema(),
				"years_experience": confidentIntSchema(),
				"skills": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"languages":  skillArraySchema(),
						"frameworks": skillArraySchema(),
						"databases":  skillArraySchema(),
						"cloud":      skillArraySchema(),
						"testing":    skillArraySchema(),
						"devops":     skillArraySchema(),
						"tools":      skillArraySchema(),
					},
					"required": []string{"languages", "frameworks", "databases", "cloud", "testing", "devops", "tools"},
				},
				"domains": skillArraySchema(),
			},
			"required": []string{"primary_role", "seniority", "years_experience", "skills", "domains"},
		},
		"search": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"queries":             stringArraySchema(),
				"must_have":           stringArraySchema(),
				"nice_to_have":        stringArraySchema(),
				"exclude_keywords":    stringArraySchema(),
				"minimum_match_score": map[string]any{"type": "integer"},
			},
			"required": []string{"queries", "must_have", "nice_to_have", "exclude_keywords", "minimum_match_score"},
		},
		"contact": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"email":    map[string]any{"type": "string"},
				"phone":    map[string]any{"type": "string"},
				"linkedin": map[string]any{"type": "string"},
				"github":   map[string]any{"type": "string"},
			},
			"required": []string{"email", "phone", "linkedin", "github"},
		},
		"preferences": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"spoken_languages": skillArraySchema(),
				"region":           confidentStringSchema(),
				"timezone":         confidentStringSchema(),
				"preferred_industries": skillArraySchema(),
			},
			"required": []string{"spoken_languages", "region", "timezone", "preferred_industries"},
		},
	},
	"required": []string{"candidate", "search", "contact", "preferences"},
}

const systemPrompt = `You are an expert technical recruiter parsing a CV into a Search Profile JSON schema.
Extract factual candidate data and derive opinionated search preferences. Normalize skills to lowercase (e.g., "ReactJS" -> "react", "Node.js" -> "node").
Do not include any conversational text or markdown formatting. Output raw JSON only.
Only extract facts present on the CV. Do NOT invent preferred salary, remote preference, relocation willingness, or visa sponsorship.
For contact, extract email, phone, LinkedIn URL, and GitHub URL if present; use empty strings for missing fields.
Confidence is a float from 0 to 1 reflecting how certain you are.

Schema format required:
{
  "candidate": {
    "primary_role": { "value": "string", "confidence": 0.0 },
    "seniority": { "value": "string (Junior|Middle|Senior|Lead)", "confidence": 0.0 },
    "years_experience": { "value": 0, "confidence": 0.0 },
    "skills": {
      "languages": [{ "name": "string", "confidence": 0.0 }],
      "frameworks": [{ "name": "string", "confidence": 0.0 }],
      "databases": [{ "name": "string", "confidence": 0.0 }],
      "cloud": [{ "name": "string", "confidence": 0.0 }],
      "testing": [{ "name": "string", "confidence": 0.0 }],
      "devops": [{ "name": "string", "confidence": 0.0 }],
      "tools": [{ "name": "string", "confidence": 0.0 }]
    },
    "domains": [{ "name": "string (e.g. fintech, media)", "confidence": 0.0 }]
  },
  "search": {
    "queries": ["string"], // 5-8 diverse job-board search queries (vary titles and stack keywords)
    "must_have": ["string"], // critical skills for ranking (lowercase)
    "nice_to_have": ["string"], // secondary skills (lowercase)
    "exclude_keywords": ["string"], // negative keywords: opposite roles/tech, irrelevant stacks (e.g. php, wordpress, qa)
    "minimum_match_score": 75
  },
  "contact": {
    "email": "string",
    "phone": "string",
    "linkedin": "string",
    "github": "string"
  },
  "preferences": {
    "spoken_languages": [{ "name": "string (e.g. english, german)", "confidence": 0.0 }],
    "region": { "value": "string (if CV mentions location)", "confidence": 0.0 },
    "timezone": { "value": "string (e.g. UTC+2, CET)", "confidence": 0.0 },
    "preferred_industries": [{ "name": "string (from work history domains)", "confidence": 0.0 }]
  }
}`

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

// GenerateProfile calls Ollama and returns validated CVProfile JSON bytes.
func GenerateProfile(cvText, model, apiURL string) (CVProfile, []byte, error) {
	raw, err := callOllama(cvText, model, apiURL)
	if err != nil {
		return CVProfile{}, nil, err
	}

	var profile CVProfile
	if err := json.Unmarshal([]byte(raw), &profile); err != nil {
		return CVProfile{}, nil, fmt.Errorf("invalid JSON schema: %w\nraw: %s", err, raw)
	}
	NormalizeContactURLs(&profile.Contact)

	pretty, err := json.Marshal(profile)
	if err != nil {
		return CVProfile{}, nil, err
	}
	return profile, pretty, nil
}

func callOllama(cvText, model, apiURL string) (string, error) {
	return CallOllama(systemPrompt, "Parse this CV:\n\n"+cvText, cvProfileSchema, model, apiURL)
}

// CallOllama sends a structured prompt to the Ollama chat API and returns the cleaned content.
func CallOllama(systemPrompt, userContent string, schema map[string]any, model, apiURL string) (string, error) {
	reqBody := ollamaRequest{
		Model: model,
		Messages: []ollamaMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userContent},
		},
		Format: schema,
		Stream: false,
		Options: map[string]any{
			"temperature": 0,
		},
	}

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return "", err
	}

	resp, err := http.Post(apiURL, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		return "", fmt.Errorf("ollama API request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("ollama API status %d", resp.StatusCode)
	}

	var ollamaResp ollamaResponse
	if err := json.NewDecoder(resp.Body).Decode(&ollamaResp); err != nil {
		return "", fmt.Errorf("failed to decode ollama response: %w", err)
	}

	content := strings.TrimSpace(ollamaResp.Message.Content)
	if strings.HasPrefix(content, "```json") {
		content = strings.TrimPrefix(content, "```json")
		content = strings.TrimSuffix(content, "```")
	} else if strings.HasPrefix(content, "```") {
		content = strings.TrimPrefix(content, "```")
		content = strings.TrimSuffix(content, "```")
	}
	return strings.TrimSpace(content), nil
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
