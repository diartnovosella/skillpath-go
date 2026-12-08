package agent_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	skillpath "github.com/diartnovosella2/skillpath-go"
	"github.com/diartnovosella2/skillpath-go/internal/agent"
	"github.com/diartnovosella2/skillpath-go/internal/goal"
	"github.com/diartnovosella2/skillpath-go/internal/graph"
	"github.com/diartnovosella2/skillpath-go/internal/llm"
	"github.com/diartnovosella2/skillpath-go/internal/planner"
	"github.com/diartnovosella2/skillpath-go/internal/profile"
)

// Skill ids from skills.json used below.
const (
	php     = 1
	laravel = 4
	mysql   = 5
	golang  = 52
	docker  = 13
	pg      = 14
	nextjs  = 113
)

func deps(t *testing.T) (*graph.Graph, *goal.Catalog) {
	t.Helper()
	g, err := graph.Load(bytes.NewReader(skillpath.SkillsJSON))
	if err != nil {
		t.Fatal(err)
	}
	c, err := goal.Default(g)
	if err != nil {
		t.Fatal(err)
	}
	return g, c
}

// fake returns a fixed answer or error.
func fake(text string, err error) agent.Completer {
	return agent.CompleterFunc(func(context.Context, llm.Request) (string, error) { return text, err })
}

// hang blocks until the context ends, like a stuck API.
var hang = agent.CompleterFunc(func(ctx context.Context, _ llm.Request) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
})

func newAgent(t *testing.T, c agent.Completer, opts ...agent.Option) *agent.Agent {
	t.Helper()
	g, goals := deps(t)
	opts = append([]agent.Option{agent.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))}, opts...)
	return agent.New(c, g, goals, opts...)
}

const bio = "I have 8 years of PHP and Laravel, plus MySQL and Docker."

