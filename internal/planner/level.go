// Package planner turns a skill profile and a goal into a gap analysis and an
// ordered learning path, and tracks progress along that path. It is pure: no
// I/O, no clocks, no LLM.
package planner

import (
	"fmt"
	"strings"
)

// Level is how well someone knows a skill. The zero value means "not at all".
type Level int

// Levels in increasing order.
const (
	None Level = iota
	Beginner
	Intermediate
	Advanced
	Expert
)

// Levels lists the levels a user can pick, lowest first.
var Levels = []Level{Beginner, Intermediate, Advanced, Expert}

var levelNames = [...]string{"none", "beginner", "intermediate", "advanced", "expert"}

// String returns the lower-case name of the level.
func (l Level) String() string {
	if l < None || int(l) >= len(levelNames) {
		return fmt.Sprintf("Level(%d)", int(l))
	}
	return levelNames[l]
}

// Valid reports whether l is one of the defined levels other than None.
func (l Level) Valid() bool { return l >= Beginner && l <= Expert }

// ParseLevel parses a level name (case-insensitive) or its number 1-4.
func ParseLevel(s string) (Level, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	for i, name := range levelNames {
		if l := Level(i); l.Valid() && (s == name || s == fmt.Sprint(i)) {
			return l, nil
		}
	}
	return None, fmt.Errorf("unknown level %q", s)
}

// MarshalText encodes the level by name, so stored JSON stays readable.
func (l Level) MarshalText() ([]byte, error) { return []byte(l.String()), nil }

// UnmarshalText decodes a level name; "none" and "" decode to None.
func (l *Level) UnmarshalText(b []byte) error {
	if s := strings.TrimSpace(string(b)); s == "" || strings.EqualFold(s, "none") {
		*l = None
		return nil
	}
	v, err := ParseLevel(string(b))
	if err != nil {
		return err
	}
	*l = v
	return nil
}
