---
description: "Workspace-level instructions for GitHub Copilot on the stackd project."
---

# stackd — Copilot Workspace Instructions

## What is stackd?

**stackd** is a GitOps daemon for Docker Compose stacks. It watches Git repositories
for changes and automatically applies `docker compose up -d`, with optional Infisical
secrets injection and a built-in web dashboard for monitoring stack status, container
health, and real-time logs. Target audience: home lab operators and small DevOps teams.

## Tech Stack

| Layer | Technology |
|---|---|
| Backend | Go 1.25, single binary |
| Module | `stackd` (go.mod) |
| Frontend | Preact + Vite (embedded in binary via `embed.FS`) |
| Database | SQLite (default) or PostgreSQL, migrations in `internal/db/migrations/` |
| Secrets | Infisical CLI (optional, per-stack or global) |
| Container runtime | Docker API (`github.com/moby/moby/client`) |
| CI/CD | GitHub Actions → GHCR image (`ghcr.io/<owner>/stackd`) |
| Runtime image | Alpine Linux (multi-stage Dockerfile) |

## Repository Layout

```
stackd/
├── main.go                    # Startup, sync loop, compose/Infisical commands
├── internal/
│   ├── compose/               # Compose filename candidates
│   ├── crypto/                # Encryption of stored secrets
│   ├── db/                    # Repos, SSH keys, settings + migrations
│   ├── docker/                # Docker API wrapper (inspect, logs, exec)
│   ├── execpg/                # Subprocesses killed as a whole process group
│   ├── git/                   # Clone, fetch, reset and input validation
│   ├── metrics/               # Prometheus exposition
│   ├── server/                # Dashboard, REST API, SSE, WebSocket shell
│   ├── state/                 # Thread-safe in-memory state + activity bus
│   └── ui/                    # Preact frontend (built → embedded in binary)
│       └── src/components/    # AppDetail, LoginGate, RepoCardsView, Settings
├── docs/                      # User documentation
├── dockerfile                 # 3-stage: node → go → alpine
└── .github/
    ├── copilot-instructions.md  ← you are here
    ├── agents/                  # Delivery agents (private submodule)
    └── workflows/               # ci.yml, docker-publish.yml
```

## Coding Conventions

- **Go:** Standard library preferred; minimal new dependencies. All new packages go under `internal/`.
- **Error handling:** Always wrap errors with context (`fmt.Errorf("syncRepo %s: %w", name, err)`). Never swallow errors silently.
- **Logging:** New code must use `log/slog` (structured, JSON-outputting). Do NOT use `log.Printf`.
- **Context:** All long-running operations must accept and respect a `context.Context` with a timeout. Never use `context.Background()` without a deadline in goroutines.
- **Concurrency:** All shared state goes through `internal/state.Store`. No direct mutation of shared variables outside the store.
- **Testing:** All new Go code must have corresponding `_test.go` files. Use table-driven tests. Use `t.Cleanup` to tear down resources.
- **Frontend:** Keep Preact components small and focused. CSS modules per component. No external UI libraries.
- **Comments:** Only comment non-obvious logic. Self-documenting names are preferred.

## Pre-Push & Pre-Completion Code Review

**MANDATORY for every agent (Claude, Copilot CLI, Codex, Cursor, etc.) — no exceptions, including bugfixes, doc updates, dependency bumps, and "trivial" changes.**

- Before declaring a task complete **and** before any `git push`, run a code review using your client's review skill:
  - Copilot CLI: `/copilot:review`
  - Codex CLI: `/codex:review`
  - Any equivalent automated reviewer the client provides.
- Address every finding from the review, or explicitly justify in writing why a finding is not actionable, before pushing or marking the task done.
- If the review is skipped or fails, the push / task-complete state is **not** allowed; fix the issues locally and re-run the review until clean.

## Issue Tracking — Beads

This project uses **bd (beads)** for issue tracking. Run `bd prime` for full workflow context.

```bash
bd ready              # Find available work
bd show <id>          # View issue details
bd update <id> --claim  # Claim work atomically
bd close <id>         # Complete work
bd dolt push          # Push beads data to remote
```