func TestDraftProfile(t *testing.T) {
	tests := []struct {
		name       string
		llm        agent.Completer
		opts       []agent.Option
		wantSource profile.Source
		wantReason string // substring
		wantSkills []int
		wantLevel  planner.Level // level of the first skill
		wantYears  int
		wantGoal   *goal.Goal
		wantDrop   int
	}{
		{
			name: "llm success",
			llm: fake(`{"skills":[{"id":1,"level":"expert","years":8},{"id":4,"level":"advanced","years":6}],
				"years_experience":8,"goal":{"kind":"role","role_id":"go-backend","skill_id":0,"skill_ids":[]},
				"summary":"You are a seasoned PHP developer moving to Go."}`, nil),
			wantSource: profile.SourceLLM,
			wantSkills: []int{php, laravel},
			wantLevel:  planner.Expert,
			wantYears:  8,
			wantGoal:   &goal.Goal{Kind: goal.KindRole, RoleID: "go-backend"},
		},
		{
			name: "code fences around the JSON are tolerated",
			llm: fake("```json\n"+`{"skills":[{"id":1,"level":"advanced","years":0}],"years_experience":3,
				"goal":{"kind":"stack","role_id":"","skill_id":52,"skill_ids":[]},"summary":"ok"}`+"\n```", nil),
			wantSource: profile.SourceLLM,
			wantSkills: []int{php},
			wantLevel:  planner.Advanced,
			wantYears:  3,
			wantGoal:   &goal.Goal{Kind: goal.KindStack, SkillID: golang},
		},
		{
			name: "hallucinated ids are dropped, unknown role falls back to rules",
			llm: fake(`{"skills":[{"id":1,"level":"guru","years":0},{"id":999999,"level":"expert","years":0}],
				"years_experience":0,"goal":{"kind":"role","role_id":"wizard","skill_id":0,"skill_ids":[]},"summary":""}`, nil),
			wantSource: profile.SourceLLM,
			wantSkills: []int{php},
			wantLevel:  planner.Intermediate, // invalid level defaults
			wantGoal:   &goal.Goal{Kind: goal.KindRole, RoleID: "go-backend"},
			wantDrop:   1,
		},
		{
			name:       "only hallucinated ids falls back",
			llm:        fake(`{"skills":[{"id":424242,"level":"expert","years":1}],"years_experience":1,"goal":{"kind":"none","role_id":"","skill_id":0,"skill_ids":[]},"summary":""}`, nil),
			wantSource: profile.SourceFallback,
			wantReason: "only unknown skill ids",
			wantSkills: []int{php, laravel, mysql, docker},
			wantLevel:  planner.Intermediate,
			wantYears:  8,
			wantGoal:   &goal.Goal{Kind: goal.KindRole, RoleID: "go-backend"},
		},
		{
			name:       "invalid JSON falls back",
			llm:        fake("Sure! Here is the profile you asked for.", nil),
			wantSource: profile.SourceFallback,
			wantReason: "not the JSON",
			wantSkills: []int{php, laravel, mysql, docker},
			wantLevel:  planner.Intermediate,
			wantYears:  8,
			wantGoal:   &goal.Goal{Kind: goal.KindRole, RoleID: "go-backend"},
		},
		{
			name:       "timeout falls back",
			llm:        hang,
			opts:       []agent.Option{agent.WithTimeout(20 * time.Millisecond)},
			wantSource: profile.SourceFallback,
			wantReason: "timed out",
			wantSkills: []int{php, laravel, mysql, docker},
			wantLevel:  planner.Intermediate,
			wantYears:  8,
			wantGoal:   &goal.Goal{Kind: goal.KindRole, RoleID: "go-backend"},
		},
		{
			name:       "API error falls back",
			llm:        fake("", &llm.APIError{StatusCode: 529, Type: "overloaded_error"}),
			wantSource: profile.SourceFallback,
			wantReason: "529 (overloaded_error)",
			wantSkills: []int{php, laravel, mysql, docker},
			wantLevel:  planner.Intermediate,
			wantYears:  8,
			wantGoal:   &goal.Goal{Kind: goal.KindRole, RoleID: "go-backend"},
		},
		{
			name:       "unreachable API falls back",
			llm:        fake("", &net.OpError{Op: "dial", Err: errors.New("connection refused")}),
			wantSource: profile.SourceFallback,
			wantReason: "could not reach",
			wantSkills: []int{php, laravel, mysql, docker},
			wantLevel:  planner.Intermediate,
			wantYears:  8,
			wantGoal:   &goal.Goal{Kind: goal.KindRole, RoleID: "go-backend"},
		},
		{
			name:       "no API key falls back",
			llm:        nil,
			wantSource: profile.SourceFallback,
			wantReason: "no ANTHROPIC_API_KEY",
			wantSkills: []int{php, laravel, mysql, docker},
			wantLevel:  planner.Intermediate,
			wantYears:  8,
			wantGoal:   &goal.Goal{Kind: goal.KindRole, RoleID: "go-backend"},
		},
		{
			name:       "forced failure never calls the LLM",
			llm:        agent.CompleterFunc(func(context.Context, llm.Request) (string, error) { panic("LLM called") }),
			opts:       []agent.Option{agent.WithForceFail(true)},
			wantSource: profile.SourceFallback,
			wantReason: "forced failure",
			wantSkills: []int{php, laravel, mysql, docker},
			wantLevel:  planner.Intermediate,
			wantYears:  8,
			wantGoal:   &goal.Goal{Kind: goal.KindRole, RoleID: "go-backend"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newAgent(t, tt.llm, tt.opts...)
			d, note := a.DraftProfile(context.Background(), bio, "Become a Go backend developer")

			if note.Source != tt.wantSource || !strings.Contains(note.Reason, tt.wantReason) {
				t.Errorf("note = %+v, want source %s, reason containing %q", note, tt.wantSource, tt.wantReason)
			}
			if note.Text == "" {
				t.Error("note has no text")
			}
			var ids []int
			for _, s := range d.Skills {
				ids = append(ids, s.SkillID)
			}
			if !slices.Equal(ids, tt.wantSkills) {
				t.Errorf("skills = %v, want %v", ids, tt.wantSkills)
			}
			if len(d.Skills) > 0 && d.Skills[0].Level != tt.wantLevel {
				t.Errorf("first level = %v, want %v", d.Skills[0].Level, tt.wantLevel)
			}
			if d.YearsExperience != tt.wantYears {
				t.Errorf("years = %d, want %d", d.YearsExperience, tt.wantYears)
			}
			if (d.Goal == nil) != (tt.wantGoal == nil) || (d.Goal != nil && d.Goal.Kind != tt.wantGoal.Kind) ||
				(d.Goal != nil && (d.Goal.RoleID != tt.wantGoal.RoleID || d.Goal.SkillID != tt.wantGoal.SkillID)) {
				t.Errorf("goal = %+v, want %+v", d.Goal, tt.wantGoal)
			}
			if d.Dropped != tt.wantDrop {
				t.Errorf("dropped = %d, want %d", d.Dropped, tt.wantDrop)
			}
		})
	}
}

