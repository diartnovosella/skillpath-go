package planner

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/diartnovosella2/skillpath-go/internal/graph"
)

// Test graph:
//
//	JavaScript(1) -> TypeScript(2) -> Angular(3)
//	PHP(4) -> Laravel(5)
//	SQL(6) -> PostgreSQL(7), MySQL(8)
//	Docker(9)
const testGraph = `[
 {"id":1,"name":"JavaScript"},{"id":2,"name":"TypeScript","parent_id":1},
 {"id":3,"name":"Angular","parent_id":2},{"id":4,"name":"PHP"},
 {"id":5,"name":"Laravel","parent_id":4},{"id":6,"name":"SQL"},
 {"id":7,"name":"PostgreSQL","parent_id":6},{"id":8,"name":"MySQL","parent_id":6},
 {"id":9,"name":"Docker"}]`

func testGraphT(t *testing.T) *graph.Graph {
	t.Helper()
	g, err := graph.Load(strings.NewReader(testGraph))
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestParseLevel(t *testing.T) {
	tests := []struct {
		in      string
		want    Level
		wantErr bool
	}{
		{"beginner", Beginner, false},
		{" Advanced ", Advanced, false},
		{"4", Expert, false},
		{"none", None, true},
		{"guru", None, true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := ParseLevel(tt.in)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("ParseLevel(%q) = %v, %v; want %v, err=%v", tt.in, got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestLevelJSONRoundTrip(t *testing.T) {
	in := map[string]Level{"a": Intermediate, "b": None}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"a":"intermediate","b":"none"}`; string(b) != want {
		t.Fatalf("Marshal = %s, want %s", b, want)
	}
	var out map[string]Level
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out["a"] != Intermediate || out["b"] != None {
		t.Fatalf("round trip = %v", out)
	}
}

func TestEffective(t *testing.T) {
	g := testGraphT(t)
	got := Effective(g, map[int]Level{5: Expert, 3: Beginner, 4: Beginner})
	want := map[int]Level{5: Expert, 4: Intermediate, 3: Beginner, 2: Beginner, 1: Beginner}
	if len(got) != len(want) {
		t.Fatalf("Effective = %v, want %v", got, want)
	}
	for id, l := range want {
		if got[id] != l {
			t.Errorf("Effective[%d] = %v, want %v", id, got[id], l)
		}
	}
}

type gapRow struct {
	ID     int
	Want   Level
	Reason Reason
}

func rows(gap []GapItem) []gapRow {
	var out []gapRow
	for _, it := range gap {
		out = append(out, gapRow{it.SkillID, it.Want, it.Reason})
	}
	return out
}

func TestGap(t *testing.T) {
	g := testGraphT(t)
	tests := []struct {
		name string
		have map[int]Level
		goal []Target
		adj  Adjustments
		want []gapRow
	}{
		{
			name: "prerequisites first, capped at intermediate",
			goal: []Target{{3, Advanced}},
			want: []gapRow{{1, Intermediate, ReasonPrereq}, {2, Intermediate, ReasonPrereq}, {3, Advanced, ReasonGoal}},
		},
		{
			name: "known skills and implied parents are skipped",
			have: map[int]Level{8: Advanced}, // MySQL implies SQL intermediate
			goal: []Target{{7, Intermediate}, {9, Beginner}},
			want: []gapRow{{7, Intermediate, ReasonGoal}, {9, Beginner, ReasonGoal}},
		},
		{
			name: "level below target stays in the gap",
			have: map[int]Level{9: Beginner},
			goal: []Target{{9, Advanced}},
			want: []gapRow{{9, Advanced, ReasonGoal}},
		},
		{
			name: "explicit goal beats prerequisite reason and keeps order",
			goal: []Target{{2, Beginner}, {1, Advanced}},
			want: []gapRow{{1, Advanced, ReasonGoal}, {2, Beginner, ReasonGoal}},
		},
		{
			name: "user adds and removes skills",
			goal: []Target{{7, Intermediate}},
			adj:  Adjustments{Added: []int{5}, Removed: []int{6}},
			want: []gapRow{{7, Intermediate, ReasonGoal}, {4, Intermediate, ReasonPrereq}, {5, Intermediate, ReasonAdded}},
		},
		{
			name: "added skill already known moves one level up",
			have: map[int]Level{9: Intermediate},
			adj:  Adjustments{Added: []int{9}},
			want: []gapRow{{9, Advanced, ReasonAdded}},
		},
		{
			name: "unknown ids and invalid levels are ignored",
			goal: []Target{{999, Advanced}, {9, None}},
			adj:  Adjustments{Added: []int{1000}},
			want: nil,
		},
		{
			name: "everything known",
			have: map[int]Level{3: Expert, 1: Expert, 2: Expert},
			goal: []Target{{3, Advanced}},
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := rows(Gap(g, tt.have, tt.goal, tt.adj))
			if !slices.Equal(got, tt.want) {
				t.Fatalf("Gap() =\n %v\nwant\n %v", got, tt.want)
			}
		})
	}
}

func TestAdjustments(t *testing.T) {
	var a Adjustments
	a.Add(1)
	a.Add(1)
	a.Remove(2)
	a.Remove(1)
	if len(a.Added) != 0 {
		t.Fatalf("Added = %v, want empty", a.Added)
	}
	if !slices.Equal(a.Removed, []int{2, 1}) {
		t.Fatalf("Removed = %v, want [2 1]", a.Removed)
	}
	a.Add(2)
	if !slices.Equal(a.Added, []int{2}) || !slices.Equal(a.Removed, []int{1}) {
		t.Fatalf("after Add(2): %+v", a)
	}
	a.Clear(2)
	a.Clear(1)
	if len(a.Added) != 0 || len(a.Removed) != 0 {
		t.Fatalf("after Clear: %+v", a)
	}
}

func TestEstimateHours(t *testing.T) {
	tests := []struct {
		name     string
		from, to Level
		root     bool
		years    int
		want     int
	}{
		{"root two levels", None, Intermediate, true, 0, 24},
		{"child one level", Beginner, Intermediate, false, 0, 8},
		{"senior discount", None, Intermediate, true, 5, 18},
		{"veteran discount", None, Advanced, false, 12, 15},
		{"nothing to learn", Advanced, Beginner, true, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := EstimateHours(tt.from, tt.to, tt.root, tt.years); got != tt.want {
				t.Fatalf("EstimateHours = %d, want %d", got, tt.want)
			}
		})
	}
}

func buildPath(t *testing.T, g *graph.Graph, goal []Target) Path {
	t.Helper()
	isRoot := func(id int) bool { return g.Depth(id) == 0 }
	return Build(Gap(g, nil, goal, Adjustments{}), isRoot, 0)
}

func ids(p Path) []int {
	var out []int
	for _, s := range p {
		out = append(out, s.SkillID)
	}
	return out
}

func TestCompleteWalksThePath(t *testing.T) {
	g := testGraphT(t)
	p := buildPath(t, g, []Target{{2, Intermediate}, {9, Beginner}})
	if got, want := ids(p), []int{1, 2, 9}; !slices.Equal(got, want) {
		t.Fatalf("path = %v, want %v", got, want)
	}

	var wantNext = []int{2, 9}
	for i, id := range []int{1, 2} {
		var next Step
		var ok bool
		var err error
		p, next, ok, err = p.Complete(id)
		if err != nil || !ok || next.SkillID != wantNext[i] {
			t.Fatalf("Complete(%d) next = %v, %v, %v; want %d", id, next.SkillID, ok, err, wantNext[i])
		}
	}
	p, _, ok, err := p.Complete(9)
	if err != nil || ok {
		t.Fatalf("Complete(last) ok=%v err=%v; want no next step", ok, err)
	}
	if pr := p.Progress(); pr.Done != 3 || pr.Percent != 100 || pr.HoursLeft != 0 {
		t.Fatalf("Progress = %+v", pr)
	}
}

func TestCompleteErrors(t *testing.T) {
	g := testGraphT(t)
	p := buildPath(t, g, []Target{{9, Beginner}})
	if _, _, _, err := p.Complete(42); !errors.Is(err, ErrStepNotFound) {
		t.Fatalf("Complete(unknown) err = %v, want ErrStepNotFound", err)
	}
	p2, _, _, err := p.Complete(9)
	if err != nil {
		t.Fatal(err)
	}
	if p[0].Status != Todo {
		t.Fatal("Complete modified the original path")
	}
	if _, _, _, err := p2.Complete(9); !errors.Is(err, ErrAlreadyDone) {
		t.Fatalf("Complete(done) err = %v, want ErrAlreadyDone", err)
	}
}

func TestReplan(t *testing.T) {
	g := testGraphT(t)
	// Old path: JavaScript, TypeScript, Docker with JavaScript done.
	old := buildPath(t, g, []Target{{2, Intermediate}, {9, Beginner}})
	old, _, _, _ = old.Complete(1)

	tests := []struct {
		name        string
		fresh       Path
		wantIDs     []int
		wantAdded   []int
		wantRemoved []int
		wantKept    int
		wantDone    int
		wantNext    int
		nextChanged bool
	}{
		{
			name:     "same goal keeps everything",
			fresh:    buildPath(t, g, []Target{{2, Intermediate}, {9, Beginner}}),
			wantIDs:  []int{1, 2, 9},
			wantKept: 2, wantDone: 1, wantNext: 2,
		},
		{
			name:     "completed skill dropped from gap stays as history",
			fresh:    buildPath(t, g, []Target{{2, Intermediate}, {9, Beginner}})[1:],
			wantIDs:  []int{1, 2, 9},
			wantKept: 2, wantDone: 1, wantNext: 2,
		},
		{
			name:        "new goal adds and removes steps",
			fresh:       buildPath(t, g, []Target{{7, Intermediate}}),
			wantIDs:     []int{1, 6, 7},
			wantAdded:   []int{6, 7},
			wantRemoved: []int{2, 9},
			wantDone:    1, wantNext: 6, nextChanged: true,
		},
		{
			name:        "empty fresh path removes all todo steps",
			fresh:       nil,
			wantIDs:     []int{1},
			wantRemoved: []int{2, 9},
			wantDone:    1, wantNext: 0, nextChanged: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, d := Replan(old, tt.fresh)
			if !slices.Equal(ids(got), tt.wantIDs) {
				t.Errorf("path = %v, want %v", ids(got), tt.wantIDs)
			}
			if got[0].Status != Done {
				t.Errorf("completed step lost its status")
			}
			if !slices.Equal(ids(d.Added), tt.wantAdded) {
				t.Errorf("Added = %v, want %v", ids(d.Added), tt.wantAdded)
			}
			if !slices.Equal(ids(d.Removed), tt.wantRemoved) {
				t.Errorf("Removed = %v, want %v", ids(d.Removed), tt.wantRemoved)
			}
			if d.Kept != tt.wantKept || d.KeptDone != tt.wantDone {
				t.Errorf("Kept = %d, KeptDone = %d; want %d, %d", d.Kept, d.KeptDone, tt.wantKept, tt.wantDone)
			}
			gotNext := 0
			if d.Next != nil {
				gotNext = d.Next.SkillID
			}
			if gotNext != tt.wantNext {
				t.Errorf("Next = %d, want %d", gotNext, tt.wantNext)
			}
			if d.NextChanged() != tt.nextChanged {
				t.Errorf("NextChanged = %v, want %v", d.NextChanged(), tt.nextChanged)
			}
		})
	}
}

func TestReplanFromEmpty(t *testing.T) {
	g := testGraphT(t)
	fresh := buildPath(t, g, []Target{{9, Beginner}})
	_, d := Replan(nil, fresh)
	if d.PrevNext != nil || d.Next == nil || len(d.Added) != 1 || d.Empty() {
		t.Fatalf("Replan(nil) diff = %+v", d)
	}
}
