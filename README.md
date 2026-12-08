# skillpath-go

A learning-path service for developers moving into a new stack. You describe
what you know and where you want to go; skillpath stores your skill profile,
finds the skills you are missing for the goal, orders them into a learning
path, tracks your progress, and uses an LLM to draft your profile and coach
you along the way. Everything keeps working when the LLM does not.

**Stack: Go** (1.27, standard library only: `net/http`, `html/template`,
`embed`, `log/slog`, `encoding/json`). Built for the Proxify hackathon
"Go beyond your stack"; my home stack is PHP/Laravel.

## The five capabilities

| Capability | Where | How |
|---|---|---|
| Skill profile | Profile page | Skills with level (beginner to expert) and years, total experience, and a goal: a **role** (5 in `internal/goal/goals.json`), a **new stack** (any skill in the graph) or a **project** (free text mapped to skills). Stored in a JSON file. |
| Gap analysis | Gap page | Starts from the skill graph in `skills.json`: a skill's parent is its prerequisite, and knowing a skill implies its parents up to intermediate. Lists each missing skill with your level, the level needed and why (goal, prerequisite, added by you). Add or remove skills, and undo your edits. |
| Learning path | Path page | Missing skills in learning order: prerequisites first, then the goal's order. Each step has a target level and an hour estimate. |
| Progress check | Path page | "Mark done" raises your level for that skill, shows what comes next and a coaching note. When the goal, your skills or the gap change, the path is replanned: completed steps are kept and a summary lists what was added and removed and how the next step changed. |
| Agent feature | All pages | The LLM drafts a profile from a bio (levels and years read from your wording), maps a project idea to skills, writes a coaching note for the next step and explains each path change. Every generated text carries a badge: **Written by AI** or **Rule-based fallback: reason**. |

## Run it locally

Requires Go 1.27 or newer.

```sh
go run ./cmd/skillpath
```

Open http://localhost:8080. Without an API key the app runs with rule-based
fallbacks only. To turn on the LLM features:

```sh
export ANTHROPIC_API_KEY=...   # your own key; never commit it
go run ./cmd/skillpath
```

| Env var | Flag | Default | Meaning |
|---|---|---|---|
| `ADDR` | `-addr` | `:8080` | listen address |
| `DATA_FILE` | `-data` | `data/skillpath.json` | JSON store (git-ignored) |
| `ANTHROPIC_API_KEY` | | empty | enables the LLM features |
| `ANTHROPIC_MODEL` | `-model` | `claude-opus-5-5` | model id (e.g. `claude-haiku-5-5` for faster answers) |
| `ANTHROPIC_BASE_URL` | | `https://api.anthropic.com` | API host (proxy or local stub) |
| `LLM_TIMEOUT` | `-llm-timeout` | `20s` | timeout per agent call, retries included |
| `LLM_FORCE_FAIL` | `-llm-force-fail` | off | `1` makes every LLM call fail (same as the header button) |

There is also a read-only JSON API: `GET /api/skills`, `GET /api/roles`,
`GET /api/profiles/{id}` (profile with computed gap and progress).

## How the agent feature fails safely

- The LLM client (`internal/llm`) is ~250 lines on `net/http`: structured
  output via a JSON schema, a context timeout, one retry on 429/5xx/network
  errors, and typed errors for API errors, refusals, truncated and empty
  answers, and a missing key.
- Each agent function (`internal/agent`) returns its result and a note with
  its source (`llm` or `fallback`) and the reason for a fallback.
- LLM output is untrusted. Every skill id and role id is checked against the
  graph and the catalog; made-up ids are dropped, and an answer made only of
  made-up ids is rejected.
- Fallbacks: keyword and alias matching on skill names plus a regex for
  years (profile drafts, project goals), and templates for coaching notes and
  change explanations.
- LLM calls run after the store lock is released, in parallel, and their
  notes are saved on the profile, so pages never wait for the LLM.
- The header shows whether the LLM is on and has a **Simulate LLM failure**
  button to show the fallback live.

## Tests

```sh
gofmt -l .      # prints nothing
go vet ./...
go test ./...
```

Table-driven tests cover the graph, planner, goals and store; the LLM client
runs against `httptest` servers (retry, 5xx, 4xx, refusal, truncation,
timeout); the agent runs against a fake for each failure mode; service and
HTTP handlers run end to end on a temp-dir store. No network or API key is
needed.

## Layout

```
cmd/skillpath/     main: config, wiring, graceful shutdown
internal/graph/    skill graph, prerequisites, keyword matching
internal/goal/     role catalog (goals.json), stack and project goals
internal/planner/  levels, gap, path order, completion, replan diff (pure)
internal/profile/  the stored profile
internal/store/    Store interface, JSON file implementation
internal/llm/      Anthropic Messages API client
internal/agent/    LLM features and their fallbacks
internal/service/  use cases
internal/web/      handlers, templates, CSS, JSON API
```

Decisions and their reasons are in [.worklog/README.md](.worklog/README.md).
Agent instructions are in [AGENTS.md](AGENTS.md).

## Demo script (under 3 minutes)

1. **Profile (agent on).** Start page, "Describe yourself": *"Eight years of
   PHP and Laravel, MySQL in production, Docker for local dev, some Vue.js."*,
   goal *"Become a Go backend developer"*. Draft my profile: skills with
   levels and years, goal set, badge **Written by AI**.
2. **Profile edit.** Add Git at advanced; the path updates.
3. **Gap.** Gap tab: missing skills with reasons (PostgreSQL needs no SQL
   step because MySQL implies it). Remove Redis, add GraphQL; the change
   summary appears.
4. **Path.** Learning path tab: the route, the next step and its AI coaching
   note. Mark Golang done: "Step done", progress bar moves, next step and a
   new note.
5. **Path change.** Profile tab, set a project goal: *"A booking app with a
   React front end and a Go API on PostgreSQL"*. The gap page shows "Your
   path changed": added and removed steps, Golang still done, an AI
   explanation.
6. **Failure.** Click **Simulate LLM failure**. Mark the next step done: the
   coaching note now shows **Rule-based fallback: LLM switched off (forced
   failure)**. Draft a new profile: still works by keyword matching. Turn AI
   back on.
