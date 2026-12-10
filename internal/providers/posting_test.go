package providers

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestHTMLTextKeepsHeadingsAndLists(t *testing.T) {
	in := `<p>Intro.</p><p><strong>What software, code and frameworks will I be working with?</strong></p><ul><li>React</li><li>TypeScript</li></ul><h2>Nice to Have</h2><ul><li>Jest</li></ul>`
	got := HTMLText(in)
	for _, want := range []string{
		"## What software, code and frameworks will I be working with?",
		"- React",
		"- TypeScript",
		"## Nice to Have",
		"- Jest",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if !strings.Contains(got, "\n") {
		t.Fatal("html collapsed to one line")
	}
}

func TestFitPostingKeepsRequirementsAndTailSection(t *testing.T) {
	overview := strings.Repeat("company overview ", 400) + "OVERVIEW_END"
	about := strings.Repeat("boilerplate ", 400) + "BOILER_END"
	desc := `<p>` + overview + `</p><h2>Required Technical Skills and Experience</h2><ul><li>React</li><li>TypeScript</li></ul><h2>About the company</h2><p>` + about + `</p>`
	got := FitPosting(desc, `<p>Greek residents only.</p>`, 900)
	if utf8.RuneCountInString(got) > 900 {
		t.Fatalf("len %d", utf8.RuneCountInString(got))
	}
	for _, want := range []string{"React", "TypeScript", "Greek residents only", "## Requirements"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "OVERVIEW_END") || strings.Contains(got, "BOILER_END") {
		t.Fatalf("overview tail survived:\n%s", got)
	}
}

func TestFitPlainKeepsTailWithoutHeadings(t *testing.T) {
	body := strings.Repeat("a", 1000) + "QUALIFICATIONS"
	got := FitPlain(body, 20)
	if !strings.HasSuffix(got, "QUALIFICATIONS") {
		t.Fatalf("prefix cut: %q", got)
	}
	if utf8.RuneCountInString(got) != 20 {
		t.Fatalf("len %d", utf8.RuneCountInString(got))
	}
}

func TestRawPostingSameIgnoresOtherFields(t *testing.T) {
	a := []byte(`{"description":"<p>A</p>","requirementsSection":"R","title":"one"}`)
	b := []byte(`{"description":"<p>A</p>","requirementsSection":"R","title":"two"}`)
	same, ok := RawPostingSame(a, b)
	if !ok || !same {
		t.Fatal("same html")
	}
	same, ok = RawPostingSame(a, []byte(`{"description":"<p>B</p>","requirementsSection":"R"}`))
	if !ok || same {
		t.Fatal("changed html")
	}
	if _, ok := RawPostingSame(nil, []byte(`{}`)); ok {
		t.Fatal("empty raw is not a posting")
	}
}
