// Package agent holds the LLM features of skillpath: drafting a profile from
// a free-text bio, mapping a project description to skills, writing coaching
// notes and explaining path changes.
//
// Every feature has a deterministic fallback. Whatever goes wrong with the
// LLM (no key, timeout, HTTP error, refusal, invalid JSON, unknown skill ids)
// the caller still gets a useful result, labelled with its source and the
// reason for the fallback. LLM output is treated as untrusted input.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"github.com/diartnovosella2/skillpath-go/internal/goal"
	"github.com/diartnovosella2/skillpath-go/internal/graph"
	"github.com/diartnovosella2/skillpath-go/internal/llm"
	"github.com/diartnovosella2/skillpath-go/internal/profile"
)

// Completer is the one LLM call the agent needs. *llm.Client implements it;
// tests use fakes.
type Completer interface {
	Complete(ctx context.Context, req llm.Request) (string, error)
}

// CompleterFunc adapts a function to Completer.
type CompleterFunc func(ctx context.Context, req llm.Request) (string, error)

// Complete calls f.
func (f CompleterFunc) Complete(ctx context.Context, req llm.Request) (string, error) {
	return f(ctx, req)
}

// ErrForcedFailure is returned instead of calling the LLM while the force-fail
// switch is on (LLM_FORCE_FAIL=1 or the toggle in the UI).
var ErrForcedFailure = errors.New("LLM forced to fail")

// errInvalidOutput marks LLM answers that parsed but could not be used.
var errInvalidOutput = errors.New("invalid LLM output")

// DefaultTimeout bounds one agent call, retries included.
const DefaultTimeout = 20 * time.Second

// Agent runs the LLM features. It is safe for concurrent use.
type Agent struct {
	llm     Completer
	graph   *graph.Graph
	goals   *goal.Catalog
	timeout time.Duration
	log     *slog.Logger

	forceFail atomic.Bool
}

// Option configures an Agent.
type Option func(*Agent)

// WithTimeout sets the per-call timeout.
func WithTimeout(d time.Duration) Option {
	return func(a *Agent) {
		if d > 0 {
			a.timeout = d
		}
	}
}

// WithLogger sets the logger used to report LLM failures.
func WithLogger(l *slog.Logger) Option { return func(a *Agent) { a.log = l } }

// WithForceFail starts the agent with the force-fail switch on.
func WithForceFail(on bool) Option { return func(a *Agent) { a.forceFail.Store(on) } }

// New returns an agent. c may be nil, which behaves like a missing API key.
func New(c Completer, g *graph.Graph, goals *goal.Catalog, opts ...Option) *Agent {
	a := &Agent{llm: c, graph: g, goals: goals, timeout: DefaultTimeout, log: slog.Default()}
	for _, o := range opts {
		o(a)
	}
	return a
}

// SetForceFail turns the force-fail switch on or off.
func (a *Agent) SetForceFail(on bool) { a.forceFail.Store(on) }

// ForceFail reports whether the force-fail switch is on.
func (a *Agent) ForceFail() bool { return a.forceFail.Load() }

// Status says whether LLM calls will be attempted, and if not, why.
func (a *Agent) Status() (ok bool, reason string) {
	if a.ForceFail() {
		return false, "forced failure is on"
	}
	if a.llm == nil {
		return false, "no API key"
	}
	if c, isConf := a.llm.(interface{ Configured() bool }); isConf && !c.Configured() {
		return false, "no API key"
	}
	return true, ""
}

// complete makes one LLM call under the agent's timeout.
func (a *Agent) complete(ctx context.Context, req llm.Request) (string, error) {
	if a.ForceFail() {
		return "", ErrForcedFailure
	}
	if a.llm == nil {
		return "", llm.ErrNoAPIKey
	}
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	return a.llm.Complete(ctx, req)
}