func TestProjectSkills(t *testing.T) {
	const project = "An online shop with Next.js and PostgreSQL"
	tests := []struct {
		name       string
		llm        agent.Completer
		want       []int
		wantSource profile.Source
	}{
		{"llm success, unknown ids and duplicates dropped", fake(`{"skill_ids":[113,14,113,777777,13],"summary":"Web shop."}`, nil), []int{nextjs, pg, docker}, profile.SourceLLM},
		{"llm returns nothing usable", fake(`{"skill_ids":[777777],"summary":""}`, nil), []int{nextjs, pg}, profile.SourceFallback},
		{"llm error", fake("", errors.New("boom")), []int{nextjs, pg}, profile.SourceFallback},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ids, note := newAgent(t, tt.llm).ProjectSkills(context.Background(), project)
			if !slices.Equal(ids, tt.want) || note.Source != tt.wantSource {
				t.Fatalf("ProjectSkills = %v, %+v; want %v from %s", ids, note, tt.want, tt.wantSource)
			}
		})
	}
}

func TestCoach(t *testing.T) {
	p := profile.Profile{YearsExperience: 8, Skills: []profile.SkillLevel{{SkillID: laravel, Level: planner.Advanced}}}
	step := planner.Step{SkillID: golang, Name: "Golang", From: planner.None, To: planner.Advanced, Hours: 27, Reason: planner.ReasonGoal}

	var prompt string
	ok := agent.CompleterFunc(func(_ context.Context, req llm.Request) (string, error) {
		prompt = req.Prompt
		return "  Write a tiny HTTP server.  ", nil
	})
	note := newAgent(t, ok).Coach(context.Background(), p, step)
	if note.Source != profile.SourceLLM || note.Text != "Write a tiny HTTP server." {
		t.Fatalf("Coach = %+v", note)
	}
	if !strings.Contains(prompt, "Laravel (advanced)") || !strings.Contains(prompt, "Golang from none to advanced") {
		t.Errorf("prompt lacks context:\n%s", prompt)
	}

	tests := []struct {
		name string
		llm  agent.Completer
	}{
		{"empty answer", fake("   ", nil)},
		{"refusal", fake("", llm.ErrRefusal)},
		{"no key", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			note := newAgent(t, tt.llm).Coach(context.Background(), p, step)
			if note.Source != profile.SourceFallback || !strings.Contains(note.Text, "Next up: Golang") || note.Reason == "" {
				t.Fatalf("Coach fallback = %+v", note)
			}
		})
	}
}

func TestExplainChange(t *testing.T) {
	d := planner.Diff{
		Added:    []planner.Step{{SkillID: docker, Name: "Docker", To: planner.Intermediate}},
		Removed:  []planner.Step{{SkillID: pg, Name: "PostgreSQL"}},
		KeptDone: 2,
		PrevNext: &planner.Step{SkillID: pg, Name: "PostgreSQL", To: planner.Intermediate},
		Next:     &planner.Step{SkillID: docker, Name: "Docker", To: planner.Intermediate},
	}
	note := newAgent(t, nil).ExplainChange(context.Background(), profile.Profile{}, "You changed your goal", d)
	want := "Added: Docker. Removed: PostgreSQL. Your 2 completed step(s) are kept. " +
		"Next step is now Docker, was PostgreSQL."
	if note.Source != profile.SourceFallback || note.Text != want {
		t.Fatalf("ExplainChange =\n%q\nwant\n%q", note.Text, want)
	}

	llmNote := newAgent(t, fake("Docker replaces PostgreSQL.", nil)).ExplainChange(context.Background(), profile.Profile{}, "x", d)
	if llmNote.Source != profile.SourceLLM || llmNote.Reason != "" {
		t.Fatalf("ExplainChange with LLM = %+v", llmNote)
	}
}

func TestStatus(t *testing.T) {
	tests := []struct {
		name   string
		c      agent.Completer
		force  bool
		wantOK bool
		reason string
	}{
		{"configured client", llm.New("k"), false, true, ""},
		{"client without key", llm.New(""), false, false, "no API key"},
		{"nil client", nil, false, false, "no API key"},
		{"forced", llm.New("k"), true, false, "forced failure is on"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newAgent(t, tt.c)
			a.SetForceFail(tt.force)
			ok, reason := a.Status()
			if ok != tt.wantOK || reason != tt.reason {
				t.Fatalf("Status = %v, %q", ok, reason)
			}
		})
	}
}
