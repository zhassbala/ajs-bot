package digest

import (
	"net/url"
	"strings"
)

// NormalizeContactURLs expands bare LinkedIn/GitHub handles into full https URLs.
// Existing http(s) links are left unchanged (aside from trimming whitespace).
func NormalizeContactURLs(c *ContactInfo) {
	if c == nil {
		return
	}
	c.LinkedIn = normalizeLinkedIn(c.LinkedIn)
	c.GitHub = normalizeGitHub(c.GitHub)
}

func normalizeLinkedIn(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if hasHTTPScheme(s) {
		return s
	}
	s = strings.TrimPrefix(s, "@")
	lower := strings.ToLower(s)

	// Domain present without scheme: linkedin.com/in/..., www.linkedin.com/...
	if strings.Contains(lower, "linkedin.com") {
		return "https://" + strings.TrimPrefix(s, "//")
	}

	// Path-style: in/handle or /in/handle
	path := strings.TrimPrefix(s, "/")
	if strings.HasPrefix(strings.ToLower(path), "in/") {
		return "https://www.linkedin.com/" + path
	}

	handle := strings.Trim(s, "/")
	if handle == "" {
		return ""
	}
	return "https://www.linkedin.com/in/" + handle + "/"
}

func normalizeGitHub(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if hasHTTPScheme(s) {
		return s
	}
	s = strings.TrimPrefix(s, "@")
	lower := strings.ToLower(s)

	if strings.Contains(lower, "github.com") {
		return "https://" + strings.TrimPrefix(s, "//")
	}

	handle := strings.Trim(s, "/")
	if handle == "" {
		return ""
	}
	// Drop accidental path segments beyond the username for bare-ish inputs like "user/repo"
	if i := strings.IndexByte(handle, '/'); i > 0 {
		handle = handle[:i]
	}
	return "https://github.com/" + handle + "/"
}

func hasHTTPScheme(s string) bool {
	u, err := url.Parse(s)
	if err != nil {
		lower := strings.ToLower(s)
		return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "http" || scheme == "https"
}