Rules:
- Use `bd` for all task tracking. Do not maintain TODO lists in markdown.
- Use `bd remember` for persistent knowledge — do not create `MEMORY.md` files.
- Session-close workflow (file follow-ups → quality gates → `git pull --rebase` → `bd dolt push` → `git push` → verify "up to date with origin") is mandatory; see `CLAUDE.md` / `AGENTS.md` for the full checklist.

## Key Data Flow

```
main()
  └─ Open DB, derive crypto key, create <CLONE_DIR>/.ssh
  └─ New Store / New Docker client
  └─ syncRepoFromDB() for each enabled repo   # Startup: clone/fetch and apply all stacks
  └─ Start HTTP server (goroutine)
  └─ Main loop (ticker + syncTrigger channel):
       └─ syncRepoFromDB()                    # fetch + reset → compare SHA → runStacksSync
            └─ applyStack()                   # docker compose up -d (or infisical run …)
       └─ refreshContainers()                 # Update container state in Store
```

## Configuration

Repositories, SSH keys and Infisical credentials are stored in the database and managed in the Settings UI. Environment variables only cover runtime behaviour; see `docs/configuration.md`.

## Delivery Agents

See `.github/agents/` for specialized agents covering each delivery area:

| Agent file | Responsibility |
|---|---|
| `delivery-lead.agent.md` | Orchestrates full delivery; knows all agents and their order |
| `code-quality.agent.md` | Fix `goto`, hardcoded branch/remote, OTel cleanup, context timeouts |
| `resilience.agent.md` | SIGTERM graceful shutdown, retry+backoff, Docker client reconnection |
| `security.agent.md` | Dashboard token auth, API rate limiting, secrets masking in logs |
| `observability.agent.md` | `slog` structured logging, Prometheus `/metrics`, `/healthz` + `/readyz` |
| `testing.agent.md` | Unit tests for state, docker, server; integration test for sync loop |
| `config-refactor.agent.md` | Configurable branch/remote per repo; optional YAML config file |
| `ui-improvements.agent.md` | Fix stacks-vs-containers UX, add commit history, multi-log select |

## Design Context

> Maintained by `.impeccable.md` — updated via `/teach-impeccable`. Used by all UI work and Impeccable skills.

### Users
**Homelabbers and DevOps engineers** managing self-hosted Docker Compose stacks. They open stackd with intent: checking if a deploy succeeded, diagnosing why a stack is unhealthy, triggering a manual sync. Technical, busy, impatient. Primary job: "Is everything up? What broke? Fix it fast."

### Brand Personality
**Sharp. Technical. Confident.**
Emotional goal: **In control** — powerful and informed, like an operator with a clear readout.
Reference: **ArgoCD** (stackd is ArgoCD for Docker Compose) + **GitHub** (palette discipline, typographic precision).
Anti-references: Bootstrap boilerplate, consumer SaaS, pastel dashboards, Notion-template UIs.

### Aesthetic Direction
- Dark only. Base `#0d1117`. No light mode.
- Accent: electric indigo `#6c63ff` — reserved for actions/brand, never health states.
- Typography: `DM Sans` for labels; `JetBrains Mono` for data, logs, SHAs, ports, paths. `Inter` is banned.
- Zero decoration — no gradients on chrome, no shadows on cards, 1px solid borders only, max 6px radius.
- Status colours (`#3fb950` / `#f85149` / `#d29922` / `#58a6ff`) are sacred — never reuse for anything else.
- Motion: sync spin + detail fade-in only. Always respect `prefers-reduced-motion`.

### Design Principles
1. **Density over decoration** — every pixel carries information or structure. White space = separation, not aesthetics.
2. **Status first** — health state visible without reading text. Colour + shape, never colour alone.
3. **Hierarchy is the UX** — Repo → Stack → Container must be obvious at every level.
4. **Actions are secondary** — observation dashboard first; Sync/Apply/Stop visually subordinate to status.
5. **Technical values deserve technical treatment** — monospace, muted, exact. Never truncate without tooltip.
6. **No modal anxiety** — destructive actions need confirmation, nothing else should. Prefer inline state changes.
7. **Fail loudly, recover gracefully** — errors shown immediately with a clear next action. Never silent failures.