// completeJSON makes an LLM call with a schema and decodes the answer.
func (a *Agent) completeJSON(ctx context.Context, req llm.Request, v any) error {
	text, err := a.complete(ctx, req)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(extractJSON(text)), v); err != nil {
		return fmt.Errorf("%w: not the JSON asked for: %w", errInvalidOutput, err)
	}
	return nil
}

// extractJSON tolerates code fences or prose around a JSON object.
func extractJSON(s string) string {
	start, end := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if start < 0 || end < start {
		return s
	}
	return s[start : end+1]
}

// fallback logs the LLM failure and returns a fallback note.
func (a *Agent) fallback(op string, err error, text string) profile.Note {
	reason := a.reason(err)
	if !errors.Is(err, ErrForcedFailure) && !errors.Is(err, llm.ErrNoAPIKey) {
		a.log.Warn("llm call failed, using fallback", "op", op, "err", err)
	}
	return profile.Note{Text: text, Source: profile.SourceFallback, Reason: reason}
}

// reason turns an LLM error into a short explanation for the UI.
func (a *Agent) reason(err error) string {
	if apiErr, ok := errors.AsType[*llm.APIError](err); ok {
		msg := fmt.Sprintf("LLM API error %d", apiErr.StatusCode)
		if apiErr.Type != "" {
			msg += " (" + apiErr.Type + ")"
		}
		// A 4xx says what is wrong with the request or the account (no
		// credit, unknown model, ...), so show the API's own words.
		if apiErr.StatusCode/100 == 4 && apiErr.Message != "" {
			msg += ": " + shorten(apiErr.Message, 160)
		}
		return msg
	}
	switch {
	case errors.Is(err, ErrForcedFailure):
		return "LLM switched off (forced failure)"
	case errors.Is(err, llm.ErrNoAPIKey):
		return "no ANTHROPIC_API_KEY set"
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("LLM timed out after %s", a.timeout)
	case errors.Is(err, context.Canceled):
		return "request was cancelled"
	case errors.Is(err, llm.ErrRefusal):
		return "the model declined the request"
	case errors.Is(err, llm.ErrTruncated), errors.Is(err, llm.ErrEmpty):
		return "LLM answer was cut off or empty"
	case isNetErr(err):
		return "could not reach the LLM API"
	case errors.Is(err, errInvalidOutput):
		return strings.TrimPrefix(err.Error(), errInvalidOutput.Error()+": ")
	default:
		return "LLM call failed"
	}
}

func isNetErr(err error) bool {
	_, ok := errors.AsType[net.Error](err)
	return ok
}

func llmNote(text string) profile.Note {
	return profile.Note{Text: text, Source: profile.SourceLLM}
}

// cleanText trims model prose and caps its length for display.
func cleanText(s string, maxRunes int) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", fmt.Errorf("%w: empty text", errInvalidOutput)
	}
	if r := []rune(s); len(r) > maxRunes {
		s = strings.TrimSpace(string(r[:maxRunes])) + "…"
	}
	return s, nil
}

// skillCatalog lists the graph for prompts: "id: Name (after Parent)".
func (a *Agent) skillCatalog() string {
	var sb strings.Builder
	for _, s := range a.graph.All() {
		fmt.Fprintf(&sb, "%d: %s", s.ID, s.Name)
		if s.ParentID != nil {
			fmt.Fprintf(&sb, " (after %s)", a.graph.Name(*s.ParentID))
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

// roleCatalog lists the roles for prompts.
func (a *Agent) roleCatalog() string {
	var sb strings.Builder
	for _, r := range a.goals.Roles() {
		fmt.Fprintf(&sb, "%s: %s - %s\n", r.ID, r.Name, r.Description)
	}
	return sb.String()
}

// names joins skill names for display.
func (a *Agent) names(ids []int) string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, a.graph.Name(id))
	}
	return strings.Join(out, ", ")
}

// shorten cuts s to at most n runes, ending with "…" when it was cut.
func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
