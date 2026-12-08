package llm_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diartnovosella2/skillpath-go/internal/llm"
)

const okBody = `{"content":[{"type":"thinking","thinking":""},{"type":"text","text":" hello "}],"stop_reason":"end_turn"}`

// reply is one canned HTTP response.
type reply struct {
	status int
	body   string
	header map[string]string
}

// server answers each request with the next reply (the last one repeats)
// and counts the calls.
func server(t *testing.T, replies ...reply) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(calls.Add(1)) - 1
		rep := replies[min(n, len(replies)-1)]
		for k, v := range rep.header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(rep.status)
		w.Write([]byte(rep.body))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func newClient(url string) *llm.Client {
	return llm.New("test-key", llm.WithBaseURL(url), llm.WithRetry(1, time.Millisecond))
}

func TestCompleteSendsWellFormedRequest(t *testing.T) {
	var got map[string]any
	var header http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header = r.Header.Clone()
		if r.URL.Path != "/v1/messages" || r.Method != http.MethodPost {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(okBody))
	}))
	defer srv.Close()

	c := newClient(srv.URL)
	text, err := c.Complete(context.Background(), llm.Request{
		System: "sys", Prompt: "hi", MaxTokens: 100,
		Schema: map[string]any{"type": "object"},
	})
	if err != nil || text != "hello" {
		t.Fatalf("Complete = %q, %v", text, err)
	}

	for k, want := range map[string]string{
		"x-api-key":         "test-key",
		"anthropic-version": "2026-10-21",
		"anthropic-beta":    "server-side-fallback-2026-07-01",
		"Content-Type":      "application/json",
	} {
		if v := header.Get(k); v != want {
			t.Errorf("header %s = %q, want %q", k, v, want)
		}
	}
	if got["model"] != llm.DefaultModel || got["system"] != "sys" || got["max_tokens"] != 100.0 || got["fallbacks"] != "default" {
		t.Errorf("payload = %v", got)
	}
	oc, _ := got["output_config"].(map[string]any)
	format, _ := oc["format"].(map[string]any)
	if oc["effort"] != "low" || format["type"] != "json_schema" {
		t.Errorf("output_config = %v", oc)
	}
}

func TestCompleteOmitsFallbacksForOtherModels(t *testing.T) {
	var got map[string]any
	var beta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		beta = r.Header.Get("anthropic-beta")
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(okBody))
	}))
	defer srv.Close()

	c := llm.New("k", llm.WithBaseURL(srv.URL), llm.WithModel("claude-haiku-5-5"), llm.WithEffort(""))
	if _, err := c.Complete(context.Background(), llm.Request{Prompt: "hi"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["fallbacks"]; ok || beta != "" {
		t.Errorf("fallbacks sent for haiku: payload %v, beta %q", got, beta)
	}
	if _, ok := got["output_config"]; ok {
		t.Errorf("output_config sent with no effort and no schema: %v", got)
	}
}

func TestCompleteErrors(t *testing.T) {
	tests := []struct {
		name      string
		replies   []reply
		wantCalls int32
		check     func(error) bool
	}{
		{
			name:      "retry once on 429 then succeed",
			replies:   []reply{{status: 429, body: `{"error":{"type":"rate_limit_error"}}`}, {status: 200, body: okBody}},
			wantCalls: 2,
			check:     func(err error) bool { return err == nil },
		},
		{
			name:      "5xx twice gives a typed API error",
			replies:   []reply{{status: 529, body: `{"error":{"type":"overloaded_error","message":"busy"},"request_id":"req_1"}`}},
			wantCalls: 2,
			check: func(err error) bool {
				apiErr, ok := errors.AsType[*llm.APIError](err)
				return ok && apiErr.StatusCode == 529 && apiErr.Type == "overloaded_error" && apiErr.RequestID == "req_1" && apiErr.Temporary()
			},
		},
		{
			name:      "4xx is not retried",
			replies:   []reply{{status: 401, body: `{"error":{"type":"authentication_error","message":"invalid x-api-key"}}`}},
			wantCalls: 1,
			check: func(err error) bool {
				apiErr, ok := errors.AsType[*llm.APIError](err)
				return ok && apiErr.StatusCode == 401 && !apiErr.Temporary()
			},
		},
		{
			name:      "400 is sent once more without the fallback beta",
			replies:   []reply{{status: 400, body: `{"error":{"type":"invalid_request_error","message":"bad"}}`}},
			wantCalls: 2,
			check: func(err error) bool {
				apiErr, ok := errors.AsType[*llm.APIError](err)
				return ok && apiErr.StatusCode == 400 && apiErr.Message == "bad" && !apiErr.Temporary()
			},
		},
		{
			name:      "refusal",
			replies:   []reply{{status: 200, body: `{"content":[],"stop_reason":"refusal"}`}},
			wantCalls: 1,
			check:     func(err error) bool { return errors.Is(err, llm.ErrRefusal) },
		},
		{
			name:      "truncated",
			replies:   []reply{{status: 200, body: `{"content":[{"type":"text","text":"{\"a\":"}],"stop_reason":"max_tokens"}`}},
			wantCalls: 1,
			check:     func(err error) bool { return errors.Is(err, llm.ErrTruncated) },
		},
		{
			name:      "no text",
			replies:   []reply{{status: 200, body: `{"content":[{"type":"text","text":"  "}],"stop_reason":"end_turn"}`}},
			wantCalls: 1,
			check:     func(err error) bool { return errors.Is(err, llm.ErrEmpty) },
		},
		{
			name:      "garbage body",
			replies:   []reply{{status: 200, body: `<html>`}},
			wantCalls: 1,
			check:     func(err error) bool { return err != nil },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, calls := server(t, tt.replies...)
			_, err := newClient(srv.URL).Complete(context.Background(), llm.Request{Prompt: "hi"})
			if !tt.check(err) {
				t.Fatalf("unexpected error: %v", err)
			}
			if calls.Load() != tt.wantCalls {
				t.Fatalf("calls = %d, want %d", calls.Load(), tt.wantCalls)
			}
		})
	}
}

func TestCompleteNoKey(t *testing.T) {
	_, err := llm.New("").Complete(context.Background(), llm.Request{Prompt: "hi"})
	if !errors.Is(err, llm.ErrNoAPIKey) {
		t.Fatalf("err = %v, want ErrNoAPIKey", err)
	}
}

func TestCompleteHonoursContextDeadline(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := newClient(srv.URL).Complete(ctx, llm.Request{Prompt: "hi"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("Complete did not stop at the deadline")
	}
}
