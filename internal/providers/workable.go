package providers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"
)

const (
	workableBaseURL       = "https://jobs.workable.com/api/v1"
	workableUserAgent     = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
	workableMaxPages      = 3
	workablePageSize      = 20
	workableDefaultJitter = 500 * time.Millisecond
)

var nonAlnumRE = regexp.MustCompile(`[^a-z0-9]+`)

// Workable is a Provider implementation for jobs.workable.com.
type Workable struct {
	client  *http.Client
	baseURL string
	jitter  time.Duration
}

func NewWorkable() *Workable {
	return &Workable{
		client:  &http.Client{Timeout: 30 * time.Second},
		baseURL: workableBaseURL,
		jitter:  workableDefaultJitter,
	}
}

func (w *Workable) Name() string { return "workable" }

func (w *Workable) Search(ctx context.Context, q SearchQuery) ([]RawVacancy, error) {
	var all []RawVacancy
	seen := make(map[string]struct{})
	pageToken := ""

	for page := 0; page < workableMaxPages; page++ {
		u, err := w.buildSearchURL(q, pageToken)
		if err != nil {
			return all, fmt.Errorf("build search url: %w", err)
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return all, err
		}
		req.Header.Set("User-Agent", workableUserAgent)
		req.Header.Set("Accept", "application/json")

		resp, err := w.client.Do(req)
		if err != nil {
			return all, fmt.Errorf("workable search request: %w", err)
		}
		const maxSearchPage = 4 << 20
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxSearchPage+1))
		resp.Body.Close()
		if err != nil {
			return all, fmt.Errorf("workable search body: %w", err)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return all, fmt.Errorf("workable search status %d", resp.StatusCode)
		}

		if len(body) > maxSearchPage {
			return all, fmt.Errorf("Workable search response exceeds the page limit")
		}

		var parsed workableSearchResponse
		if err := json.Unmarshal(body, &parsed); err != nil {
			return all, fmt.Errorf("workable search decode: %w", err)
		}

		for _, j := range parsed.Jobs {
			if j.State != nil && strings.ToLower(*j.State) != "published" {
				continue
			}
			if _, ok := seen[j.ID]; ok {
				continue
			}
			seen[j.ID] = struct{}{}
			rv := w.mapVacancy(j)
			all = append(all, rv)
		}

		if parsed.NextPageToken == nil || *parsed.NextPageToken == "" {
			break
		}
		pageToken = *parsed.NextPageToken

		if page+1 < workableMaxPages && w.jitter > 0 {
			delay := w.jitter + time.Duration(rand.Int63n(int64(w.jitter)))
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return all, ctx.Err()
			case <-timer.C:
			}
		}
	}

	return all, nil
}

func (w *Workable) buildSearchURL(q SearchQuery, pageToken string) (*url.URL, error) {
	u, err := url.Parse(w.baseURL + "/jobs")
	if err != nil {
		return nil, err
	}
	v := u.Query()
	v.Set("query", q.Query)
	if q.DayRange > 0 {
		v.Set("day_range", fmt.Sprintf("%d", q.DayRange))
	}
	for _, wp := range q.Workplaces {
		v.Add("workplace", wp)
	}
	for _, et := range q.EmploymentTypes {
		v.Add("employment_type", et)
	}
	for _, exp := range q.Experience {
		v.Add("experience", exp)
	}
	if pageToken != "" {
		v.Set("pageToken", pageToken)
	}
	u.RawQuery = v.Encode()
	return u, nil
}

