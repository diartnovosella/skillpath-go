package goal_test

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	skillpath "github.com/diartnovosella2/skillpath-go"
	"github.com/diartnovosella2/skillpath-go/internal/goal"
	"github.com/diartnovosella2/skillpath-go/internal/graph"
	"github.com/diartnovosella2/skillpath-go/internal/planner"
)

func catalog(t *testing.T) (*goal.Catalog, *graph.Graph) {
	t.Helper()
	g, err := graph.Load(bytes.NewReader(skillpath.SkillsJSON))
	if err != nil {
		t.Fatal(err)
	}
	c, err := goal.Default(g)
	if err != nil {
		t.Fatalf("Default: %v", err)
	}
	return c, g
}

func TestLoadValidates(t *testing.T) {
	_, g := catalog(t)
	tests := []struct {
		name, json string
	}{
		{"unknown skill", `[{"id":"x","name":"X","skills":[{"skill_id":123456,"level":"beginner"}]}]`},
		{"no skills", `[{"id":"x","name":"X","skills":[]}]`},
		{"duplicate id", `[{"id":"x","name":"X","skills":[{"skill_id":52,"level":"beginner"}]},{"id":"x","name":"Y","skills":[{"skill_id":52,"level":"beginner"}]}]`},
		{"bad level", `[{"id":"x","name":"X","skills":[{"skill_id":52,"level":"guru"}]}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := goal.Load(strings.NewReader(tt.json), g); err == nil {
				t.Fatal("Load() succeeded, want error")
			}
		})
	}
}

func TestTargets(t *testing.T) {
	c, _ := catalog(t)
	tests := []struct {
		name    string
		goal    goal.Goal
		want    []planner.Target
		wantErr bool
	}{
		{"stack", goal.Goal{Kind: goal.KindStack, SkillID: 52}, []planner.Target{{SkillID: 52, Level: goal.StackLevel}}, false},
		{"project drops unknown ids", goal.Goal{Kind: goal.KindProject, Text: "x", SkillIDs: []int{13, 999999}}, []planner.Target{{SkillID: 13, Level: goal.ProjectLevel}}, false},
		{"unknown role", goal.Goal{Kind: goal.KindRole, RoleID: "astronaut"}, nil, true},
		{"unknown stack", goal.Goal{Kind: goal.KindStack, SkillID: 999999}, nil, true},
		{"empty project", goal.Goal{Kind: goal.KindProject, Text: "x"}, nil, true},
		{"no kind", goal.Goal{}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := c.Targets(tt.goal)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Targets() err = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && !errors.Is(err, goal.ErrInvalid) {
				t.Fatalf("Targets() err = %v, want ErrInvalid", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Targets() = %v, want %v", got, tt.want)
			}
		})
	}
	if ts, err := c.Targets(goal.Goal{Kind: goal.KindRole, RoleID: "go-backend"}); err != nil || len(ts) == 0 {
		t.Fatalf("role targets = %v, %v", ts, err)
	}
}

func TestFromText(t *testing.T) {
	c, _ := catalog(t)
	tests := []struct {
		name string
		text string
		want goal.Goal
		ok   bool
	}{
		{"role by name", "I want to become a Go backend developer", goal.Goal{Kind: goal.KindRole, RoleID: "go-backend"}, true},
		{"role by name, any case", "devops engineer next year", goal.Goal{Kind: goal.KindRole, RoleID: "devops"}, true},
		{"single skill is a stack", "Learn Kubernetes", goal.Goal{Kind: goal.KindStack, SkillID: 88}, true},
		{"several skills is a project", "A shop with Next.js and Stripe on PostgreSQL", goal.Goal{Kind: goal.KindProject, Text: "A shop with Next.js and Stripe on PostgreSQL", SkillIDs: []int{113, 14}}, true},
		{"nothing", "something nice", goal.Goal{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := c.FromText(tt.text)
			if ok != tt.ok || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("FromText(%q) = %+v, %v; want %+v, %v", tt.text, got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestDescribe(t *testing.T) {
	c, _ := catalog(t)
	if got := c.Describe(goal.Goal{Kind: goal.KindStack, SkillID: 52}); got != "New stack: Golang" {
		t.Fatalf("Describe = %q", got)
	}
	long := goal.Goal{Kind: goal.KindProject, Text: "A booking app with a React front end and an API on PostgreSQL, deployed with Kubernetes", SkillIDs: []int{88}}
	if got := c.Describe(long); got != "Project: A booking app with a React front end and an API on… (Kubernetes)" {
		t.Fatalf("Describe(long project) = %q", got)
	}
	if got := c.Describe(goal.Goal{}); got != "No goal" {
		t.Fatalf("Describe(empty) = %q", got)
	}
}
