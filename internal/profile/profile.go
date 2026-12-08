// Package profile defines the learner profile that the service stores: skills
// with levels and experience, a goal, gap adjustments, the learning path and
// the agent notes shown next to them.
package profile

import (
	"slices"
	"time"

	"github.com/diartnovosella2/skillpath-go/internal/goal"
	"github.com/diartnovosella2/skillpath-go/internal/planner"
)

// SkillLevel is a skill the learner already has.
type SkillLevel struct {
	SkillID int           `json:"skill_id"`
	Level   planner.Level `json:"level"`
	Years   int           `json:"years,omitempty"`
}

// Source says where a piece of generated text came from.
type Source string

// Sources of generated text.
const (
	SourceLLM      Source = "llm"
	SourceFallback Source = "fallback"
)

// Note is text written by the agent, with where it came from. Reason
// explains why the fallback was used; it is empty for LLM notes.
type Note struct {
	Text   string `json:"text"`
	Source Source `json:"source"`
	Reason string `json:"reason,omitempty"`
}

// Coach is the coaching note for one step of the path.
type Coach struct {
	SkillID int `json:"skill_id"`
	Note
}

// Change records the last time the path was replanned.
type Change struct {
	At          time.Time    `json:"at"`
	Cause       string       `json:"cause"`
	Diff        planner.Diff `json:"diff"`
	Explanation Note         `json:"explanation"`
}

// Profile is one learner.
type Profile struct {
	ID              string              `json:"id"`
	Name            string              `json:"name"`
	Bio             string              `json:"bio,omitempty"`
	YearsExperience int                 `json:"years_experience"`
	Skills          []SkillLevel        `json:"skills"`
	Goal            *goal.Goal          `json:"goal,omitempty"`
	GoalNote        *Note               `json:"goal_note,omitempty"` // how a project goal was mapped to skills
	Adjust          planner.Adjustments `json:"adjust"`
	Path            planner.Path        `json:"path,omitempty"`
	Coach           *Coach              `json:"coach,omitempty"`
	LastChange      *Change             `json:"last_change,omitempty"`
	Draft           *Note               `json:"draft,omitempty"` // how the profile was drafted from a bio
	CreatedAt       time.Time           `json:"created_at"`
	UpdatedAt       time.Time           `json:"updated_at"`
}

// Levels returns the learner's skills as a map from skill id to level.
func (p *Profile) Levels() map[int]planner.Level {
	m := make(map[int]planner.Level, len(p.Skills))
	for _, s := range p.Skills {
		m[s.SkillID] = s.Level
	}
	return m
}

// Level returns the learner's own level for a skill (None if absent).
func (p *Profile) Level(skillID int) planner.Level {
	if i := p.index(skillID); i >= 0 {
		return p.Skills[i].Level
	}
	return planner.None
}

// SetSkill adds a skill or updates its level and years.
func (p *Profile) SetSkill(skillID int, level planner.Level, years int) {
	if i := p.index(skillID); i >= 0 {
		p.Skills[i].Level = level
		p.Skills[i].Years = years
		return
	}
	p.Skills = append(p.Skills, SkillLevel{SkillID: skillID, Level: level, Years: years})
}

// RaiseSkill sets the skill to at least level, keeping its years.
func (p *Profile) RaiseSkill(skillID int, level planner.Level) {
	if i := p.index(skillID); i >= 0 {
		p.Skills[i].Level = max(p.Skills[i].Level, level)
		return
	}
	p.Skills = append(p.Skills, SkillLevel{SkillID: skillID, Level: level})
}

// RemoveSkill deletes a skill from the profile.
func (p *Profile) RemoveSkill(skillID int) {
	p.Skills = slices.DeleteFunc(p.Skills, func(s SkillLevel) bool { return s.SkillID == skillID })
}

func (p *Profile) index(skillID int) int {
	return slices.IndexFunc(p.Skills, func(s SkillLevel) bool { return s.SkillID == skillID })
}
