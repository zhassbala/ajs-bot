package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultModel     = "gpt-6-luna"
	RequestTimeout   = 30 * time.Second
	CVRequestTimeout = 90 * time.Second
	defaultEndpoint  = "https://api.openai.com/v1/responses"
	maxResponseBytes = 4 << 20
)

type ErrorKind string

const (
	ErrorMissingKey  ErrorKind = "missing_api_key"
	ErrorCanceled    ErrorKind = "canceled"
	ErrorTimeout     ErrorKind = "timeout"
	ErrorTransport   ErrorKind = "transport"
	ErrorAuth        ErrorKind = "authentication"
	ErrorRateLimited ErrorKind = "rate_limited"
	ErrorQuota       ErrorKind = "quota_exhausted"
	ErrorService     ErrorKind = "service_unavailable"
	ErrorRequest     ErrorKind = "invalid_request"
	ErrorRefusal     ErrorKind = "refused"
	ErrorIncomplete  ErrorKind = "incomplete"
	ErrorOutput      ErrorKind = "invalid_output"
)

// Error carries status metadata without retaining provider response text or a prompt.
type Error struct {
	Kind       ErrorKind
	StatusCode int
	RetryAfter time.Duration
	RequestID  string
}

func (e *Error) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("openai: %s (HTTP %d)", e.Kind, e.StatusCode)
	}
	return fmt.Sprintf("openai: %s", e.Kind)
}

func (e *Error) Is(target error) bool {
	switch target {
	case context.Canceled:
		return e.Kind == ErrorCanceled
	case context.DeadlineExceeded:
		return e.Kind == ErrorTimeout
	default:
		return false
	}
}

// IsRetryable tells the caller when retrying in its job queue can help.
func IsRetryable(err error) bool {
	var failure *Error
	if !errors.As(err, &failure) {
		return false
	}
	switch failure.Kind {
	case ErrorRateLimited, ErrorTimeout, ErrorTransport, ErrorService:
		return true
	default:
		return false
	}
}

// Usage contains only provider metadata. Reported distinguishes missing usage
// from an explicit report with zero tokens.
type Usage struct {
	Reported              bool
	Model                 string
	InputTokens           int
	CachedInputTokens     int
	OutputTokens          int
	ReasoningOutputTokens int
	TotalTokens           int
	RequestID             string
}

type Client struct {
	apiKey   string
	model    string
	endpoint string
	http     *http.Client
}

type Option func(*Client)

func WithEndpoint(url string) Option {
	return func(c *Client) { c.endpoint = url }
}

func WithModel(model string) Option {
	return func(c *Client) {
		if model := strings.TrimSpace(model); model != "" {
			c.model = model
		}
	}
}

func WithHTTPClient(client *http.Client) Option {
	return func(c *Client) {
		if client != nil {
			c.http = client
		}
	}
}

func NewClient(apiKey string, options ...Option) *Client {
	c := &Client{
		apiKey: strings.TrimSpace(apiKey), model: DefaultModel,
		endpoint: defaultEndpoint, http: &http.Client{},
	}
	for _, option := range options {
		option(c)
	}
	client := *c.http
	// A redirect could retransmit a paid request or send its body elsewhere.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.http = &client
	return c
}

func (c *Client) Model() string {
	if c == nil || c.model == "" {
		return DefaultModel
	}
	return c.model
}

func (c *Client) Configured() bool {
	return c != nil && c.apiKey != ""
}

type responsesRequest struct {
	Model        string        `json:"model"`
	Store        bool          `json:"store"`
	Instructions string        `json:"instructions"`
	Input        string        `json:"input"`
	Text         responsesText `json:"text"`
}

type responsesText struct {
	Format responsesFormat `json:"format"`
}

type responsesFormat struct {
	Type   string `json:"type"`
	Name   string `json:"name"`
	Strict bool   `json:"strict"`
	Schema schema `json:"schema"`
}

type apiErrorEnvelope struct {
	Code string `json:"code"`
}

