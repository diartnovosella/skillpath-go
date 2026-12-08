# Work log

Record the decisions that shaped your solution, and why you made them. Pick real choices you had to weigh, not every small step. Judges and reviewers read this alongside your code, demo and agent files.

Keep it short: a few lines per field is enough. Don't put your name or other personal details in this file.

## Linking decisions to your git history

Every decision must be traceable in your commits. Follow these three rules:

1. **Give each decision an ID**: `D1`, `D2`, `D3`, and so on, in the order you make them.
2. **Log it when you make it.** Add the entry to this file in the same commit as the first code that carries the decision out, or in an earlier commit. Don't write the log at the end.
3. **Tag every commit that carries the decision out** with a trailer on the last line of the commit message:

   ```
   Add retry wrapper for outbound HTTP calls

   Decision: D4
   ```

   A commit that carries out more than one decision gets one trailer line per decision.

Don't squash, rebase or force-push your history, because that removes the link between this log and your code.

Check your links before you submit:

```
git log --grep="Decision: D4" --oneline
git log --oneline -- .worklog/README.md
```

The first command should list the commits for that decision. The second should show this file growing over the five days, not appearing in one commit at the end.

## About your build

| | |
|---|---|
| Stack you built in | Go 1.27 (standard library only) |
| Interface (API, CLI, UI, other) | Server-rendered web UI (html/template), plus a small read-only JSON API |
| Coding agent(s) and model(s) | Claude Code (desktop app), Claude Opus 5.5 |
| LLM used in the agent feature | Anthropic Claude via the Messages API (`claude-opus-5-5` by default, configurable) |
| Extensions built, if any | |

## Decisions

### D1. Go with a server-rendered web UI

- **When:** day 1
- **Area:** architecture, interface
- **Context:** home stack is PHP/Laravel; the medium-distance stacks include Go. The demo is a 3-minute screen recording, so the interface must show all five capabilities quickly.
- **Options considered:** JSON API only (demo through curl); CLI; server-rendered UI with `html/template`; SPA on top of an API.
- **Choice:** Go, with a server-rendered UI (`net/http` + `html/template` + embedded CSS, no JavaScript framework).
- **Why:** a UI makes the five capabilities visible in a video; server rendering keeps everything in idiomatic Go with no frontend toolchain. Trade-off: full page reloads on every action.
- **Agent's role:** I chose Go and the UI; the agent proposed the package layout in AGENTS.md, which I reviewed.
- **Commits:** see `git log --grep="Decision: D1"`
- **Looking back:**

### D2. Agent setup: one AGENTS.md, CLAUDE.md points to it

- **When:** day 1
- **Area:** agent setup
- **Context:** the coding agent needs Go conventions, test commands and the LLM failure policy before writing code, and judges read the agent files.
- **Options considered:** conventions only in CLAUDE.md; tool-neutral AGENTS.md with a one-line CLAUDE.md pointer; no agent file, prompts only.
- **Choice:** AGENTS.md holds everything (layout, idioms, commands, failure policy, commit rules); CLAUDE.md only points to it.
- **Why:** one source of truth that any agent can read; the failure policy is written down before the agent code exists.
- **Agent's role:** the agent drafted AGENTS.md from my brief (gofmt, vet, table-driven tests, stdlib first, trailers, no AI attribution); I trimmed it.
- **Commits:** see `git log --grep="Decision: D2"`
- **Looking back:**

### D3. Parent skill = prerequisite, and knowing a child implies its parents

- **When:** day 1
- **Area:** data, domain
- **Context:** `skills.json` is a tree (`parent_id`). The gap and the path need a rule for what the tree means.
- **Options considered:** treat the tree as categories only; parent = prerequisite; hand-written prerequisite edges per skill.
- **Choice:** parent = prerequisite (JavaScript before TypeScript before Angular). A goal skill pulls in its missing ancestors, and a skill you already have implies its ancestors up to intermediate (Laravel implies PHP).
- **Why:** uses the graph as given, needs no extra data, and gives a natural ordering. Trade-off: a few parents are categories ("DevOps" above "Terraform"), so they show up as broad prerequisite steps.
- **Agent's role:** the agent proposed the rule and the keyword matcher (longest name wins, word boundaries, a short alias list); I asked it to avoid matching the English word "go".
- **Commits:** see `git log --grep="Decision: D3"`
- **Looking back:**

### D4. Path order and replanning that never loses progress

- **When:** day 1
- **Area:** domain
- **Context:** the path must be ordered, and the progress check must say what happens when the goal, the profile or the gap changes.
- **Options considered:** sort by depth only; full topological sort with a priority queue; "prerequisites first, then goal order" from one depth-first walk; rebuild the path from scratch on every change.
- **Choice:** one walk over the goal targets (then user-added skills) that emits missing ancestors before each skill. Replanning merges the new path into the old one: done steps stay done (or stay as history), and a `Diff` lists added and removed steps and the old and new next step. Completing a step raises the profile level for that skill.
- **Why:** the order follows the goal the user set and is always prerequisite-safe; the diff gives the progress check something concrete to show and explain. Hours are a simple estimate (12 h per level for root skills, 8 h for others, less for 5+ and 10+ years of experience).
- **Agent's role:** the agent wrote the planner as pure functions with table-driven tests first; I checked the replan cases (new goal, completed skill dropping out of the gap, empty path).
- **Commits:** see `git log --grep="Decision: D4"`
- **Looking back:**

### D5. Three goal kinds from one embedded role catalog

- **When:** day 1
- **Area:** domain, data
- **Context:** a goal can be a role, a project or a new stack, but `skills.json` has no roles.
- **Options considered:** let the LLM invent role requirements on the fly; a fixed role catalog in code; an embedded `goals.json` validated against the graph at start-up.
- **Choice:** `goals.json` (5 roles, each a list of skill + level) embedded with `go:embed`. A stack goal is any skill in the graph (target: advanced). A project goal is free text mapped to skills (by the agent, or by keyword match).
- **Why:** role requirements stay reviewable data, the app refuses to start on a typo'd skill id, and the gap is deterministic for the same goal. Trade-off: only five roles.
- **Agent's role:** the agent drafted the roles from the 100 skills in the graph; I picked which roles to include.
- **Commits:** see `git log --grep="Decision: D5"`
- **Looking back:**

### D6. JSON file behind a `Store` interface instead of a database

- **When:** day 1
- **Area:** data, architecture
- **Context:** profiles, goals and paths must survive restarts; setup must stay `go run` simple.
- **Options considered:** SQLite (cgo `mattn/go-sqlite3` or pure-Go `modernc.org/sqlite`); PostgreSQL in Docker; in-memory only; one JSON file.
- **Choice:** a `store.Store` interface with a JSON-file implementation: all profiles in memory behind a mutex, each write goes to a temp file, is synced, then renamed over the old one. `Update(id, fn)` does read-modify-write under the lock.
- **Why:** no cgo, no extra module, no container; atomic rename means no torn files. `Update` prevents lost updates. Trade-off: the whole file is rewritten on every change, fine for a demo, not for many users. A SQL store could implement the same interface later.
- **Agent's role:** the agent proposed SQLite first; I steered to stdlib-only and asked for the concurrency test.
- **Commits:** see `git log --grep="Decision: D6"`
- **Looking back:**

## Anything else

Optional: known limitations, shortcuts you took because of the five-day window, or what you'd build next.
