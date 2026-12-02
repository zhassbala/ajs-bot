package providers

import (
	"net/url"
	"strings"
)

func NormalizeSource(source string) string {
	return strings.ToLower(strings.TrimSpace(source))
}

func NormalizeVacancy(source string, v RawVacancy) RawVacancy {
	v.Source = NormalizeSource(source)
	v.ExternalID = strings.TrimSpace(v.ExternalID)
	v.Description = normalizeDescription(v.Description)
	v.URL = canonicalVacancyURL(v.URL)
	if v.CanonicalURL = canonicalVacancyURL(v.CanonicalURL); v.CanonicalURL == nil {
		v.CanonicalURL = v.URL
	}
	if len(v.Raw) == 0 {
		v.Raw = []byte("{}")
	}
	return v
}

func normalizeDescription(input *string) *string {
	if input == nil {
		return nil
	}
	return strPtr(CollapseWhitespace(*input))
}

func canonicalVacancyURL(raw *string) *string {
	if raw == nil {
		return nil
	}
	parsed, err := url.Parse(strings.TrimSpace(*raw))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil
	}
	parsed.Host = strings.ToLower(parsed.Host)
	parsed.Fragment = ""
	query := parsed.Query()
	for key := range query {
		switch lower := strings.ToLower(key); {
		case strings.HasPrefix(lower, "utm_"), lower == "gclid", lower == "fbclid":
			query.Del(key)
		}
	}
	parsed.RawQuery = query.Encode()
	return strPtr(parsed.String())
}
