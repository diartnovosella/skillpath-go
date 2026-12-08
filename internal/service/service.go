// Package service implements the use cases of skillpath on top of the store,
// the planner and the agent. Handlers call the service; the service never
// knows about HTTP.
package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/diartnovosella/skillpath-go/internal/agent"
	"github.com/diartnovosella/skillpath-go/internal/goal"
	"github.com/diartnovosella/skillpath-go/internal/graph"
	"github.com/diartnovosella/skillpath-go/internal/planner"
	"github.com/diartnovosella/skillpath-go/internal/profile"
	"github.com/diartnovosella/skillpath-go/internal/store"
)

// ErrInvalid wraps every validation error, so callers can map it to a 400.
var ErrInvalid = errors.New("invalid input")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Service runs the use cases. It is safe for concurrent use.
type Service struct {
	store store.Store
	graph *graph.Graph
	goals *goal.Catalog
	agent *agent.Agent
	now   func() time.Time
}

// New returns a service.
func New(st store.Store, g *graph.Graph, goals *goal.Catalog, ag *agent.Agent) *Service {
	return &Service{store: st, graph: g, goals: goals, agent: ag, now: time.Now}
}

// Graph returns the skill graph.
func (s *Service) Graph() *graph.Graph { return s.graph }

// Goals returns the role catalog.
func (s *Service) Goals() *goal.Catalog { return s.goals }

// Agent returns the agent (for its status and force-fail switch).
func (s *Service) Agent() *agent.Agent { return s.agent }

// List returns all profiles, newest first.
func (s *Service) List(ctx context.Context) ([]profile.Profile, error) {
	return s.store.List(ctx)
}

// Get returns one profile.
func (s *Service) Get(ctx context.Context, id string) (profile.Profile, error) {
	return s.store.Get(ctx, id)
}

// Gap returns the profile's current gap in learning order.
func (s *Service) Gap(p profile.Profile) []planner.GapItem {
	targets, err := s.targets(p)
	if err != nil {
		return nil
	}
	return planner.Gap(s.graph, p.Levels(), targets, p.Adjust)
}

// Create stores a new, empty profile.
func (s *Service) Create(ctx context.Context, name string, years int) (profile.Profile, error) {
	p, err := s.newProfile(name, years)
	if err != nil {
		return profile.Profile{}, err
	}
	if err := s.store.Create(ctx, p); err != nil {
		return profile.Profile{}, err
	}
	return p, nil
}

// CreateFromBio lets the agent draft skills, experience and goal from free
// text, then plans the path. It works with or without the LLM.
func (s *Service) CreateFromBio(ctx context.Context, name, bio, goalText string) (profile.Profile, error) {
	bio, goalText = strings.TrimSpace(bio), strings.TrimSpace(goalText)
	if bio == "" {
		return profile.Profile{}, invalid("tell us a bit about yourself")
	}
	if len(bio) > 4000 || len(goalText) > 1000 {
		return profile.Profile{}, invalid("text is too long")
	}
	draft, note := s.agent.DraftProfile(ctx, bio, goalText)

	p, err := s.newProfile(name, draft.YearsExperience)
	if err != nil {
		return profile.Profile{}, err
	}
	p.Bio = bio
	p.Skills = draft.Skills
	p.Goal = draft.Goal
	p.Draft = &note
	if _, err := s.plan(&p); err != nil {
		// A drafted goal that cannot be planned is dropped, not fatal.
		p.Goal, p.Path = nil, nil
	}
	if err := s.store.Create(ctx, p); err != nil {
		return profile.Profile{}, err
	}
	return s.annotate(ctx, p, "", planner.Diff{})
}

func (s *Service) newProfile(name string, years int) (profile.Profile, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Learner"
	}
	if len(name) > 80 {
		return profile.Profile{}, invalid("name is too long")
	}
	if years < 0 || years > 60 {
		return profile.Profile{}, invalid("years of experience must be between 0 and 60")
	}
	now := s.now()
	return profile.Profile{
		ID:              strings.ToLower(rand.Text()[:10]),
		Name:            name,
		YearsExperience: years,
		CreatedAt:       now,
		UpdatedAt:       now,
	}, nil
}

