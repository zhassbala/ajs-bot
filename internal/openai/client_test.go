package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"cv-extractor/internal/digest"
	"cv-extractor/internal/forms"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func newFixture(handler fixtureTransport, options ...Option) *Client {
	base := []Option{
		WithEndpoint("https://fixture.invalid/v1/responses"),
		WithHTTPClient(&http.Client{Transport: handler}),
	}
	return NewClient("synthetic-test-key", append(base, options...)...)
}

func apiResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status, Body: io.NopCloser(strings.NewReader(body)),
		Header: http.Header{"X-Request-Id": {"req_synthetic"}},
	}
}

func completed(t *testing.T, text string) *http.Response {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"status": "completed", "model": "gpt-6-luna-2026-01-01",
		"usage": map[string]any{
			"input_tokens": 32, "output_tokens": 18, "total_tokens": 50,
			"input_tokens_details":  map[string]int{"cached_tokens": 4},
			"output_tokens_details": map[string]int{"reasoning_tokens": 3},
		},
		"output": []any{
			map[string]string{"type": "reasoning"},
			map[string]any{
				"type": "message", "role": "assistant",
				"content": []map[string]string{{"type": "output_text", "text": text}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return apiResponse(http.StatusOK, string(body))
}

const syntheticProfile = `{
    "candidate": {
        "primary_role": {"value":"Go developer","confidence":1},
        "seniority": {"value":"","confidence":0},
        "years_experience":{"value":4,"confidence":0.9},
        "skills":{
            "languages":[{"name":"go","confidence":1}],
            "frameworks":[],"databases":[],"cloud":[],"testing":[],"devops":[],"tools":[]
        },
        "domains":[]
    },
    "search":{
        "queries":["Go developer"],"must_have":["go"],"nice_to_have":[],
        "exclude_keywords":[],"minimum_match_score":75
    },
    "preferences":{
        "spoken_languages":[],"region":{"value":"","confidence":0},
        "timezone":{"value":"","confidence":0},"preferred_industries":[]
    }
}`

func TestGenerateProfileUsesStructuredOutputAndKeepsContactsLocal(t *testing.T) {
	client := newFixture(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer synthetic-test-key" {
			t.Fatal("request method, URL or Authorization was incorrect")
		}
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) > CVRequestTimeout || time.Until(deadline) < CVRequestTimeout-time.Second {
			t.Fatal("the request did not receive the CV model timeout")
		}
		var body struct {
			Model string `json:"model"`
			Store *bool  `json:"store"`
			Input string `json:"input"`
			Text  struct {
				Format struct {
					Name   string          `json:"name"`
					Type   string          `json:"type"`
					Strict bool            `json:"strict"`
					Schema json.RawMessage `json:"schema"`
				} `json:"format"`
			} `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Model != DefaultModel || body.Store == nil || *body.Store || body.Text.Format.Name != "cv_profile" ||
			body.Text.Format.Type != "json_schema" || !body.Text.Format.Strict {
			t.Fatal("request omitted required Responses API options")
		}
		for _, private := range []string{"person@example.test", "555-123-4567", "example-candidate", "Example Person", "example-dev", "personal.example.test"} {
			if strings.Contains(body.Input, private) {
				t.Fatal("request contains a private contact")
			}
		}
		for _, preserved := range []string{"Go developer", "2020 - 2024", "[[CONTACT_EMAIL]]", "[[CONTACT_PHONE]]"} {
			if !strings.Contains(body.Input, preserved) {
				t.Fatalf("request missing %q", preserved)
			}
		}
		var wire schema
		if err := json.Unmarshal(body.Text.Format.Schema, &wire); err != nil {
			t.Fatal(err)
		}
		assertStrictSchema(t, wire)
		if _, found := wire.Properties["contact"]; found {
			t.Fatal("contact data should not be requested from the model")
		}
		return completed(t, syntheticProfile), nil
	})
	profile, usage, err := client.GenerateProfile(context.Background(), `Full Name: Example Person
Go developer
2020 - 2024
person@example.test | +1 (555) 123-4567 | linkedin.com/in/example-candidate
GitHub: @example-dev
Portfolio: https://personal.example.test`)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Candidate.PrimaryRole.Value != "Go developer" || profile.Contact.Email != "person@example.test" ||
		profile.Contact.Phone != "+15551234567" || !strings.Contains(profile.Contact.LinkedIn, "example-candidate") ||
		!strings.Contains(profile.Contact.GitHub, "example-dev") {
		t.Fatal("profile did not keep extracted candidate and local contact values")
	}
	if usage != (Usage{Reported: true, Model: "gpt-6-luna-2026-01-01", InputTokens: 32, CachedInputTokens: 4,
		OutputTokens: 18, ReasoningOutputTokens: 3, TotalTokens: 50, RequestID: "req_synthetic"}) {
		t.Fatalf("unexpected usage %+v", usage)
	}
}

func assertStrictSchema(t *testing.T, wire schema) {
	t.Helper()
	switch wire.Type {
	case "object":
		if wire.AdditionalProperties == nil || *wire.AdditionalProperties || len(wire.Required) != len(wire.Properties) {
			t.Fatal("object schema does not require all its properties")
		}
		for _, name := range wire.Required {
			child, ok := wire.Properties[name]
			if !ok {
				t.Fatalf("property %q absent from schema", name)
			}
			assertStrictSchema(t, child)
		}
	case "array":
		if wire.Items == nil {
			t.Fatal("array schema missing item format")
		}
		assertStrictSchema(t, *wire.Items)
	}
}

func TestTypedResponseFailuresDoNotEchoProviderText(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      string
		want      ErrorKind
		retry     bool
		usage     bool
		wantDelay time.Duration
	}{
		{"refusal", 200, `{"status":"completed","usage":{},"output":[{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":"private prompt text"}]}]}`, ErrorRefusal, false, true, 0},
		{"empty response", 200, `{}`, ErrorOutput, false, false, 0},
		{"incomplete", 200, `{"status":"incomplete","usage":{"input_tokens":12},"output":[]}`, ErrorIncomplete, false, true, 0},
		{"rate limit", 429, `{"error":{"code":"rate_limit_exceeded","message":"private prompt text"}}`, ErrorRateLimited, true, false, 11 * time.Second},
		{"quota", 429, `{"error":{"code":"insufficient_quota","message":"private prompt text"}}`, ErrorQuota, false, false, 0},
		{"server", 503, `private prompt text`, ErrorService, true, false, 0},
		{"redirect", 307, `private prompt text`, ErrorRequest, false, false, 0},
		{"auth", 401, `private prompt text`, ErrorAuth, false, false, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := newFixture(func(*http.Request) (*http.Response, error) {
				calls++
				response := apiResponse(tc.status, tc.body)
				if tc.wantDelay != 0 {
					response.Header.Set("Retry-After", "11")
				}
				if tc.status == http.StatusTemporaryRedirect {
					response.Header.Set("Location", "https://fixture.invalid/redirect")
				}
				return response, nil
			})
			_, usage, err := client.GenerateProfile(context.Background(), "private CV input")
			var failure *Error
			if !errors.As(err, &failure) || failure.Kind != tc.want || failure.RetryAfter != tc.wantDelay ||
				IsRetryable(err) != tc.retry || usage.Reported != tc.usage || calls != 1 {
				t.Fatalf("failure=%+v usage=%+v calls=%d", failure, usage, calls)
			}
			for _, private := range []string{"private", "synthetic-test-key"} {
				if strings.Contains(err.Error(), private) {
					t.Fatal("error string exposes request or provider text")
				}
			}
		})
	}
}

func TestGenerateHonorsCallerCancellationAndDeadline(t *testing.T) {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		t.Run(cause.Error(), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			if cause == context.DeadlineExceeded {
				cancel()
				ctx, cancel = context.WithTimeout(context.Background(), 5*time.Millisecond)
			}
			defer cancel()
			started := make(chan struct{})
			client := newFixture(func(r *http.Request) (*http.Response, error) {
				close(started)
				<-r.Context().Done()
				return nil, r.Context().Err()
			})
			if cause == context.Canceled {
				go func() {
					<-started
					cancel()
				}()
			}
			_, _, err := client.GenerateProfile(ctx, "private CV input")
			if !errors.Is(err, cause) || IsRetryable(err) != (cause == context.DeadlineExceeded) {
				t.Fatalf("expected %v, got %v", cause, err)
			}
		})
	}
}

