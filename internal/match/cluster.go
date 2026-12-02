package match

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"cv-extractor/internal/digest"
	"cv-extractor/internal/models"
)

// Cluster is one role (company + title) and the posting chosen to represent it.
type Cluster struct {
	Key     string
	Primary models.MatchWithVacancy
	Extra   int
}

// InboxStatuses are undecided matches listed by /jobs.
func InboxStatuses() []string {
	return []string{
		string(models.MatchStatusScored),
		string(models.MatchStatusSent),
	}
}

// SavedStatuses are matches filed for later, listed by /saved.
func SavedStatuses() []string {
	return []string{string(models.MatchStatusSaved)}
}

// BrowsableStatuses are matches the user has not dismissed. Save, unsave, and
// skip transition from this set.
func BrowsableStatuses() []string {
	return append(InboxStatuses(), SavedStatuses()...)
}

// GroupKey is the role id shared by regional copies. A vacancy with no
// fingerprint is its own group.
func GroupKey(v models.Vacancy) string {
	if v.Fingerprint != nil {
		if fp := strings.TrimSpace(*v.Fingerprint); fp != "" {
			return fp
		}
	}
	return v.ID.String()
}

// RegionFromPreferences reads the user's region string from stored preferences.
func RegionFromPreferences(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var prefs digest.UserPreferences
	if err := json.Unmarshal(raw, &prefs); err != nil {
		return ""
	}
	return strings.TrimSpace(prefs.Location.Region.Value)
}

// LocationLabel renders a posting's place, with a sibling count when the role
// was posted in more than one location.
func LocationLabel(location string, extra int) string {
	location = strings.TrimSpace(location)
	if extra <= 0 {
		return location
	}
	if location == "" {
		return fmt.Sprintf("+%d", extra)
	}
	return fmt.Sprintf("%s · +%d", location, extra)
}

// PickPrimary chooses the posting a clustered card should open.
// A location that matches the user's region wins, then a remote/open posting,
// then the highest score, then the newest.
func PickPrimary(group []models.MatchWithVacancy, region string) models.MatchWithVacancy {
	if len(group) == 0 {
		return models.MatchWithVacancy{}
	}
	best := group[0]
	bestRank := rankLocation(best, region)
	for _, mv := range group[1:] {
		rank := rankLocation(mv, region)
		if preferLocation(rank, bestRank) {
			best = mv
			bestRank = rank
		}
	}
	return best
}

// AssembleClusters groups matches by role key, preserving keys order, and picks
// a primary posting for each group.
func AssembleClusters(keys []string, matches []models.MatchWithVacancy, region string) []Cluster {
	byKey := make(map[string][]models.MatchWithVacancy, len(keys))
	for _, mv := range matches {
		k := GroupKey(mv.Vacancy)
		byKey[k] = append(byKey[k], mv)
	}
	out := make([]Cluster, 0, len(keys))
	for _, k := range keys {
		group := byKey[k]
		if len(group) == 0 {
			continue
		}
		out = append(out, Cluster{
			Key:     k,
			Primary: PickPrimary(group, region),
			Extra:   len(group) - 1,
		})
	}
	return out
}

type locationRank struct {
	regionMatch bool
	remote      bool
	score       int
	created     time.Time
}

func rankLocation(mv models.MatchWithVacancy, region string) locationRank {
	rank := locationRank{created: mv.CreatedAt}
	if mv.Score != nil {
		rank.score = *mv.Score
	}
	loc := ""
	if mv.Vacancy.Location != nil {
		loc = *mv.Vacancy.Location
	}
	rank.regionMatch = locationMatchesUserRegion(loc, region)
	rank.remote = isOpenTerm(loc) || (mv.Vacancy.Workplace != nil && isOpenTerm(*mv.Vacancy.Workplace))
	return rank
}

func preferLocation(a, b locationRank) bool {
	if a.regionMatch != b.regionMatch {
		return a.regionMatch
	}
	if a.remote != b.remote {
		return a.remote
	}
	if a.score != b.score {
		return a.score > b.score
	}
	return a.created.After(b.created)
}

func locationMatchesUserRegion(location, region string) bool {
	region = strings.ToLower(strings.TrimSpace(region))
	location = strings.ToLower(strings.TrimSpace(location))
	if region == "" || location == "" {
		return false
	}
	return regionNamesMatch(region, location)
}

func isOpenTerm(s string) bool {
	_, ok := openRegionTerms[strings.ToLower(strings.TrimSpace(s))]
	return ok
}
