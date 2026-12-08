package profile

import (
	"testing"

	"github.com/diartnovosella2/skillpath-go/internal/planner"
)

func TestSkillEdits(t *testing.T) {
	var p Profile
	p.SetSkill(1, planner.Beginner, 1)
	p.SetSkill(2, planner.Advanced, 5)
	p.SetSkill(1, planner.Intermediate, 2) // update, not duplicate
	p.RaiseSkill(2, planner.Beginner)      // never lowers
	p.RaiseSkill(3, planner.Intermediate)  // adds
	p.RemoveSkill(42)                      // no-op

	tests := []struct {
		id   int
		want planner.Level
	}{
		{1, planner.Intermediate},
		{2, planner.Advanced},
		{3, planner.Intermediate},
		{4, planner.None},
	}
	for _, tt := range tests {
		if got := p.Level(tt.id); got != tt.want {
			t.Errorf("Level(%d) = %v, want %v", tt.id, got, tt.want)
		}
	}
	if len(p.Skills) != 3 {
		t.Fatalf("len(Skills) = %d, want 3", len(p.Skills))
	}
	p.RemoveSkill(2)
	if _, ok := p.Levels()[2]; ok || len(p.Levels()) != 2 {
		t.Fatalf("Levels after remove = %v", p.Levels())
	}
}