// UpdateDetails changes the name and years of experience.
func (s *Service) UpdateDetails(ctx context.Context, id, name string, years int) (profile.Profile, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 80 {
		return profile.Profile{}, invalid("name must be 1 to 80 characters")
	}
	if years < 0 || years > 60 {
		return profile.Profile{}, invalid("years of experience must be between 0 and 60")
	}
	return s.mutate(ctx, id, fmt.Sprintf("You set your experience to %d years, which changes the time estimates", years),
		func(p *profile.Profile) error {
			p.Name, p.YearsExperience = name, years
			return nil
		})
}

// SetSkill adds a skill to the profile or changes its level.
func (s *Service) SetSkill(ctx context.Context, id string, skillID int, level planner.Level, years int) (profile.Profile, error) {
	if !s.graph.Has(skillID) {
		return profile.Profile{}, invalid("unknown skill %d", skillID)
	}
	if !level.Valid() {
		return profile.Profile{}, invalid("unknown level")
	}
	if years < 0 || years > 60 {
		return profile.Profile{}, invalid("years must be between 0 and 60")
	}
	cause := fmt.Sprintf("You set %s to %s", s.graph.Name(skillID), level)
	return s.mutate(ctx, id, cause, func(p *profile.Profile) error {
		p.SetSkill(skillID, level, years)
		return nil
	})
}

// RemoveSkill deletes a skill from the profile.
func (s *Service) RemoveSkill(ctx context.Context, id string, skillID int) (profile.Profile, error) {
	cause := fmt.Sprintf("You removed %s from your skills", s.graph.Name(skillID))
	return s.mutate(ctx, id, cause, func(p *profile.Profile) error {
		p.RemoveSkill(skillID)
		return nil
	})
}

// SetGoal replaces the goal. A project goal given as text only is mapped to
// skills by the agent (or by keyword matching) first.
func (s *Service) SetGoal(ctx context.Context, id string, g goal.Goal) (profile.Profile, error) {
	var note *profile.Note
	if g.Kind == goal.KindProject && len(g.SkillIDs) == 0 {
		g.Text = strings.TrimSpace(g.Text)
		if g.Text == "" || len(g.Text) > 1000 {
			return profile.Profile{}, invalid("describe the project in 1 to 1000 characters")
		}
		ids, n := s.agent.ProjectSkills(ctx, g.Text)
		g.SkillIDs, note = ids, &n
	}
	if err := s.goals.Validate(g); err != nil {
		if note != nil && len(g.SkillIDs) == 0 {
			return profile.Profile{}, invalid("%s (%s)", note.Text, note.Reason)
		}
		return profile.Profile{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	cause := fmt.Sprintf("You changed your goal (%s)", s.goals.Describe(g))
	return s.mutate(ctx, id, cause, func(p *profile.Profile) error {
		p.Goal, p.GoalNote = &g, note
		p.Adjust = planner.Adjustments{} // edits to the old gap do not carry over
		return nil
	})
}

// AddToGap adds a skill the user wants to learn on top of the goal.
func (s *Service) AddToGap(ctx context.Context, id string, skillID int) (profile.Profile, error) {
	if !s.graph.Has(skillID) {
		return profile.Profile{}, invalid("unknown skill %d", skillID)
	}
	cause := fmt.Sprintf("You added %s to your gap", s.graph.Name(skillID))
	return s.mutate(ctx, id, cause, func(p *profile.Profile) error {
		p.Adjust.Add(skillID)
		return nil
	})
}

// RemoveFromGap takes a skill out of the gap.
func (s *Service) RemoveFromGap(ctx context.Context, id string, skillID int) (profile.Profile, error) {
	cause := fmt.Sprintf("You removed %s from your gap", s.graph.Name(skillID))
	return s.mutate(ctx, id, cause, func(p *profile.Profile) error {
		p.Adjust.Remove(skillID)
		return nil
	})
}

// RestoreGap undoes the user's add or remove for a skill.
func (s *Service) RestoreGap(ctx context.Context, id string, skillID int) (profile.Profile, error) {
	cause := fmt.Sprintf("You restored %s to the computed gap", s.graph.Name(skillID))
	return s.mutate(ctx, id, cause, func(p *profile.Profile) error {
		p.Adjust.Clear(skillID)
		return nil
	})
}

// CompleteStep marks a path step as done, raises the profile's level for
// that skill, and prepares the coaching note for the next step.
func (s *Service) CompleteStep(ctx context.Context, id string, skillID int) (profile.Profile, error) {
	p, err := s.store.Update(ctx, id, func(p *profile.Profile) error {
		path, _, _, err := p.Path.Complete(skillID)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInvalid, err)
		}
		for _, st := range path {
			if st.SkillID == skillID {
				p.RaiseSkill(skillID, st.To)
			}
		}
		p.Path = path
		p.UpdatedAt = s.now()
		return nil
	})
	if err != nil {
		return profile.Profile{}, err
	}
	return s.annotate(ctx, p, "", planner.Diff{})
}

