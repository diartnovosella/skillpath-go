// Package goal defines what a learner aims for: a role from the catalog, a
// new stack (any skill in the graph), or a free-text project mapped to
// skills.
package goal

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/diartnovosella2/skillpath-go/internal/graph"
	"github.com/diartnovosella2/skillpath-go/internal/planner"
)

// Kind is the type of goal.
type Kind string

// Goal kinds.
const (
	KindRole    Kind = "role"
	KindStack   Kind = "stack"
	KindProject Kind = "project"
)

// StackLevel is the level targeted when the goal is a new stack.
const StackLevel = planner.Advanced

// ProjectLevel is the level targeted for each skill a project needs.
const ProjectLevel = planner.Intermediate

// Goal is what the learner wants to reach. Only the fields for its Kind are
// set: RoleID for a role, SkillID for a stack, Text and SkillIDs for a
// project.
type Goal struct {
	Kind     Kind   `json:"kind"`
	RoleID   string `json:"role_id,omitempty"`
	SkillID  int    `json:"skill_id,omitempty"`
	Text     string `json:"text,omitempty"`
	SkillIDs []int  `json:"skill_ids,omitempty"`
}

// Role is a job profile from the catalog.
type Role struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Skills      []planner.Target `json:"skills"`
}

// Catalog holds the known roles.
type Catalog struct {
	graph *graph.Graph
	roles []Role
}

//go:embed goals.json
var defaultRoles []byte

// Default loads the embedded role catalog.
func Default(g *graph.Graph) (*Catalog, error) {
	return Load(bytes.NewReader(defaultRoles), g)
}

// Load reads a JSON list of roles and checks every skill id against g.
func Load(r io.Reader, g *graph.Graph) (*Catalog, error) {
	var roles []Role
	if err := json.NewDecoder(r).Decode(&roles); err != nil {
		return nil, fmt.Errorf("decode roles: %w", err)
	}
	seen := map[string]bool{}
	for _, role := range roles {
		if role.ID == "" || seen[role.ID] {
			return nil, fmt.Errorf("role id %q is empty or duplicated", role.ID)
		}
		seen[role.ID] = true
		if len(role.Skills) == 0 {
			return nil, fmt.Errorf("role %q has no skills", role.ID)
		}
		for _, t := range role.Skills {
			if !g.Has(t.SkillID) || !t.Level.Valid() {
				return nil, fmt.Errorf("role %q: invalid target %+v", role.ID, t)
			}
		}
	}
	return &Catalog{graph: g, roles: roles}, nil
}

// Roles returns all roles in catalog order.
func (c *Catalog) Roles() []Role { return c.roles }

// Role finds a role by id.
func (c *Catalog) Role(id string) (Role, bool) {
	for _, r := range c.roles {
		if r.ID == id {
			return r, true
		}
	}
	return Role{}, false
}

// ErrInvalid is returned for goals that cannot be turned into targets.
var ErrInvalid = errors.New("invalid goal")

// Validate checks that the goal refers to things that exist.
func (c *Catalog) Validate(gl Goal) error {
	_, err := c.Targets(gl)
	return err
}

// Targets turns a goal into the skills (and levels) it requires.
func (c *Catalog) Targets(gl Goal) ([]planner.Target, error) {
	switch gl.Kind {
	case KindRole:
		r, ok := c.Role(gl.RoleID)
		if !ok {
			return nil, fmt.Errorf("%w: unknown role %q", ErrInvalid, gl.RoleID)
		}
		return r.Skills, nil
	case KindStack:
		if !c.graph.Has(gl.SkillID) {
			return nil, fmt.Errorf("%w: unknown skill %d", ErrInvalid, gl.SkillID)
		}
		return []planner.Target{{SkillID: gl.SkillID, Level: StackLevel}}, nil
	case KindProject:
		var ts []planner.Target
		for _, id := range gl.SkillIDs {
			if c.graph.Has(id) {
				ts = append(ts, planner.Target{SkillID: id, Level: ProjectLevel})
			}
		}
		if len(ts) == 0 {
			return nil, fmt.Errorf("%w: no known skills for project %q", ErrInvalid, gl.Text)
		}
		return ts, nil
	default:
		return nil, fmt.Errorf("%w: unknown kind %q", ErrInvalid, gl.Kind)
	}
}

// Describe returns a short human-readable label for the goal.
func (c *Catalog) Describe(gl Goal) string {
	switch gl.Kind {
	case KindRole:
		if r, ok := c.Role(gl.RoleID); ok {
			return "Role: " + r.Name
		}
	case KindStack:
		if c.graph.Has(gl.SkillID) {
			return "New stack: " + c.graph.Name(gl.SkillID)
		}
	case KindProject:
		names := make([]string, 0, len(gl.SkillIDs))
		for _, id := range gl.SkillIDs {
			names = append(names, c.graph.Name(id))
		}
		return fmt.Sprintf("Project: %s (%s)", shorten(gl.Text, 60), strings.Join(names, ", "))
	}
	return "No goal"
}

// FromText guesses a goal from free text with rules only: a role whose name
// or id appears in the text (case-insensitive), else a single mentioned skill as a new stack,
// else a project made of the mentioned skills. ok is false when nothing in
// the text matches.
func (c *Catalog) FromText(text string) (Goal, bool) {
	lower := strings.ToLower(text)
	for _, r := range c.roles {
		if strings.Contains(lower, strings.ToLower(r.Name)) || strings.Contains(lower, r.ID) {
			return Goal{Kind: KindRole, RoleID: r.ID}, true
		}
	}
	ids := c.graph.Match(text)
	switch len(ids) {
	case 0:
		return Goal{}, false
	case 1:
		return Goal{Kind: KindStack, SkillID: ids[0]}, true
	default:
		return Goal{Kind: KindProject, Text: strings.TrimSpace(text), SkillIDs: ids}, true
	}
}

// shorten cuts s to at most n runes at a word boundary, adding an ellipsis.
func shorten(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	cut := string(r[:n])
	if i := strings.LastIndexByte(cut, ' '); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;") + "…"
}
