package service_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	skillpath "github.com/diartnovosella2/skillpath-go"
	"github.com/diartnovosella2/skillpath-go/internal/agent"
	"github.com/diartnovosella2/skillpath-go/internal/goal"
	"github.com/diartnovosella2/skillpath-go/internal/graph"
	"github.com/diartnovosella2/skillpath-go/internal/llm"
	"github.com/diartnovosella2/skillpath-go/internal/planner"
	"github.com/diartnovosella2/skillpath-go/internal/profile"
	"github.com/diartnovosella2/skillpath-go/internal/service"
	"github.com/diartnovosella2/skillpath-go/internal/store"
)

const (
	php    = 1
	golang = 52
	docker = 13
	sql    = 92
	pg     = 14
)

// newService wires a real file store and graph with the given LLM (nil means
// no API key, so every agent call falls back).
func newService(t *testing.T, c agent.Completer) *service.Service {
	t.Helper()
	g, err := graph.Load(bytes.NewReader(skillpath.SkillsJSON))
	if err != nil {
		t.Fatal(err)
	}
	goals, err := goal.Default(g)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.OpenFile(filepath.Join(t.TempDir(), "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	ag := agent.New(c, g, goals, agent.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	return service.New(st, g, goals, ag)
}

func TestFullFlowWithoutLLM(t *testing.T) {
	ctx := context.Background()
	svc := newService(t, nil)

	// 1. Profile drafted from a bio by the rule-based fallback.
	p, err := svc.CreateFromBio(ctx, "Sam", "10 years of PHP and Laravel, MySQL, Docker and Git.", "Become a Go backend developer")
	if err != nil {
		t.Fatalf("CreateFromBio: %v", err)
	}
	if p.Draft == nil || p.Draft.Source != profile.SourceFallback || p.YearsExperience != 10 {
		t.Fatalf("draft = %+v, years %d", p.Draft, p.YearsExperience)
	}
	if p.Goal == nil || p.Goal.RoleID != "go-backend" {
		t.Fatalf("goal = %+v", p.Goal)
	}

	// 2. Gap and path exist; Docker and Git are known, so not in the path.
	if len(p.Path) == 0 || p.Path[0].SkillID != golang {
		t.Fatalf("path starts with %+v, want Golang", p.Path)
	}
	for _, st := range p.Path {
		if st.SkillID == docker {
			t.Fatalf("known skill Docker is in the path")
		}
	}
	if p.Coach == nil || p.Coach.SkillID != golang || p.Coach.Source != profile.SourceFallback {
		t.Fatalf("coach = %+v", p.Coach)
	}

	// 3. Completing a step raises the level and coaches the next step.
	p, err = svc.CompleteStep(ctx, p.ID, golang)
	if err != nil {
		t.Fatalf("CompleteStep: %v", err)
	}
	next, _ := p.Path.Next()
	if p.Level(golang) != planner.Advanced || p.Coach == nil || p.Coach.SkillID != next.SkillID {
		t.Fatalf("after completion: level %v, coach %+v, next %+v", p.Level(golang), p.Coach, next)
	}
	if _, err := svc.CompleteStep(ctx, p.ID, golang); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("completing twice: err = %v, want ErrInvalid", err)
	}

	// 4. Changing the goal replans, keeps the completed step and explains.
	p, err = svc.SetGoal(ctx, p.ID, goal.Goal{Kind: goal.KindStack, SkillID: pg})
	if err != nil {
		t.Fatalf("SetGoal: %v", err)
	}
	if p.Path[0].SkillID != golang || p.Path[0].Status != planner.Done {
		t.Fatalf("completed step lost: %+v", p.Path)
	}
	if p.LastChange == nil || len(p.LastChange.Diff.Removed) == 0 || p.LastChange.Explanation.Source != profile.SourceFallback {
		t.Fatalf("last change = %+v", p.LastChange)
	}
	if !strings.Contains(p.LastChange.Explanation.Text, "completed step") {
		t.Errorf("explanation does not mention kept progress: %q", p.LastChange.Explanation.Text)
	}

	// 5. Gap edits: remove the PostgreSQL step, add Docker on top, restore.
	if p, err = svc.RemoveFromGap(ctx, p.ID, pg); err != nil {
		t.Fatal(err)
	}
	if containsSkill(svc.Gap(p), pg) {
		t.Fatal("removed skill still in gap")
	}
	if p, err = svc.AddToGap(ctx, p.ID, docker); err != nil {
		t.Fatal(err)
	}
	if !containsSkill(svc.Gap(p), docker) {
		t.Fatal("added skill missing from gap")
	}
	if p, err = svc.RestoreGap(ctx, p.ID, pg); err != nil {
		t.Fatal(err)
	}
	if !containsSkill(svc.Gap(p), pg) {
		t.Fatal("restored skill missing from gap")
	}

	// 6. Raising a skill on the profile takes it out of the gap.
	if p, err = svc.SetSkill(ctx, p.ID, pg, planner.Expert, 3); err != nil {
		t.Fatal(err)
	}
	if containsSkill(svc.Gap(p), pg) {
		t.Fatal("skill at expert still in gap")
	}
}

func TestLLMNotesAreStored(t *testing.T) {
	ctx := context.Background()
	llmText := agent.CompleterFunc(func(_ context.Context, req llm.Request) (string, error) {
		if req.Schema != nil {
			return `{"skill_ids":[14,13],"summary":"Data plus deployment."}`, nil
		}
		return "Do one small exercise.", nil
	})
	svc := newService(t, llmText)

	p, err := svc.Create(ctx, "Kim", 2)
	if err != nil {
		t.Fatal(err)
	}
	p, err = svc.SetGoal(ctx, p.ID, goal.Goal{Kind: goal.KindProject, Text: "a booking app"})
	if err != nil {
		t.Fatalf("SetGoal(project): %v", err)
	}
	if p.GoalNote == nil || p.GoalNote.Source != profile.SourceLLM || len(p.Goal.SkillIDs) != 2 {
		t.Fatalf("goal = %+v, note = %+v", p.Goal, p.GoalNote)
	}
	if p.Coach == nil || p.Coach.Source != profile.SourceLLM || p.Coach.Text != "Do one small exercise." {
		t.Fatalf("coach = %+v", p.Coach)
	}
	if p.Path[0].SkillID != sql {
		t.Fatalf("path should start with the SQL prerequisite: %+v", p.Path)
	}

	p, err = svc.SetGoal(ctx, p.ID, goal.Goal{Kind: goal.KindStack, SkillID: docker})
	if err != nil {
		t.Fatal(err)
	}
	if p.LastChange == nil || p.LastChange.Explanation.Source != profile.SourceLLM {
		t.Fatalf("last change = %+v", p.LastChange)
	}
}

func TestValidation(t *testing.T) {
	ctx := context.Background()
	svc := newService(t, nil)
	p, err := svc.Create(ctx, "", 1)
	if err != nil || p.Name != "Learner" {
		t.Fatalf("Create with empty name = %+v, %v", p, err)
	}

	tests := []struct {
		name string
		call func() error
		want error
	}{
		{"negative years", func() error { _, err := svc.Create(ctx, "x", -1); return err }, service.ErrInvalid},
		{"empty bio", func() error { _, err := svc.CreateFromBio(ctx, "x", "  ", ""); return err }, service.ErrInvalid},
		{"unknown skill", func() error { _, err := svc.SetSkill(ctx, p.ID, 999999, planner.Beginner, 0); return err }, service.ErrInvalid},
		{"invalid level", func() error { _, err := svc.SetSkill(ctx, p.ID, php, planner.None, 0); return err }, service.ErrInvalid},
		{"unknown role", func() error {
			_, err := svc.SetGoal(ctx, p.ID, goal.Goal{Kind: goal.KindRole, RoleID: "x"})
			return err
		}, service.ErrInvalid},
		{"project with no known skills", func() error {
			_, err := svc.SetGoal(ctx, p.ID, goal.Goal{Kind: goal.KindProject, Text: "something nice"})
			return err
		}, service.ErrInvalid},
		{"step not in path", func() error { _, err := svc.CompleteStep(ctx, p.ID, php); return err }, service.ErrInvalid},
		{"unknown profile", func() error { _, err := svc.SetSkill(ctx, "nope", php, planner.Beginner, 0); return err }, store.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func containsSkill(gap []planner.GapItem, id int) bool {
	for _, it := range gap {
		if it.SkillID == id {
			return true
		}
	}
	return false
}