func TestGenerateAnswersValidatesKindsOptionsAndOmission(t *testing.T) {
	client := newFixture(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil || strings.Contains(string(body), "secret@example.test") {
			t.Fatal("form fixture request leaked a contact")
		}
		return completed(t, `{"answers":[
		    {"field_id":"why","answer":"Built Go services","selected_options":[],"kind":"answered"},
		    {"field_id":"language","answer":"","selected_options":["unauthorized"],"kind":"answered"},
		    {"field_id":"salary","answer":"150000","selected_options":[],"kind":"answered"},
		    {"field_id":"leak","answer":"secret@example.test","selected_options":[],"kind":"answered"}
		]}`), nil
	}, WithModel("fixture-model"))
	if !client.Configured() || client.Model() != "fixture-model" {
		t.Fatal("configured model was lost")
	}
	fields := []forms.Field{
		{ID: "why", Label: "Why this role?"},
		{ID: "language", Type: "multiple", Options: []forms.Option{{Name: "Go", Value: "go"}}},
		{ID: "salary", Label: "What is your expected salary?"},
		{ID: "leak", Label: "Anything else?"},
		{ID: "omitted", Label: "Missing question"},
	}
	profile := digest.CVProfile{Contact: digest.ContactInfo{Email: "secret@example.test"}}
	profile.Candidate.Domains = []digest.SkillItem{{Name: "project notes from secret@example.test"}}
	result, usage, err := client.GenerateAnswers(context.Background(), profile, digest.JobContext{}, fields)
	if err != nil || !usage.Reported || len(result) != len(fields) {
		t.Fatalf("unexpected answer result %v", err)
	}
	if result[0].Kind != digest.AnswerKindAnswered || result[0].Answer != "Built Go services" {
		t.Fatal("valid answer was lost")
	}
	for i, answer := range result[1:] {
		if answer.FieldID != fields[i+1].ID || answer.Kind != digest.AnswerKindNeedsUserInput ||
			answer.Answer != "" || len(answer.SelectedOptions) != 0 {
			t.Fatal("unknown or invalid answer was not cleared")
		}
	}
}