func (w *Workable) mapVacancy(j workableJob) RawVacancy {
	var company, title, loc, urlStr, wp, et string
	if j.Company != nil {
		company = j.Company.Title
	}
	if j.Title != "" {
		title = j.Title
	}
	if j.Workplace != nil {
		wp = *j.Workplace
	}
	if j.EmploymentType != nil {
		et = *j.EmploymentType
	}
	if j.Location != nil {
		parts := []string{}
		if j.Location.City != "" {
			parts = append(parts, j.Location.City)
		}
		if j.Location.CountryName != "" {
			parts = append(parts, j.Location.CountryName)
		}
		loc = strings.Join(parts, ", ")
		loc = CollapseWhitespace(loc)
	}
	if loc == "" && len(j.Locations) > 0 {
		loc = CollapseWhitespace(j.Locations[0])
	}
	if j.URL != "" {
		urlStr = j.URL
	}

	var descParts []string
	if d := StripHTML(j.Description); d != "" {
		descParts = append(descParts, d)
	}
	if r := StripHTML(j.RequirementsSection); r != "" {
		descParts = append(descParts, r)
	}
	desc := strings.Join(descParts, "\n\n")
	desc = CollapseWhitespace(desc)
	if len(desc) > 6000 {
		desc = TruncateText(desc, 6000)
	}

	fp := fingerprintVacancy(company, title)

	var postedAt *time.Time
	if j.Created != "" {
		if t, err := time.Parse(time.RFC3339, j.Created); err == nil {
			postedAt = &t
		}
	}

	raw, _ := json.Marshal(j)

	return RawVacancy{
		ExternalID:     j.ID,
		URL:            strPtr(urlStr),
		Company:        strPtr(company),
		Title:          strPtr(title),
		Description:    strPtr(desc),
		Location:       strPtr(loc),
		Workplace:      strPtr(wp),
		EmploymentType: strPtr(et),
		PostedAt:       postedAt,
		Fingerprint:    fp,
		Raw:            raw,
	}
}

func (w *Workable) FetchForm(ctx context.Context, externalID string) (json.RawMessage, error) {
	u := fmt.Sprintf("%s/jobs/%s/form?includeAccountMetadata=true&lng=en", w.baseURL, url.PathEscape(externalID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", workableUserAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := w.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("workable form request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrFormNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("workable form status %d", resp.StatusCode)
	}
	const maxFormSize = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFormSize+1))
	if err != nil {
		return nil, fmt.Errorf("workable form read: %w", err)
	}
	if len(body) > maxFormSize || !json.Valid(body) {
		return nil, fmt.Errorf("invalid Workable form response")
	}
	return json.RawMessage(body), nil
}

// CompanyKey is the normalized company name used for hide-company matching.
// It is the same normalization as the company half of a vacancy fingerprint.
func CompanyKey(company string) string {
	return normalizeFingerprint(company)
}

// fingerprintVacancy returns a normalized sha256 of company + title.
func fingerprintVacancy(company, title string) string {
	key := CompanyKey(company) + "|" + normalizeFingerprint(title)
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])
}

func normalizeFingerprint(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = norm.NFKD.String(s)
	s = nonAlnumRE.ReplaceAllString(s, " ")
	return CollapseWhitespace(s)
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// workableSearchResponse mirrors the Workable search JSON.
type workableSearchResponse struct {
	Title         string        `json:"title"`
	TotalSize     int           `json:"totalSize"`
	NextPageToken *string       `json:"nextPageToken"`
	Jobs          []workableJob `json:"jobs"`
}

type workableJob struct {
	ID                  string            `json:"id"`
	URL                 string            `json:"url"`
	Title               string            `json:"title"`
	State               *string           `json:"state"`
	Description         string            `json:"description"`
	RequirementsSection string            `json:"requirementsSection"`
	BenefitsSection     string            `json:"benefitsSection"`
	Company             *workableCompany  `json:"company"`
	Location            *workableLocation `json:"location"`
	Locations           []string          `json:"locations"`
	Workplace           *string           `json:"workplace"`
	EmploymentType      *string           `json:"employmentType"`
	Created             string            `json:"created"`
}

type workableCompany struct {
	Title string `json:"title"`
}

type workableLocation struct {
	City        string `json:"city"`
	CountryName string `json:"countryName"`
}
