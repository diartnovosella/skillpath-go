// Package graph loads the skill graph and answers questions about it.
//
// Every skill has at most one parent. The parent is treated as a
// prerequisite: you learn JavaScript before TypeScript, and TypeScript before
// Angular.
package graph

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Skill is one node of the skill graph.
type Skill struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	ParentID *int   `json:"parent_id"`
}

// Graph is an immutable, validated skill graph. It is safe for concurrent use.
type Graph struct {
	skills map[int]Skill
	byName map[string]int
	sorted []Skill // by name, for menus
}

// Load reads a JSON array of skills and validates it: ids are unique, names
// are unique (case-insensitive), every parent exists and there are no cycles.
func Load(r io.Reader) (*Graph, error) {
	var list []Skill
	if err := json.NewDecoder(r).Decode(&list); err != nil {
		return nil, fmt.Errorf("decode skills: %w", err)
	}
	if len(list) == 0 {
		return nil, errors.New("skill graph is empty")
	}

	g := &Graph{
		skills: make(map[int]Skill, len(list)),
		byName: make(map[string]int, len(list)),
	}
	for _, s := range list {
		s.Name = strings.TrimSpace(s.Name)
		if s.Name == "" {
			return nil, fmt.Errorf("skill %d has no name", s.ID)
		}
		if _, dup := g.skills[s.ID]; dup {
			return nil, fmt.Errorf("duplicate skill id %d", s.ID)
		}
		key := normalize(s.Name)
		if other, dup := g.byName[key]; dup {
			return nil, fmt.Errorf("skills %d and %d share the name %q", other, s.ID, s.Name)
		}
		g.skills[s.ID] = s
		g.byName[key] = s.ID
	}
	for _, s := range g.skills {
		if s.ParentID == nil {
			continue
		}
		if _, ok := g.skills[*s.ParentID]; !ok {
			return nil, fmt.Errorf("skill %d (%s) has unknown parent %d", s.ID, s.Name, *s.ParentID)
		}
	}
	for id := range g.skills {
		if err := g.checkCycle(id); err != nil {
			return nil, err
		}
	}

	g.sorted = make([]Skill, 0, len(g.skills))
	for _, s := range g.skills {
		g.sorted = append(g.sorted, s)
	}
	slices.SortFunc(g.sorted, func(a, b Skill) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return g, nil
}

func (g *Graph) checkCycle(id int) error {
	seen := map[int]bool{}
	for cur, ok := g.skills[id]; ok && cur.ParentID != nil; cur, ok = g.skills[*cur.ParentID] {
		if seen[cur.ID] {
			return fmt.Errorf("skill %d is part of a parent cycle", id)
		}
		seen[cur.ID] = true
	}
	return nil
}

// Skill returns the skill with the given id.
func (g *Graph) Skill(id int) (Skill, bool) {
	s, ok := g.skills[id]
	return s, ok
}

// Name returns the skill's name, or a placeholder for unknown ids.
func (g *Graph) Name(id int) string {
	if s, ok := g.skills[id]; ok {
		return s.Name
	}
	return fmt.Sprintf("unknown skill %d", id)
}

// ByName finds a skill by its exact name, ignoring case and surrounding space.
func (g *Graph) ByName(name string) (Skill, bool) {
	id, ok := g.byName[normalize(name)]
	if !ok {
		return Skill{}, false
	}
	return g.skills[id], true
}

// Has reports whether id is a known skill.
func (g *Graph) Has(id int) bool {
	_, ok := g.skills[id]
	return ok
}

// All returns every skill, sorted by name. The slice is a copy.
func (g *Graph) All() []Skill {
	return slices.Clone(g.sorted)
}

// Len returns the number of skills.
func (g *Graph) Len() int { return len(g.skills) }

// Ancestors returns the prerequisites of id, root first, excluding id itself.
func (g *Graph) Ancestors(id int) []Skill {
	var chain []Skill
	s, ok := g.skills[id]
	for ok && s.ParentID != nil {
		s, ok = g.skills[*s.ParentID]
		if ok {
			chain = append(chain, s)
		}
	}
	slices.Reverse(chain)
	return chain
}

// Depth is the number of prerequisites above id: 0 for a root skill.
func (g *Graph) Depth(id int) int {
	return len(g.Ancestors(id))
}

func normalize(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}
