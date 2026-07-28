package digest

import "testing"

func TestNormalizeLinkedIn(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"", ""},
		{"rassul-bessimbekov", "https://www.linkedin.com/in/rassul-bessimbekov/"},
		{"@rassul-bessimbekov", "https://www.linkedin.com/in/rassul-bessimbekov/"},
		{"https://www.linkedin.com/in/rassul-bessimbekov/", "https://www.linkedin.com/in/rassul-bessimbekov/"},
		{"http://linkedin.com/in/foo", "http://linkedin.com/in/foo"},
		{"linkedin.com/in/foo", "https://linkedin.com/in/foo"},
		{"www.linkedin.com/in/foo", "https://www.linkedin.com/in/foo"},
		{"in/foo", "https://www.linkedin.com/in/foo"},
	}
	for _, tt := range tests {
		if got := normalizeLinkedIn(tt.in); got != tt.want {
			t.Errorf("normalizeLinkedIn(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestNormalizeGitHub(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"", ""},
		{"zhassbala", "https://github.com/zhassbala/"},
		{"@zhassbala", "https://github.com/zhassbala/"},
		{"https://github.com/zhassbala/", "https://github.com/zhassbala/"},
		{"http://github.com/zhassbala", "http://github.com/zhassbala"},
		{"github.com/zhassbala", "https://github.com/zhassbala"},
		{"www.github.com/zhassbala", "https://www.github.com/zhassbala"},
	}
	for _, tt := range tests {
		if got := normalizeGitHub(tt.in); got != tt.want {
			t.Errorf("normalizeGitHub(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