type responsesResult struct {
	Model  string            `json:"model"`
	Status string            `json:"status"`
	Error  *apiErrorEnvelope `json:"error"`
	Output []struct {
		Type    string `json:"type"`
		Role    string `json:"role"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"output"`
	Usage *struct {
		InputTokens       int `json:"input_tokens"`
		OutputTokens      int `json:"output_tokens"`
		TotalTokens       int `json:"total_tokens"`
		InputTokensDetail struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"input_tokens_details"`
		OutputTokensDetail struct {
			ReasoningTokens int `json:"reasoning_tokens"`
		} `json:"output_tokens_details"`
	} `json:"usage"`
}

func (c *Client) generate(ctx context.Context, name, instructions, input string, format schema, result any, timeout time.Duration) (Usage, error) {
	usage := Usage{Model: c.Model()}
	if !c.Configured() {
		return usage, &Error{Kind: ErrorMissingKey}
	}
	if timeout <= 0 {
		timeout = RequestTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	body, err := json.Marshal(responsesRequest{
		Model: c.model, Store: false, Instructions: instructions, Input: input,
		Text: responsesText{Format: responsesFormat{Type: "json_schema", Name: name, Strict: true, Schema: format}},
	})
	if err != nil {
		return usage, &Error{Kind: ErrorRequest}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return usage, &Error{Kind: ErrorRequest}
	}
	// No automatic replay of the request body, including on transport errors.
	req.GetBody = nil
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return usage, &Error{Kind: transportError(err)}
	}
	defer resp.Body.Close()
	usage.RequestID = c.safeMetadata(resp.Header.Get("X-Request-Id"))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return usage, httpFailure(resp, usage.RequestID)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return usage, &Error{Kind: transportError(err), RequestID: usage.RequestID}
	}
	var parsed responsesResult
	if len(data) > maxResponseBytes || json.Unmarshal(data, &parsed) != nil {
		return usage, outputError(usage)
	}
	if model := c.safeMetadata(parsed.Model); model != "" {
		usage.Model = model
	}
	if report := parsed.Usage; report != nil {
		usage.Reported = true
		usage.InputTokens = max(0, report.InputTokens)
		usage.CachedInputTokens = min(usage.InputTokens, max(0, report.InputTokensDetail.CachedTokens))
		usage.OutputTokens = max(0, report.OutputTokens)
		usage.ReasoningOutputTokens = min(usage.OutputTokens, max(0, report.OutputTokensDetail.ReasoningTokens))
		usage.TotalTokens = max(0, report.TotalTokens)
	}
	if parsed.Status == "failed" && parsed.Error != nil {
		return usage, &Error{Kind: responseFailure(parsed.Error.Code), RequestID: usage.RequestID}
	}
	if parsed.Status == "incomplete" {
		return usage, &Error{Kind: ErrorIncomplete, RequestID: usage.RequestID}
	}
	if parsed.Status != "completed" {
		return usage, outputError(usage)
	}

	var output strings.Builder
	for _, item := range parsed.Output {
		if item.Type != "message" || item.Role != "assistant" {
			continue
		}
		for _, content := range item.Content {
			switch content.Type {
			case "refusal":
				return usage, &Error{Kind: ErrorRefusal, RequestID: usage.RequestID}
			case "output_text":
				output.WriteString(content.Text)
			}
		}
	}
	raw := []byte(output.String())
	if !format.valid(raw) || json.Unmarshal(raw, result) != nil {
		return usage, outputError(usage)
	}
	return usage, nil
}

func outputError(usage Usage) *Error {
	return &Error{Kind: ErrorOutput, RequestID: usage.RequestID}
}

func transportError(err error) ErrorKind {
	switch {
	case errors.Is(err, context.Canceled):
		return ErrorCanceled
	case errors.Is(err, context.DeadlineExceeded):
		return ErrorTimeout
	default:
		return ErrorTransport
	}
}

func httpFailure(resp *http.Response, requestID string) *Error {
	failure := &Error{StatusCode: resp.StatusCode, RequestID: requestID}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		failure.Kind = ErrorRateLimited
		var envelope struct {
			Error apiErrorEnvelope `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&envelope)
		if responseFailure(envelope.Error.Code) == ErrorQuota {
			failure.Kind = ErrorQuota
		}
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		failure.Kind = ErrorAuth
	case resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusConflict ||
		resp.StatusCode == http.StatusTooEarly || resp.StatusCode >= 500:
		failure.Kind = ErrorService
	default:
		failure.Kind = ErrorRequest
	}
	failure.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
	return failure
}

func responseFailure(code string) ErrorKind {
	switch code {
	case "insufficient_quota", "billing_hard_limit_reached":
		return ErrorQuota
	case "rate_limit_exceeded":
		return ErrorRateLimited
	case "server_error", "vector_store_timeout":
		return ErrorService
	default:
		return ErrorRequest
	}
}

func parseRetryAfter(value string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseUint(strings.TrimSpace(value), 10, 31); err == nil {
		return time.Duration(seconds) * time.Second
	}
	if retryAt, err := http.ParseTime(value); err == nil {
		return max(0, retryAt.Sub(now))
	}
	return 0
}

var metadataPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

func (c *Client) safeMetadata(value string) string {
	if !metadataPattern.MatchString(value) || strings.Contains(value, c.apiKey) {
		return ""
	}
	return value
}
