package jobs

import (
	"strings"
	"testing"

	"cv-extractor/internal/models"

	"github.com/google/uuid"
)

func TestVacancyCardKeyboard(t *testing.T) {
	id := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	mv := models.MatchWithVacancy{}
	mv.ID = id

	digest := vacancyCardKeyboard(mv, -1, false)
	if len(digest.InlineKeyboard) != 2 {
		t.Fatalf("digest rows: got %d", len(digest.InlineKeyboard))
	}
	if digest.InlineKeyboard[1][0].Unique != "job_answers" || digest.InlineKeyboard[1][0].Data != id.String() {
		t.Fatalf("digest prepare button: %+v", digest.InlineKeyboard[1][0])
	}

	list := vacancyCardKeyboard(mv, 3, false)
	if len(list.InlineKeyboard) != 3 {
		t.Fatalf("list rows: got %d", len(list.InlineKeyboard))
	}
	want := id.String() + "|3"
	if list.InlineKeyboard[1][0].Data != want {
		t.Fatalf("list prepare data: got %q", list.InlineKeyboard[1][0].Data)
	}
	if list.InlineKeyboard[2][0].Unique != "jobs_page" || list.InlineKeyboard[2][0].Data != "3" {
		t.Fatalf("back button: %+v", list.InlineKeyboard[2][0])
	}
	if list.InlineKeyboard[1][1].Text != "⭐ Save" {
		t.Fatalf("save label: %q", list.InlineKeyboard[1][1].Text)
	}

	mv.Status = models.MatchStatusSaved
	saved := vacancyCardKeyboard(mv, 3, true)
	if saved.InlineKeyboard[1][1].Text != "↩️ Unsave" {
		t.Fatalf("unsave label: %q", saved.InlineKeyboard[1][1].Text)
	}
	if saved.InlineKeyboard[1][0].Data != id.String()+"|3|s" {
		t.Fatalf("saved prepare data: %q", saved.InlineKeyboard[1][0].Data)
	}
	if saved.InlineKeyboard[2][0].Unique != "saved_page" || saved.InlineKeyboard[2][0].Data != "3" {
		t.Fatalf("saved back button: %+v", saved.InlineKeyboard[2][0])
	}
}

func TestVacancyCardLocationCluster(t *testing.T) {
	loc := "Berlin"
	mv := models.MatchWithVacancy{}
	mv.Vacancy.Location = &loc

	single := formatVacancyCard(mv, false, 0)
	if strings.Contains(single, "+") {
		t.Fatalf("single location should not show a count: %s", single)
	}
	if !strings.Contains(single, "Berlin") {
		t.Fatalf("single location missing: %s", single)
	}

	clustered := formatVacancyCard(mv, false, 17)
	if !strings.Contains(clustered, "Berlin · +17") {
		t.Fatalf("cluster location: %s", clustered)
	}
}