func TestGenerateJobContextNormalizesFacts(t *testing.T) {
	client := newFixture(func(r *http.Request) (*http.Response, error) {
		var body struct {
			Input string `json:"input"`
			Text  struct {
				Format struct {
					Name string `json:"name"`
				} `json:"format"`
			} `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil ||
			len([]rune(body.Input)) != 6000 || body.Text.Format.Name != "job_context" {
			t.Fatal("vacancy request lost its format or input limit")
		}
		return completed(t, `{
			"required_stack":[" Go ","GO"],"nice_stack":[],"seniority":"Senior","role":"Go Engineer",
			"industry":[],"sensitive_categories":[],"required_languages":[],"eligible_regions":["Kazakhstan"],
			"timezone_requirement":"UTC+5","visa_sponsorship":"unknown","relocation_support":"no",
			"salary_min":0,"salary_max":0,"salary_currency":"","salary_period":""
		}`), nil
	})
	job, usage, err := client.GenerateJobContext(context.Background(), strings.Repeat("в", 6100))
	if err != nil || !usage.Reported || job.Role != "go engineer" || job.Seniority != "senior" ||
		len(job.RequiredStack) != 1 || job.RequiredStack[0] != "go" ||
		len(job.EligibleRegions) != 1 || job.EligibleRegions[0] != "kazakhstan" {
		t.Fatalf("unexpected vacancy extraction: %v", err)
	}
}

func TestMalformedOutputRetainsUsage(t *testing.T) {
	for _, output := range []string{
		"{}", "null", `{"answers":[]}`, `{"answers":[{"field_id":"why","answer":"x","kind":"answered"}]}`,
	} {
		client := newFixture(func(*http.Request) (*http.Response, error) {
			return completed(t, output), nil
		})
		_, usage, err := client.GenerateAnswers(context.Background(), digest.CVProfile{}, digest.JobContext{}, []forms.Field{{ID: "why"}})
		var failure *Error
		if !errors.As(err, &failure) || failure.Kind != ErrorOutput || !usage.Reported || usage.TotalTokens != 50 {
			t.Errorf("did not reject invalid output while keeping usage: %+v, %v", usage, err)
		}
	}
}

func TestAssessmentAllowsPartialUnknownAndRejectsUnknownEvidence(t *testing.T) {
	input := AssessmentInput{
		Requirements: []Requirement{{ID: "r1", Text: "Go and PostgreSQL"}, {ID: "r2", Text: "Kubernetes"}},
		Facts:        []Fact{{ID: "f1", Text: "Built Go services"}},
	}
	const output = `{"assessments":[
	    {"requirement_id":"r2","status":"unknown","fact_ids":[]},
	    {"requirement_id":"r1","status":"partial","fact_ids":["f1"]}
	]}`
	client := newFixture(func(*http.Request) (*http.Response, error) { return completed(t, output), nil })
	result, _, err := client.AssessRequirements(context.Background(), input)
	if err != nil || len(result) != 2 || result[0].Status != AssessmentPartial ||
		result[0].FactIDs[0] != "f1" || result[1].Status != AssessmentUnknown {
		t.Fatalf("valid assessments lost: %v", err)
	}
	client = newFixture(func(*http.Request) (*http.Response, error) {
		return completed(t, strings.Replace(output, "f1", "unprovided", 1)), nil
	})
	_, usage, err := client.AssessRequirements(context.Background(), input)
	var failure *Error
	if !errors.As(err, &failure) || failure.Kind != ErrorOutput || !usage.Reported {
		t.Fatalf("unknown reference was not rejected: %v", err)
	}
}

func TestRetryAfterHTTPDate(t *testing.T) {
	base := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	retry := base.Add(time.Minute).Format(http.TimeFormat)
	if got := parseRetryAfter(retry, base); got != time.Minute {
		t.Fatalf("retry after was %s", got)
	}
}
