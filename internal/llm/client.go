// Package llm is a minimal client for the Anthropic Messages API, written
// against net/http so the service has no third-party dependencies. It
// supports exactly what the agent needs: one user prompt, an optional system
// prompt and an optional JSON schema for structured output.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Defaults for the client.
const (
	DefaultBaseURL = "https://api.anthropic.com"
	DefaultModel   = "claude-opus-5-5"
	DefaultEffort  = "low"
	apiVersion     = "2026-10-21"
	fallbackBeta   = "server-side-fallback-2026-07-01"
	maxErrorBody   = 64 << 10
	maxBody        = 4 << 20
)

// Sentinel errors. Use errors.Is to check for them.
var (
	ErrNoAPIKey  = errors.New("llm: no API key configured")
	ErrRefusal   = errors.New("llm: model declined the request")
	ErrTruncated = errors.New("llm: response hit max_tokens")
	ErrEmpty     = errors.New("llm: response has no text")
)

// APIError is a non-2xx response from the API.
type APIError struct {
	StatusCode int
	Type       string // e.g. "rate_limit_error", "overloaded_error"
	Message    string
	RequestID  string
	retryAfter time.Duration
}

func (e *APIError) Error() string {
	msg := fmt.Sprintf("llm: API error %d", e.StatusCode)
	if e.Type != "" {
		msg += " " + e.Type
	}
	if e.Message != "" {
		msg += ": " + e.Message
	}
	return msg
}

// Temporary reports whether retrying the same request may succeed.
func (e *APIError) Temporary() bool {
	return e.StatusCode == http.StatusTooManyRequests || e.StatusCode >= 500
}

// Request is one completion request.
type Request struct {
	System    string
	Prompt    string
	MaxTokens int
	// Schema, if set, asks for structured output matching this JSON schema;
	// the returned text is then a JSON document.
	Schema map[string]any
}

// Client calls the Messages API. The zero value is not usable; call New.
type Client struct {
	apiKey     string
	model      string
	effort     string
	baseURL    string
	httpClient *http.Client
	retries    int
	backoff    time.Duration
}

// Option configures a Client.
type Option func(*Client)

// WithModel sets the model id. Empty keeps the default.
func WithModel(m string) Option {
	return func(c *Client) {
		if m != "" {
			c.model = m
		}
	}
}

// WithEffort sets output_config.effort; empty leaves it to the API default.
func WithEffort(e string) Option { return func(c *Client) { c.effort = e } }

// WithBaseURL points the client at another host (used by tests).
func WithBaseURL(u string) Option {
	return func(c *Client) { c.baseURL = strings.TrimRight(u, "/") }
}

// WithHTTPClient replaces the HTTP client.
func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.httpClient = h } }

// WithRetry sets how many times a temporary failure is retried and the wait
// before each retry.
func WithRetry(n int, backoff time.Duration) Option {
	return func(c *Client) { c.retries, c.backoff = n, backoff }
}

