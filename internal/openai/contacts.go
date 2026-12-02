package openai

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"

	"cv-extractor/internal/digest"
)

var (
	emailPattern    = regexp.MustCompile(`(?i)[\p{L}\p{N}.!#$%&'*+/=?^_\x60{|}~-]+@[\p{L}\p{N}][\p{L}\p{N}-]*(?:\.[\p{L}\p{N}][\p{L}\p{N}-]*)+`)
	linkedInPattern = regexp.MustCompile(`(?i)(?:https?://)?(?:[a-z0-9-]+\.)?linkedin\.com/in/[^\s<>"|,;)\]}]+`)
	githubPattern   = regexp.MustCompile(`(?i)(?:https?://)?(?:www\.)?github\.com/[a-z0-9][a-z0-9-]*(?:[^\s<>"|,;)\]}]*)`)
	linkedInLabel   = regexp.MustCompile(`(?im)(\blinkedin[ \t]*:[ \t]*)((?:/?in/|@)?[a-z0-9][a-z0-9_.-]*)([ \t]*(?:\r?$|[,|;]))`)
	githubLabel     = regexp.MustCompile(`(?im)(\bgithub[ \t]*:[ \t]*)(@?[a-z0-9][a-z0-9-]*)([ \t]*(?:\r?$|[,|;]))`)
	phonePattern    = regexp.MustCompile(`\+?(?:\([0-9]{1,4}\)[\t .-]?)?[0-9](?:[\t .()\x{00A0}-]{0,3}[0-9]){7,14}(?:[ \t]*(?:x|ext\.?)[ \t]*[0-9]{1,6})?`)
	phoneExtension  = regexp.MustCompile(`(?i)[ \t]*(?:x|ext\.?)[ \t]*[0-9]{1,6}$`)
	yearRange       = regexp.MustCompile(`^(?:19|20)[0-9]{2}[ \t]*-[ \t]*(?:19|20)[0-9]{2}$`)
	datePattern     = regexp.MustCompile(`^(?:[0-9]{4}[.-][0-9]{1,2}[.-][0-9]{1,2}|[0-9]{1,2}[.-][0-9]{1,2}[.-][0-9]{4})$`)
	webURLPattern   = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s<>"|,;)\]}]+`)
	socialPattern   = regexp.MustCompile(`(?i)(?:https?://)?(?:t\.me|telegram\.me|wa\.me|skype\.com)/[^\s<>"|,;)\]}]+`)
	addressPattern  = regexp.MustCompile(`(?im)^([ \t]*(?:full name|name|candidate name|street address|mailing address)[ \t]*:[ \t]*)[^\r\n]+`)
	jsonString      = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
)

// redactContacts substitutes recognizable contacts before CV text is sent.
// The first valid value for each supported contact field is retained locally.
func redactContacts(input string) (string, digest.ContactInfo) {
	var contact digest.ContactInfo
	input = emailPattern.ReplaceAllStringFunc(input, func(value string) string {
		if contact.Email == "" {
			contact.Email, _ = digest.ValidateEmail(value)
		}
		return "[[CONTACT_EMAIL]]"
	})
	input = redactContactURL(input, linkedInPattern, linkedInLabel, "[[CONTACT_LINKEDIN]]", "linkedin.com", &contact.LinkedIn, digest.ValidateLinkedIn)
	input = redactContactURL(input, githubPattern, githubLabel, "[[CONTACT_GITHUB]]", "github.com", &contact.GitHub, digest.ValidateGitHub)
	input = socialPattern.ReplaceAllString(input, "[[CONTACT_LINK]]")
	input = webURLPattern.ReplaceAllString(input, "[[CONTACT_LINK]]")
	input = redactPhones(input, &contact.Phone)
	input = addressPattern.ReplaceAllString(input, "${1}[[CONTACT_DETAIL]]")
	return input, contact
}

// removeKnownContacts also covers older profiles that put a known contact in
// a free-form candidate fact. The caller has already omitted the contact block.
func removeKnownContacts(input string, contact digest.ContactInfo) string {
	contacts := []struct {
		value       string
		placeholder string
	}{
		{contact.Email, "[[CONTACT_EMAIL]]"},
		{contact.Phone, "[[CONTACT_PHONE]]"},
		{contact.LinkedIn, "[[CONTACT_LINKEDIN]]"},
		{contact.GitHub, "[[CONTACT_GITHUB]]"},
	}
	var substitutions []string
	for _, item := range contacts {
		value := strings.TrimSpace(item.value)
		if len(value) < 8 {
			continue
		}
		encoded, _ := json.Marshal(value)
		substitutions = append(substitutions, string(encoded[1:len(encoded)-1]), item.placeholder)
	}
	if len(substitutions) == 0 {
		return input
	}
	return jsonString.ReplaceAllStringFunc(input, strings.NewReplacer(substitutions...).Replace)
}

func redactContactURL(input string, urls, labels *regexp.Regexp, placeholder, domain string, target *string, validate func(string) (string, string)) string {
	input = urls.ReplaceAllStringFunc(input, func(raw string) string {
		raw = strings.TrimRight(raw, "./!?")
		candidate, _ := validate(raw)
		if *target == "" && isProfileURL(candidate, domain) {
			*target = candidate
		}
		return placeholder
	})
	return labels.ReplaceAllStringFunc(input, func(line string) string {
		parts := labels.FindStringSubmatch(line)
		if *target == "" {
			*target, _ = validate(parts[2])
		}
		return parts[1] + placeholder + parts[3]
	})
}

func isProfileURL(value, domain string) bool {
	link, err := url.Parse(value)
	if err != nil {
		return false
	}
	host := strings.ToLower(link.Hostname())
	if host != domain && !strings.HasSuffix(host, "."+domain) {
		return false
	}
	parts := strings.Split(strings.Trim(link.Path, "/"), "/")
	if domain == "github.com" {
		return len(parts) == 1 && parts[0] != ""
	}
	return len(parts) == 2 && strings.EqualFold(parts[0], "in") && parts[1] != ""
}

func redactPhones(input string, target *string) string {
	var out strings.Builder
	end := 0
	for _, span := range phonePattern.FindAllStringIndex(input, -1) {
		start, finish := span[0], span[1]
		number := input[start:finish]
		if (start > 0 && asciiWord(input[start-1])) || (finish < len(input) && asciiWord(input[finish])) ||
			yearRange.MatchString(number) || datePattern.MatchString(number) {
			continue
		}
		normalized, message := digest.ValidatePhone(phoneExtension.ReplaceAllString(number, ""))
		if message != "" {
			continue
		}
		if *target == "" {
			*target = normalized
		}
		out.WriteString(input[end:start])
		out.WriteString("[[CONTACT_PHONE]]")
		end = finish
	}
	out.WriteString(input[end:])
	return out.String()
}

func asciiWord(char byte) bool {
	return char >= '0' && char <= '9' || char >= 'A' && char <= 'Z' ||
		char >= 'a' && char <= 'z' || char == '_'
}
