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
- **Agent's role:** I chose Go and asked for a stdlib-first web UI; the agent proposed the package layout written down in AGENTS.md.
- **Commits:** see `git log --grep="Decision: D1"`
- **Looking back:**

### D2. Agent setup: one AGENTS.md, CLAUDE.md points to it

- **When:** day 1
- **Area:** agent setup
- **Context:** the coding agent needs Go conventions, test commands and the LLM failure policy before writing code, and judges read the agent files.
- **Options considered:** conventions only in CLAUDE.md; tool-neutral AGENTS.md with a one-line CLAUDE.md pointer; no agent file, prompts only.
- **Choice:** AGENTS.md holds everything (layout, idioms, commands, failure policy, commit rules); CLAUDE.md only points to it.
- **Why:** one source of truth that any agent can read; the failure policy is written down before the agent code exists.
- **Agent's role:** the agent drafted AGENTS.md from my brief (gofmt, vet, table-driven tests, stdlib first, trailers, no AI attribution, LLM failure policy).
- **Commits:** see `git log --grep="Decision: D2"`
- **Looking back:**

### D3. Parent skill = prerequisite, and knowing a child implies its parents

- **When:** day 1
- **Area:** data, domain
- **Context:** `skills.json` is a tree (`parent_id`). The gap and the path need a rule for what the tree means.
- **Options considered:** treat the tree as categories only; parent = prerequisite; hand-written prerequisite edges per skill.
- **Choice:** parent = prerequisite (JavaScript before TypeScript before Angular). A goal skill pulls in its missing ancestors, and a skill you already have implies its ancestors up to intermediate (Laravel implies PHP).
- **Why:** uses the graph as given, needs no extra data, and gives a natural ordering. Trade-off: a few parents are categories ("DevOps" above "Terraform"), so they show up as broad prerequisite steps.
- **Agent's role:** my brief set parent = prerequisite; the agent added the "child implies parent" rule and the keyword matcher (longest name wins, word boundaries, aliases, no match on the plain English word "go").
- **Commits:** see `git log --grep="Decision: D3"`
- **Looking back:**

### D4. Path order and replanning that never loses progress

- **When:** day 1
- **Area:** domain
- **Context:** the path must be ordered, and the progress check must say what happens when the goal, the profile or the gap changes.
- **Options considered:** sort by depth only; full topological sort with a priority queue; "prerequisites first, then goal order" from one depth-first walk; rebuild the path from scratch on every change.
- **Choice:** one walk over the goal targets (then user-added skills) that emits missing ancestors before each skill. Replanning merges the new path into the old one: done steps stay done (or stay as history), and a `Diff` lists added and removed steps and the old and new next step. Completing a step raises the profile level for that skill.
- **Why:** the order follows the goal the user set and is always prerequisite-safe; the diff gives the progress check something concrete to show and explain. Hours are a simple estimate (12 h per level for root skills, 8 h for others, less for 5+ and 10+ years of experience).
- **Agent's role:** my brief outlined gap, topological path and a replan diff; the agent wrote the planner as pure functions with table-driven tests (new goal, completed skill dropping out of the gap, empty path).
- **Commits:** see `git log --grep="Decision: D4"`
- **Looking back:**

### D5. Three goal kinds from one embedded role catalog

- **When:** day 1
- **Area:** domain, data
- **Context:** a goal can be a role, a project or a new stack, but `skills.json` has no roles.
- **Options considered:** let the LLM invent role requirements on the fly; a fixed role catalog in code; an embedded `goals.json` validated against the graph at start-up.
- **Choice:** `goals.json` (5 roles, each a list of skill + level) embedded with `go:embed`. A stack goal is any skill in the graph (target: advanced). A project goal is free text mapped to skills (by the agent, or by keyword match).
- **Why:** role requirements stay reviewable data, the app refuses to start on a typo'd skill id, and the gap is deterministic for the same goal. Trade-off: only five roles.
- **Agent's role:** my brief named example roles (Go backend, full-stack TypeScript, DevOps, AI engineer); the agent picked the skills and levels for each from the graph and added a QA role.
- **Commits:** see `git log --grep="Decision: D5"`
- **Looking back:**

### D6. JSON file behind a `Store` interface instead of a database

- **When:** day 1
- **Area:** data, architecture
- **Context:** profiles, goals and paths must survive restarts; setup must stay `go run` simple.
- **Options considered:** SQLite (cgo `mattn/go-sqlite3` or pure-Go `modernc.org/sqlite`); PostgreSQL in Docker; in-memory only; one JSON file.
- **Choice:** a `store.Store` interface with a JSON-file implementation: all profiles in memory behind a mutex, each write goes to a temp file, is synced, then renamed over the old one. `Update(id, fn)` does read-modify-write under the lock.
- **Why:** no cgo, no extra module, no container; atomic rename means no torn files. `Update` prevents lost updates. Trade-off: the whole file is rewritten on every change, fine for a demo, not for many users. A SQL store could implement the same interface later.
- **Agent's role:** my brief asked for stdlib only and a mutex + temp-file-and-rename store; the agent wrote it with `Update(fn)` and a concurrency test.
- **Commits:** see `git log --grep="Decision: D6"`
- **Looking back:**

### D7. Own Messages API client over net/http instead of the Go SDK

