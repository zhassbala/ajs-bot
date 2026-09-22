package match

import (
	"testing"
	"time"

	"cv-extractor/internal/models"

	"github.com/google/uuid"
)

func TestPickPrimaryRegionBeatsHigherScore(t *testing.T) {
	berlin := posting("Berlin, Germany", "on_site", 70)
	nyc := posting("New York, United States", "on_site", 90)

	got := PickPrimary([]models.MatchWithVacancy{nyc, berlin}, "Germany")
	if got.ID != berlin.ID {
		t.Fatalf("primary = %s, want Berlin %s", got.ID, berlin.ID)
	}
}

func TestPickPrimaryRemoteBeatsUnrelatedCity(t *testing.T) {
	remote := posting("Austin, United States", "remote", 70)
	city := posting("Austin, United States", "on_site", 90)

	got := PickPrimary([]models.MatchWithVacancy{city, remote}, "Germany")
	if got.ID != remote.ID {
		t.Fatalf("primary = %s, want remote %s", got.ID, remote.ID)
	}
}

func TestPickPrimarySinglePosting(t *testing.T) {
	only := posting("Berlin, Germany", "on_site", 80)
	got := PickPrimary([]models.MatchWithVacancy{only}, "Germany")
	if got.ID != only.ID {
		t.Fatalf("primary = %s, want %s", got.ID, only.ID)
	}
}

func TestPickPrimaryHigherScoreThenNewest(t *testing.T) {
	older := posting("Lisbon", "on_site", 60)
	older.CreatedAt = time.Now().Add(-time.Hour)
	newerLow := posting("Madrid", "on_site", 60)
	newerLow.CreatedAt = time.Now()
	higher := posting("Paris", "on_site", 80)

	got := PickPrimary([]models.MatchWithVacancy{older, newerLow, higher}, "Germany")
	if got.ID != higher.ID {
		t.Fatalf("primary = %s, want higher score %s", got.ID, higher.ID)
	}

	got = PickPrimary([]models.MatchWithVacancy{older, newerLow}, "Germany")
	if got.ID != newerLow.ID {
		t.Fatalf("primary = %s, want newer %s", got.ID, newerLow.ID)
	}
}

func TestLocationLabel(t *testing.T) {
	if got := LocationLabel("Berlin", 0); got != "Berlin" {
		t.Fatalf("single: %q", got)
	}
	if got := LocationLabel("Berlin", 17); got != "Berlin · +17" {
		t.Fatalf("cluster: %q", got)
	}
	if got := LocationLabel("  ", 3); got != "+3" {
		t.Fatalf("missing location: %q", got)
	}
}

func TestAssembleClustersPreservesOrder(t *testing.T) {
	a := posting("Berlin", "on_site", 50)
	a.Vacancy.Fingerprint = strPtr("fp-a")
	a2 := posting("Munich", "on_site", 40)
	a2.Vacancy.Fingerprint = strPtr("fp-a")
	b := posting("Remote", "remote", 99)
	b.Vacancy.Fingerprint = strPtr("fp-b")

	clusters := AssembleClusters([]string{"fp-b", "fp-a"}, []models.MatchWithVacancy{a, a2, b}, "")
	if len(clusters) != 2 {
		t.Fatalf("clusters: %d", len(clusters))
	}
	if clusters[0].Key != "fp-b" || clusters[0].Extra != 0 {
		t.Fatalf("first cluster: %+v", clusters[0])
	}
	if clusters[1].Key != "fp-a" || clusters[1].Extra != 1 || clusters[1].Primary.ID != a.ID {
		t.Fatalf("second cluster: key %s extra %d primary %s", clusters[1].Key, clusters[1].Extra, clusters[1].Primary.ID)
	}
}

func TestGroupKeyFallsBackToVacancyID(t *testing.T) {
	id := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	v := models.Vacancy{ID: id}
	if got := GroupKey(v); got != id.String() {
		t.Fatalf("empty fingerprint: %q", got)
	}
	fp := "abc"
	v.Fingerprint = &fp
	if got := GroupKey(v); got != "abc" {
		t.Fatalf("fingerprint: %q", got)
	}
}

func posting(location, workplace string, score int) models.MatchWithVacancy {
	var mv models.MatchWithVacancy
	mv.ID = uuid.New()
	mv.Score = &score
	mv.CreatedAt = time.Now()
	mv.Vacancy.ID = uuid.New()
	mv.Vacancy.Location = &location
	mv.Vacancy.Workplace = &workplace
	return mv
}
