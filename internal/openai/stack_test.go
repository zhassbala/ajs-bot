package openai

import "testing"

func TestCleanStackDropsJunkAndAliases(t *testing.T) {
	got := cleanStack([]string{
		"Node.js", "React.js", "HTML5", "accessibility", "web performance", "BEM",
		"semantic html", "headless CMS", "Storyblok", "SOLID", "microservices architecture",
		"Angular or React", "Flask, FastAPI or Django", "solid and dry", "NET Core",
	})
	want := []string{"node", "react", "html", "storyblok", "angular | react", "flask | fastapi | django", ".net"}
	if len(got) != len(want) {
		t.Fatalf("stack = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("stack = %v", got)
		}
	}
}

func TestCleanStackKeepsOddWording(t *testing.T) {
	got := cleanStack([]string{"experience shipping design systems for enterprise teams"})
	if len(got) != 1 || got[0] != "experience shipping design systems for enterprise teams" {
		t.Fatalf("odd wording was rewritten: %v", got)
	}
}

func TestCleanStackSplitsAndList(t *testing.T) {
	got := cleanStack([]string{"react, typescript, javascript"})
	if len(got) != 3 || got[0] != "react" || got[1] != "typescript" || got[2] != "javascript" {
		t.Fatalf("and-list = %v", got)
	}
}