// New returns a client. An empty apiKey is allowed: every call then fails
// with ErrNoAPIKey, which the agent turns into its fallback.
func New(apiKey string, opts ...Option) *Client {
	c := &Client{
		apiKey:     apiKey,
		model:      DefaultModel,
		effort:     DefaultEffort,
		baseURL:    DefaultBaseURL,
		httpClient: &http.Client{},
		retries:    1,
		backoff:    500 * time.Millisecond,
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// Model returns the model id requests are sent to.
func (c *Client) Model() string { return c.model }

// Configured reports whether an API key is set.
func (c *Client) Configured() bool { return c.apiKey != "" }

// Complete sends the request and returns the concatenated text of the
// response. Temporary failures (429, 5xx, network errors) are retried; the
// context bounds the total time including retries.
func (c *Client) Complete(ctx context.Context, req Request) (string, error) {
	if c.apiKey == "" {
		return "", ErrNoAPIKey
	}
	p := c.payload(req)
	body, err := json.Marshal(p)
	if err != nil {
		return "", fmt.Errorf("llm: encode request: %w", err)
	}
	beta := p.Fallbacks != ""

	for attempt := 0; ; attempt++ {
		text, err := c.do(ctx, body, beta)
		if err != nil && beta && isBadRequest(err) {
			// Some organizations are not enabled for the server-side
			// fallback beta, which the API answers with a 400. Send the
			// request once more without it before giving up.
			p.Fallbacks, beta = "", false
			if body, err = json.Marshal(p); err != nil {
				return "", fmt.Errorf("llm: encode request: %w", err)
			}
			text, err = c.do(ctx, body, false)
		}
		if err == nil || attempt >= c.retries || !retryable(ctx, err) {
			return text, err
		}
		wait := c.backoff
		if apiErr, ok := errors.AsType[*APIError](err); ok && apiErr.retryAfter > 0 {
			wait = min(apiErr.retryAfter, 2*time.Second)
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("llm: waiting to retry: %w", context.Cause(ctx))
		case <-time.After(wait):
		}
	}
}

func isBadRequest(err error) bool {
	apiErr, ok := errors.AsType[*APIError](err)
	return ok && apiErr.StatusCode == http.StatusBadRequest
}

func retryable(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	if apiErr, ok := errors.AsType[*APIError](err); ok {
		return apiErr.Temporary()
	}
	_, isNet := errors.AsType[net.Error](err)
	return isNet
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type payload struct {
	Model        string         `json:"model"`
	MaxTokens    int            `json:"max_tokens"`
	System       string         `json:"system,omitempty"`
	Messages     []message      `json:"messages"`
	OutputConfig map[string]any `json:"output_config,omitempty"`
	Fallbacks    string         `json:"fallbacks,omitempty"`
}

func (c *Client) payload(req Request) payload {
	p := payload{
		Model:     c.model,
		MaxTokens: req.MaxTokens,
		System:    req.System,
		Messages:  []message{{Role: "user", Content: req.Prompt}},
	}
	if p.MaxTokens <= 0 {
		p.MaxTokens = 8000
	}
	oc := map[string]any{}
	if c.effort != "" {
		oc["effort"] = c.effort
	}
	if req.Schema != nil {
		oc["format"] = map[string]any{"type": "json_schema", "schema": req.Schema}
	}
	if len(oc) > 0 {
		p.OutputConfig = oc
	}
	if supportsServerFallback(c.model) {
		// On a safety decline the API re-runs the request on a fallback
		// model inside the same call instead of returning a refusal.
		p.Fallbacks = "default"
	}
	return p
}

// supportsServerFallback lists the models that accept fallbacks: "default".
func supportsServerFallback(model string) bool {
	switch model {
	case "claude-opus-5-5", "claude-opus-5", "claude-fable-5-2", "claude-fable-5-1", "claude-sonnet-5-5":
		return true
	}
	return false
}

type response struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StopReason string `json:"stop_reason"`
}

type errorBody struct {
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
	RequestID string `json:"request_id"`
}

func (c *Client) do(ctx context.Context, body []byte, beta bool) (string, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("llm: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", c.apiKey)
	httpReq.Header.Set("anthropic-version", apiVersion)
	if beta {
		httpReq.Header.Set("anthropic-beta", fallbackBeta)
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("llm: send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode/100 != 2 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		apiErr := &APIError{StatusCode: resp.StatusCode, RequestID: resp.Header.Get("request-id")}
		var eb errorBody
		if json.Unmarshal(raw, &eb) == nil {
			apiErr.Type, apiErr.Message = eb.Error.Type, eb.Error.Message
			if eb.RequestID != "" {
				apiErr.RequestID = eb.RequestID
			}
		}
		if secs, err := strconv.Atoi(resp.Header.Get("retry-after")); err == nil {
			apiErr.retryAfter = time.Duration(secs) * time.Second
		}
		return "", apiErr
	}

	var r response
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&r); err != nil {
		return "", fmt.Errorf("llm: decode response: %w", err)
	}
	switch r.StopReason {
	case "refusal":
		return "", ErrRefusal
	case "max_tokens":
		return "", ErrTruncated
	}
	var sb strings.Builder
	for _, block := range r.Content {
		if block.Type == "text" {
			sb.WriteString(block.Text)
		}
	}
	text := strings.TrimSpace(sb.String())
	if text == "" {
		return "", ErrEmpty
	}
	return text, nil
}