// mutate applies fn, replans, and records the change. The LLM work happens
// after the store lock is released.
func (s *Service) mutate(ctx context.Context, id, cause string, fn func(*profile.Profile) error) (profile.Profile, error) {
	var diff planner.Diff
	var changed bool
	p, err := s.store.Update(ctx, id, func(p *profile.Profile) error {
		if err := fn(p); err != nil {
			return err
		}
		hadPath := len(p.Path) > 0
		d, err := s.plan(p)
		if err != nil {
			return err
		}
		diff = d
		changed = hadPath && !d.Empty()
		if changed {
			p.LastChange = &profile.Change{
				At:    s.now(),
				Cause: cause,
				Diff:  d,
				Explanation: profile.Note{
					Text: agent.RuleExplain(cause, d), Source: profile.SourceFallback,
					Reason: "explanation not generated yet",
				},
			}
		}
		p.UpdatedAt = s.now()
		return nil
	})
	if err != nil {
		return profile.Profile{}, err
	}
	if !changed {
		cause = ""
	}
	return s.annotate(ctx, p, cause, diff)
}

// plan rebuilds the path from the current profile and goal.
func (s *Service) plan(p *profile.Profile) (planner.Diff, error) {
	targets, err := s.targets(*p)
	if err != nil {
		return planner.Diff{}, err
	}
	gap := planner.Gap(s.graph, p.Levels(), targets, p.Adjust)
	fresh := planner.Build(gap, func(id int) bool { return s.graph.Depth(id) == 0 }, p.YearsExperience)
	path, diff := planner.Replan(p.Path, fresh)
	p.Path = path
	return diff, nil
}

func (s *Service) targets(p profile.Profile) ([]planner.Target, error) {
	if p.Goal == nil {
		return nil, nil
	}
	ts, err := s.goals.Targets(*p.Goal)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return ts, nil
}

// annotate asks the agent for the change explanation (if cause is set) and
// a coaching note for a new next step, in parallel, then stores them. A
// failure to store notes is not fatal: the profile is already saved.
func (s *Service) annotate(ctx context.Context, p profile.Profile, cause string, diff planner.Diff) (profile.Profile, error) {
	next, hasNext := p.Path.Next()
	needCoach := hasNext && (p.Coach == nil || p.Coach.SkillID != next.SkillID)
	if cause == "" && !needCoach && (hasNext || p.Coach == nil) {
		return p, nil
	}

	var explanation, coach profile.Note
	var wg sync.WaitGroup
	if cause != "" {
		wg.Go(func() { explanation = s.agent.ExplainChange(ctx, p, cause, diff) })
	}
	if needCoach {
		wg.Go(func() { coach = s.agent.Coach(ctx, p, next) })
	}
	wg.Wait()

	updated, err := s.store.Update(ctx, p.ID, func(cur *profile.Profile) error {
		if cause != "" && cur.LastChange != nil && cur.LastChange.Cause == cause {
			cur.LastChange.Explanation = explanation
		}
		switch n, ok := cur.Path.Next(); {
		case !ok:
			cur.Coach = nil
		case needCoach && n.SkillID == next.SkillID:
			cur.Coach = &profile.Coach{SkillID: next.SkillID, Note: coach}
		}
		return nil
	})
	if err != nil {
		// The action itself is saved; only the notes are lost.
		slog.WarnContext(ctx, "store agent notes", "profile", p.ID, "err", err)
		return p, nil
	}
	return updated, nil
}
