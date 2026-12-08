package planner

import (
	"errors"
	"fmt"
	"math"
)

// Status is the state of a step.
type Status string

// Step states.
const (
	Todo Status = "todo"
	Done Status = "done"
)

// Step is one entry of a learning path: bring a skill from one level to
// another.
type Step struct {
	SkillID int    `json:"skill_id"`
	Name    string `json:"name"`
	From    Level  `json:"from"`
	To      Level  `json:"to"`
	Hours   int    `json:"hours"`
	Reason  Reason `json:"reason"`
	Status  Status `json:"status"`
}

// Path is an ordered list of steps. Completed steps stay in the path so the
// user can see their progress.
type Path []Step

// Estimate rules, in hours per level gained. Root skills cost more than
// skills that build on a prerequisite; long experience makes learning faster.
const (
	hoursPerLevelRoot  = 12
	hoursPerLevelChild = 8
)

// EstimateHours returns the rough effort to go from one level to another.
func EstimateHours(from, to Level, isRoot bool, yearsExperience int) int {
	if to <= from {
		return 0
	}
	per := float64(hoursPerLevelChild)
	if isRoot {
		per = hoursPerLevelRoot
	}
	switch {
	case yearsExperience >= 10:
		per *= 0.6
	case yearsExperience >= 5:
		per *= 0.75
	}
	return int(math.Ceil(per * float64(to-from)))
}

// Build turns a gap into a path of todo steps, in the gap's order. isRoot
// reports whether a skill has no prerequisite.
func Build(gap []GapItem, isRoot func(skillID int) bool, yearsExperience int) Path {
	p := make(Path, 0, len(gap))
	for _, it := range gap {
		p = append(p, Step{
			SkillID: it.SkillID,
			Name:    it.Name,
			From:    it.Have,
			To:      it.Want,
			Hours:   EstimateHours(it.Have, it.Want, isRoot(it.SkillID), yearsExperience),
			Reason:  it.Reason,
			Status:  Todo,
		})
	}
	return p
}

// Next returns the first step that is not done.
func (p Path) Next() (Step, bool) {
	for _, s := range p {
		if s.Status != Done {
			return s, true
		}
	}
	return Step{}, false
}

// Progress summarises the path.
type Progress struct {
	Done      int `json:"done"`
	Total     int `json:"total"`
	HoursLeft int `json:"hours_left"`
	Percent   int `json:"percent"`
}

// Progress counts done steps and remaining hours.
func (p Path) Progress() Progress {
	var pr Progress
	pr.Total = len(p)
	for _, s := range p {
		if s.Status == Done {
			pr.Done++
		} else {
			pr.HoursLeft += s.Hours
		}
	}
	if pr.Total > 0 {
		pr.Percent = pr.Done * 100 / pr.Total
	}
	return pr
}

// Errors returned by Complete.
var (
	ErrStepNotFound = errors.New("step not in path")
	ErrAlreadyDone  = errors.New("step already done")
)

// Complete marks the step for skillID as done and returns the updated path
// (a copy; p is not modified) and the step that comes next, if any.
func (p Path) Complete(skillID int) (Path, Step, bool, error) {
	i := p.index(skillID)
	if i < 0 {
		return p, Step{}, false, fmt.Errorf("complete skill %d: %w", skillID, ErrStepNotFound)
	}
	if p[i].Status == Done {
		return p, Step{}, false, fmt.Errorf("complete %s: %w", p[i].Name, ErrAlreadyDone)
	}
	out := append(Path(nil), p...)
	out[i].Status = Done
	next, ok := out.Next()
	return out, next, ok, nil
}

func (p Path) index(skillID int) int {
	for i, s := range p {
		if s.SkillID == skillID {
			return i
		}
	}
	return -1
}

// Diff describes how a path changed when it was planned again.
type Diff struct {
	Added    []Step `json:"added,omitempty"`   // new todo steps
	Removed  []Step `json:"removed,omitempty"` // todo steps that are no longer needed
	Kept     int    `json:"kept"`              // todo steps in both paths
	KeptDone int    `json:"kept_done"`         // completed steps carried over
	PrevNext *Step  `json:"prev_next,omitempty"`
	Next     *Step  `json:"next,omitempty"`
}

// Empty reports whether nothing the user would notice changed.
func (d Diff) Empty() bool {
	return len(d.Added) == 0 && len(d.Removed) == 0 && sameStep(d.PrevNext, d.Next)
}

// NextChanged reports whether the step to work on now is different.
func (d Diff) NextChanged() bool { return !sameStep(d.PrevNext, d.Next) }

func sameStep(a, b *Step) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.SkillID == b.SkillID && a.To == b.To
}

// Replan merges a freshly built path into the old one. Completed steps are
// never lost: a done step that is still in the fresh path stays done, and a
// done step that dropped out of the gap (usually because completing it raised
// the profile's level) is kept at the front as history.
func Replan(old, fresh Path) (Path, Diff) {
	var d Diff
	if s, ok := old.Next(); ok {
		d.PrevNext = &s
	}

	done := map[int]Step{}
	oldTodo := map[int]bool{}
	for _, s := range old {
		if s.Status == Done {
			done[s.SkillID] = s
		} else {
			oldTodo[s.SkillID] = true
		}
	}

	freshIDs := map[int]bool{}
	for _, s := range fresh {
		freshIDs[s.SkillID] = true
	}

	var out Path
	for _, s := range old {
		if s.Status == Done && !freshIDs[s.SkillID] {
			out = append(out, s)
			d.KeptDone++
		}
	}
	for _, s := range fresh {
		if prev, ok := done[s.SkillID]; ok && prev.To >= s.To {
			out = append(out, prev)
			d.KeptDone++
			continue
		}
		s.Status = Todo
		out = append(out, s)
		if oldTodo[s.SkillID] {
			d.Kept++
		} else {
			d.Added = append(d.Added, s)
		}
	}
	for _, s := range old {
		if s.Status != Done && !freshIDs[s.SkillID] {
			d.Removed = append(d.Removed, s)
		}
	}
	if s, ok := out.Next(); ok {
		d.Next = &s
	}
	return out, d
}