- **When:** day 1
- **Area:** agent feature, dependencies
- **Context:** the agent needs one kind of call: a prompt, maybe a JSON schema, get text back, with timeouts and clear errors.
- **Options considered:** the official `anthropic-sdk-go`; a ~250-line client on `net/http`.
- **Choice:** `internal/llm`: one `Complete(ctx, Request)` method, `x-api-key` from `ANTHROPIC_API_KEY`, structured output via `output_config.format`, effort `low`, server-side refusal fallback where the model supports it. One retry on 429/5xx/network errors (honouring `retry-after`, capped at 2 s); typed errors (`*APIError`, `ErrRefusal`, `ErrTruncated`, `ErrEmpty`, `ErrNoAPIKey`).
- **Why:** keeps the module stdlib-only (D1), and writing the client shows the Go idioms judges score (context, `errors.Is`/`errors.AsType`, functional options). Trade-off: no streaming and we track API changes ourselves; the SDK would be the better choice for a bigger integration.
- **Agent's role:** I asked for a small client without the SDK; the agent looked up the current request shape and model id, and tested every failure with `httptest` (no real key needed).
- **Commits:** see `git log --grep="Decision: D7"`
- **Looking back:**

### D8. Every agent feature returns a result plus its source; rules take over on any failure

- **When:** day 1
- **Area:** agent feature, reliability
- **Context:** judges score how the agent behaves when an LLM call fails; the app must also run with no API key.
- **Options considered:** show an error and let the user retry; hide the agent feature when the LLM is down; deterministic fallback for every feature with a visible label.
- **Choice:** four features (draft a profile from a bio, map a project to skills, coach the next step, explain a path change). Each returns its result and a `profile.Note{Source: llm|fallback, Reason}`. Fallbacks: keyword matching + regex for drafts and projects, templates for coaching and change explanations. LLM output is untrusted: JSON is schema-constrained, then every skill and role id is checked; made-up ids are dropped, and an answer with only made-up ids is rejected. A force-fail switch (`LLM_FORCE_FAIL=1` or a UI toggle) drives the failure path in the demo.
- **Why:** the core features never depend on the LLM; the LLM makes them better (levels read from wording, project mapping, personal advice). The UI badge makes the difference visible. Trade-off: the fallback output is plainer, and partially valid LLM answers are kept rather than retried.
- **Agent's role:** my brief set the policy (source + reason, fallback on timeout, HTTP error, bad JSON, invalid ids, missing key, a way to force failure); the agent wrote the prompts, schemas and table-driven tests with a fake `Completer` for each failure.
- **Commits:** see `git log --grep="Decision: D8"`
- **Looking back:**

### D9. A service layer; LLM calls run outside the store lock and their notes are cached

- **When:** day 1
- **Area:** architecture, performance
- **Context:** each change (skill, goal, gap edit, completed step) must replan and may need an LLM note. LLM calls take seconds; page views should not.
- **Options considered:** call the agent from handlers on every page view; call it inside `store.Update`; plan inside the lock, then run the LLM calls afterwards and save their notes in a second `Update`.
- **Choice:** `internal/service` holds the use cases. Mutations plan and save under the lock (with a rule-based explanation as placeholder), then the change explanation and the next-step coaching note run in parallel (`sync.WaitGroup.Go`) and are stored on the profile. Pages only read stored notes.
- **Why:** no lock is held during network calls, pages render instantly, and the LLM is called only when something changed. Trade-off: a mutating request waits for the LLM (bounded by `LLM_TIMEOUT`).
- **Agent's role:** the agent proposed the two-phase update and the parallel calls; covered by service tests with and without a fake LLM.
- **Commits:** see `git log --grep="Decision: D9"`
- **Looking back:**

### D10. UI mechanics: Post/Redirect/Get, stdlib CSRF protection, the AI badge and a failure switch

- **When:** day 1
- **Area:** interface
- **Context:** the demo must show each capability and the LLM fallback in under 3 minutes, without JavaScript.
- **Options considered:** HTMX or a small SPA; plain forms with redirects; a separate "fallback demo" page.
- **Choice:** plain forms, every POST answers `303 See Other` (no double submits); validation errors come back as a message on the same page. Go 1.22 route patterns (`POST /profiles/{id}/path/{skill}/done`). `http.NewCrossOriginProtection` (Go 1.25) rejects cross-site posts. Every generated text shows a badge: "Written by AI" or "Rule-based fallback: <reason>". The header shows the LLM status and a "Simulate LLM failure" button. The path is drawn as a route line with stops. A read-only JSON API (`/api/skills`, `/api/roles`, `/api/profiles/{id}`) mirrors the data.
- **Why:** no JS toolchain and the whole flow is testable with `httptest`; the badge and switch make the agent feature and its failure path visible in the video. Trade-off: full page reloads.
- **Agent's role:** the agent designed the pages and styling and wrote handler tests for every route, including the open-redirect check on the switch.
- **Commits:** see `git log --grep="Decision: D10"`
- **Looking back:**

### D11. Testing: table-driven unit tests, fakes at the interfaces, real store in temp dirs

- **When:** day 1 (rules in AGENTS.md from the first commit)
- **Area:** testing
- **Context:** the code must be trustworthy without a real API key, and the failure paths matter as much as the happy path.
- **Options considered:** a mocking library; integration tests against the real API; table-driven tests with hand-written fakes.
- **Choice:** stdlib `testing` only. Table-driven tests for graph, planner, goals and store; the LLM client against `httptest` servers (429 retry, 5xx, 4xx, refusal, truncation, timeout); the agent with a `CompleterFunc` fake (success, bad JSON, made-up ids, timeout, API error, no key, forced failure); service and handlers end to end on a temp-dir store.
- **Why:** fast (`go test ./...` in about a second), no network, no extra modules, and every fallback branch is exercised. Trade-off: no test proves the real API accepts our request shape; that is checked by hand with a key.
- **Agent's role:** the agent wrote the tests with each package; I asked for every failure mode in the brief to have its own case.
- **Commits:** see `git log --grep="Decision: D11"`
- **Looking back:**

## Anything else

Optional: known limitations, shortcuts you took because of the five-day window, or what you'd build next.
