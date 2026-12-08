// Package skillpath exposes the data files that ship with the service.
//
// The skill graph lives at the repository root (as provided by the challenge
// starter), so it is embedded here and handed to internal/graph by main.
package skillpath

import _ "embed"

// SkillsJSON is the content of skills.json: a flat list of
// {id, name, parent_id} records.
//
//go:embed skills.json
var SkillsJSON []byte
