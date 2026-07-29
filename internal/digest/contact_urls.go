package digest

import (
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"unicode"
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

var emailLike = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

// ValidateEmail returns normalized email or an error message for the user.
func ValidateEmail(s string) (string, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", "Email looks empty — try again."
	}
	addr, err := mail.ParseAddress(s)
	if err != nil || !emailLike.MatchString(addr.Address) {
		return "", "That doesn’t look like an email — try again (e.g. name@example.com)."
	}
	return addr.Address, ""
}

// NormalizePhone keeps leading + and digits; ValidatePhone checks length.
func NormalizePhone(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for i, r := range s {
		if unicode.IsDigit(r) {
			b.WriteRune(r)
			continue
		}
		if r == '+' && i == 0 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ValidatePhone returns normalized phone or a user-facing error.
func ValidatePhone(s string) (string, string) {
	n := NormalizePhone(s)
	digits := 0
	for _, r := range n {
		if unicode.IsDigit(r) {
			digits++
		}
	}
	if digits < 8 || digits > 15 {
		return "", "Phone needs 8–15 digits — try again."
	}
	return n, ""
}

// ValidateLinkedIn normalizes then checks host/path.
func ValidateLinkedIn(s string) (string, string) {
	n := normalizeLinkedIn(s)
	if n == "" {
		return "", "LinkedIn URL looks empty — try again."
	}
	u, err := url.Parse(n)
	if err != nil || u.Host == "" {
		return "", "That doesn’t look like a LinkedIn URL — try again."
	}
	host := strings.ToLower(u.Host)
	if !strings.Contains(host, "linkedin.com") {
		return "", "Need a linkedin.com URL — try again."
	}
	if strings.Trim(u.Path, "/") == "" {
		return "", "LinkedIn URL needs a profile path (e.g. /in/you)."
	}
	return n, ""
}

// ValidateGitHub normalizes then checks host/path.
func ValidateGitHub(s string) (string, string) {
	n := normalizeGitHub(s)
	if n == "" {
		return "", "GitHub URL looks empty — try again."
	}
	u, err := url.Parse(n)
	if err != nil || u.Host == "" {
		return "", "That doesn’t look like a GitHub URL — try again."
	}
	host := strings.ToLower(u.Host)
	if !strings.Contains(host, "github.com") {
		return "", "Need a github.com URL — try again."
	}
	if strings.Trim(u.Path, "/") == "" {
		return "", "GitHub URL needs a username path."
	}
	return n, ""
}
