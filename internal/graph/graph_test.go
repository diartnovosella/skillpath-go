package graph_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	skillpath "github.com/diartnovosella2/skillpath-go"
	"github.com/diartnovosella2/skillpath-go/internal/graph"
)

func loadDefault(t *testing.T) *graph.Graph {
	t.Helper()
	g, err := graph.Load(bytes.NewReader(skillpath.SkillsJSON))
	if err != nil {
		t.Fatalf("load embedded graph: %v", err)
	}
	return g
}

func TestLoadEmbedded(t *testing.T) {
	g := loadDefault(t)
	if g.Len() != 100 {
		t.Fatalf("Len() = %d, want 100", g.Len())
	}
}

func TestLoadRejectsInvalidGraphs(t *testing.T) {
	tests := []struct {
		name string
		json string
		want string
	}{
		{"empty", `[]`, "empty"},
		{"bad json", `{`, "decode"},
		{"duplicate id", `[{"id":1,"name":"A"},{"id":1,"name":"B"}]`, "duplicate skill id"},
		{"duplicate name", `[{"id":1,"name":"Go"},{"id":2,"name":"go"}]`, "share the name"},
		{"unknown parent", `[{"id":1,"name":"A","parent_id":9}]`, "unknown parent"},
		{"cycle", `[{"id":1,"name":"A","parent_id":2},{"id":2,"name":"B","parent_id":1}]`, "cycle"},
		{"missing name", `[{"id":1,"name":"  "}]`, "no name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := graph.Load(strings.NewReader(tt.json))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Load() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestByName(t *testing.T) {
	g := loadDefault(t)
	tests := []struct {
		in     string
		wantID int
		found  bool
	}{
		{"Laravel", 4, true},
		{"  laravel ", 4, true},
		{"NODE.JS", 33, true},
		{"Cobol", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			s, ok := g.ByName(tt.in)
			if ok != tt.found || s.ID != tt.wantID {
				t.Fatalf("ByName(%q) = %d, %v; want %d, %v", tt.in, s.ID, ok, tt.wantID, tt.found)
			}
		})
	}
}

func TestAncestorsAndDepth(t *testing.T) {
	g := loadDefault(t)
	tests := []struct {
		name  string
		id    int
		want  []string
		depth int
	}{
		{"root", 7, nil, 0},
		{"one level", 4, []string{"PHP"}, 1},
		{"two levels", 181, []string{"JavaScript", "TypeScript"}, 2},
		{"nested platform", 130, []string{"MS 365", "Microsoft Power Platform"}, 2},
		{"unknown", 999999, nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, s := range g.Ancestors(tt.id) {
				got = append(got, s.Name)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Ancestors(%d) = %v, want %v", tt.id, got, tt.want)
			}
			if d := g.Depth(tt.id); d != tt.depth {
				t.Errorf("Depth(%d) = %d, want %d", tt.id, d, tt.depth)
			}
		})
	}
}

func TestMatch(t *testing.T) {
	g := loadDefault(t)
	names := func(ids []int) []string {
		var out []string
		for _, id := range ids {
			out = append(out, g.Name(id))
		}
		return out
	}
	tests := []struct {
		name string
		text string
		want []string
	}{
		{"names and order", "8 years of PHP and Laravel, some MySQL", []string{"PHP", "Laravel", "MySQL"}},
		{"longest wins", "I build React Native apps", []string{"React Native"}},
		{"word boundaries", "javascript, not java; github only", []string{"JavaScript", "Java"}},
		{"aliases", "postgres on k8s with golang", []string{"PostgreSQL", "Kubernetes", "Golang"}},
		{"plain go is ignored", "ready to go into management", nil},
		{"go phrase", "I want to learn Go", []string{"Golang"}},
		{"go api phrase", "a Go API on PostgreSQL", []string{"Golang", "PostgreSQL"}},
		{"symbols", "C#, .NET and C++", []string{"C#", ".NET", "C++"}},
		{"duplicates once", "Docker, docker, DOCKER", []string{"Docker"}},
		{"nothing", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := names(g.Match(tt.text)); !slices.Equal(got, tt.want) {
				t.Fatalf("Match(%q) = %v, want %v", tt.text, got, tt.want)
			}
		})
	}
}
