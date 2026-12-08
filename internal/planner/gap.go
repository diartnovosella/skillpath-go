package planner

import (
	"slices"

	"github.com/diartnovosella2/skillpath-go/internal/graph"
)

// Target is a skill a goal asks for, at a level.
type Target struct {
	SkillID int   `json:"skill_id"`
	Level   Level `json:"level"`
}

// Adjustments are the user's edits to the computed gap.
type Adjustments struct {
	Added   []int `json:"added,omitempty"`   // skills the user wants to learn on top of the goal
	Removed []int `json:"removed,omitempty"` // skills the user does not want in the path
}

// Add puts id on the added list (and takes it off the removed list).
func (a *Adjustments) Add(id int) {
	a.Removed = slices.DeleteFunc(a.Removed, func(x int) bool { return x == id })
	if !slices.Contains(a.Added, id) {
		a.Added = append(a.Added, id)
	}
}

// Remove puts id on the removed list (and takes it off the added list).
func (a *Adjustments) Remove(id int) {
	a.Added = slices.DeleteFunc(a.Added, func(x int) bool { return x == id })
	if !slices.Contains(a.Removed, id) {
		a.Removed = append(a.Removed, id)
	}
}

// Clear takes id off both lists, restoring the computed gap for it.
func (a *Adjustments) Clear(id int) {
	a.Added = slices.DeleteFunc(a.Added, func(x int) bool { return x == id })
	a.Removed = slices.DeleteFunc(a.Removed, func(x int) bool { return x == id })
}

// Reason says why a skill is in the gap.
type Reason string

// Reasons a skill can be in the gap.
const (
	ReasonGoal   Reason = "goal"
	ReasonPrereq Reason = "prerequisite"
	ReasonAdded  Reason = "added by you"
)

// GapItem is one skill missing for the goal.
type GapItem struct {
	SkillID int    `json:"skill_id"`
	Name    string `json:"name"`
	Have    Level  `json:"have"`
	Want    Level  `json:"want"`
	Reason  Reason `json:"reason"`
}

// AddedLevel is the level targeted for skills the user adds to the gap.
const AddedLevel = Intermediate

// prereqCap is the highest level a prerequisite is required at, and the
// highest level a known skill implies for its ancestors.
const prereqCap = Intermediate

// Effective returns the levels a profile effectively has: its own levels,
// raised for every ancestor of a known skill up to min(level, Intermediate).
// Knowing Laravel implies knowing some PHP.
func Effective(g *graph.Graph, have map[int]Level) map[int]Level {
	out := make(map[int]Level, len(have))
	for id, l := range have {
		out[id] = max(out[id], l)
		for _, a := range g.Ancestors(id) {
			out[a.ID] = max(out[a.ID], min(l, prereqCap))
		}
	}
	return out
}

// Gap lists the skills missing for the goal, in learning order: each skill's
// prerequisites come before it, and otherwise skills keep the order of the
// goal, followed by the skills the user added.
//
// Every goal or added skill pulls in its ancestors as prerequisites at
// min(target, Intermediate). A skill is missing when the profile's effective
// level is below the target. Skills on the removed list are left out, but
// their descendants stay.
func Gap(g *graph.Graph, have map[int]Level, goal []Target, adj Adjustments) []GapItem {
	eff := Effective(g, have)
	removed := make(map[int]bool, len(adj.Removed))
	for _, id := range adj.Removed {
		removed[id] = true
	}

	want := map[int]Level{}
	reason := map[int]Reason{}
	var order []int // learning order, prerequisites first
	need := func(id int, l Level, r Reason) {
		if _, seen := want[id]; !seen {
			order = append(order, id)
			reason[id] = r
		} else if r != ReasonPrereq && reason[id] == ReasonPrereq {
			reason[id] = r // an explicit target is a stronger reason
		}
		want[id] = max(want[id], l)
	}
	visit := func(t Target, r Reason) {
		if !g.Has(t.SkillID) || !t.Level.Valid() {
			return
		}
		for _, a := range g.Ancestors(t.SkillID) {
			need(a.ID, min(t.Level, prereqCap), ReasonPrereq)
		}
		need(t.SkillID, t.Level, r)
	}
	for _, t := range goal {
		visit(t, ReasonGoal)
	}
	for _, id := range adj.Added {
		visit(Target{SkillID: id, Level: max(AddedLevel, eff[id]+1)}, ReasonAdded)
	}

	var gap []GapItem
	for _, id := range order {
		if removed[id] || eff[id] >= want[id] {
			continue
		}
		gap = append(gap, GapItem{
			SkillID: id,
			Name:    g.Name(id),
			Have:    eff[id],
			Want:    min(want[id], Expert),
			Reason:  reason[id],
		})
	}
	return gap
}
