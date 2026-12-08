# AGENTS.md

Instructions for coding agents (and humans) working in this repository.

## What this is

`skillpath-go` is a learning-path service written in Go. It stores a skill
profile, finds the gap to a goal using the skill graph in `skills.json`,
orders the missing skills into a learning path, tracks progress, and uses an
LLM (Anthropic Claude) to draft profiles and write coaching notes, with a
rule-based fallback whenever the LLM is unavailable.

## Layout

```
cmd/skillpath/      main: config from env/flags, wiring, graceful shutdown
internal/graph/     skill graph: lookup, ancestors (parent = prerequisite), keyword match
internal/goal/      goal kinds (role, stack, project) and the embedded role catalog
internal/planner/   levels, gap analysis, path ordering, completion, replan diff (pure, no I/O)
internal/profile/   the stored profile: skills, experience, goal, path, notes
internal/store/     Store interface + JSON-file implementation
internal/llm/       minimal Anthropic Messages API client over net/http
internal/agent/     LLM features with deterministic fallbacks
internal/service/   use cases that tie store, planner and agent together
internal/web/       server-rendered UI (html/template, embedded static files)
```

Dependencies point downwards: `web -> service -> agent -> llm`, and everything
may use `graph`, `planner`, `goal`, `profile`. `planner` and `graph` never do
I/O.

## Conventions

- Go 1.22+ features are fine (we build with Go 1.27): `net/http` routing
  patterns, `log/slog`, `slices`, `maps`, range-over-int.
- Standard library first. Adding a third-party module needs a decision entry
  in `.worklog/README.md`.
- Code must be `gofmt`-clean and pass `go vet ./...`.
- Small packages under `internal/`. Define interfaces where they are consumed
  (e.g. `agent.Completer`), keep them small, return concrete types.
- Errors: wrap with `fmt.Errorf("doing x: %w", err)`, compare with
  `errors.Is` / `errors.As`, use sentinel errors (`store.ErrNotFound`) and
  typed errors (`*llm.APIError`) rather than string matching.
- Pass `context.Context` as the first argument to anything that does I/O.
- Log with `log/slog`. Never log secrets or full prompts.
- Tests are table-driven where there is more than one case, use `t.Run`,
  `t.TempDir()`, `httptest`, and fakes instead of mocks frameworks.

## Commands

```sh
gofmt -l .            # must print nothing
go vet ./...
go test ./...
go run ./cmd/skillpath   # http://localhost:8080
```

Run all three checks before every commit.

## LLM failure policy

- The app must work fully without `ANTHROPIC_API_KEY`.
- Every agent function returns its result together with a `profile.Note`
  source (`llm` or `fallback`) and, for fallbacks, a human-readable reason.
- Any LLM problem (missing key, timeout, HTTP error, refusal, invalid JSON,
  unknown skill ids) falls back to deterministic rules. Never surface a raw
  error page because the LLM failed.
- LLM output is untrusted: every skill id and role id is validated against
  the graph and the catalog; unknown ids are dropped.
- `LLM_FORCE_FAIL=1` (or the toggle in the UI header) forces the failure path
  for demos and tests.

## Commits and the decision log

- Small commits. Each commit that carries out a decision ends with a trailer
  line `Decision: Dn` (one line per decision).
- Log a decision in `.worklog/README.md` in the same commit as its first code,
  or earlier. Keep that file under 200 lines.
- No AI attribution trailers in commits.
- Never commit secrets, `.env` files or `data/` (runtime store).
- Never rewrite history (no squash, rebase or force-push).
