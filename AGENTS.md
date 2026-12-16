# AGENTS.md

Instructions for coding agents (and humans who like a short version) working on Herd.
This is the source of truth; `CLAUDE.md` just points here.

## What this is

Herd is a local-first project and planning tool, written in Go. The design is in
[HERD-PLAN.md](HERD-PLAN.md). Most of it is built; the Decisions table records where the
code and the plan part ways. Don't build features the plan doesn't describe, and treat names
marked "proposal" as changeable.

## Commands

Everything goes through Task. Don't invent other ways to build or test.

| Command | When |
| --- | --- |
| `task test:unit` | After every change. Fast, offline, no Docker |
| `task check` | Before you say you're done. Lint plus unit tests |
| `task fmt` | To fix formatting |
| `task build` | Builds `bin/herd` |
| `task run -- <args>` | Runs herd with a throwaway, seeded home in `.dev/` |
| `task dev` | Runs the daemon in the foreground on that home |
| `task tui` | Opens the terminal UI on that home (with `task dev` running) |
| `task test:golden` | When you changed how the TUI draws. `UPDATE=1` rewrites the files; check the diff |
| `task test:browser` | When you changed the web UI. Needs Chrome; `SHOTS=dir` saves screenshots to look at |
| `task test:integration` | When you touched Git or file-system code |
| `task test:e2e` | When you touched the mesh. Needs Docker. `task test:e2e:wireguard` runs it over WireGuard |
| `task --list` | Everything else |

Tools are pinned: golangci-lint lives in `tools/go.mod` and runs with
`go tool -modfile=tools/go.mod golangci-lint`. `GOTOOLCHAIN=local` is set by the Taskfile.

## Definition of done

1. A test that fails without your change, written first.
2. The code that makes it pass.
3. `task check` passes.
4. Exported identifiers have doc comments.
5. If you changed behaviour the plan describes, say so in your summary.

## Rules

- **TDD.** Write the failing test first. A change with no test that would catch it breaking
  isn't done.
- **Never call `time.Now` or `time.Sleep`.** Take a `clock.Clock` from `internal/clock`; tests
  use `clock.NewFake` and `Advance`. The linter enforces this.
- **Herd never changes the user's work.** No code may write to, commit in, fetch, prune or
  delete anything in a watched repo, except files under a repo's `.herd/` folder.
- **No telemetry, no network calls** unless a feature the user switched on needs one.
- **Real Git in integration tests**, never a mocked Git. Build repos in `t.TempDir()`.
  Integration tests carry the build tag `integration`; end-to-end tests carry `e2e`.
- **Plugin contracts are versioned.** Changing a contract's methods needs a version bump.
- **British spelling** in docs, comments and user-facing text (colour, licence).
- Keep packages small, with a package doc comment saying what the package is for.

## Layout

| Path | What's there |
| --- | --- |
| `cmd/herd/` | The single `herd` binary |
| `cmd/herd-prometheus/` | The Prometheus exporter plugin that ships with Herd |
| `internal/clock/` | The only place time is read. `Real` and `Fake` |
| `internal/lifecycle/` | The eight task states, allowed transitions, board columns |
| `internal/board/` | Board columns, the Today strip and how notes are grouped |
| `internal/item/` | The shared item format: parse, write, validate, file names |
| `internal/contract/` | Versioned plugin contracts, with `contracttest` kits and in-memory `fake`s |
| `internal/config/` | Machine config (`~/.herd/config.yaml`) and per-repo `.herd/config.yaml` |
| `internal/store/fsstore/` | Items as Markdown files in a folder |
| `internal/store/feed/` | A store's change feed: never blocks writers; a watcher that falls behind is told to resync |
| `internal/store/multi/` | One store over `~/.herd/items` and watched repos' `.herd/plans` and `.herd/notes` |
| `internal/index/` | SQLite full-text index; a cache rebuilt from the files |
| `internal/state/` | SQLite state that isn't in item files: activity, sweeps, loose ends, nudges, time boxes, work and move logs |
| `internal/git/` | Reads repos with read-only git commands only; never fetches or writes |
| `internal/gitwatch/` | Polls watched repos and turns changes into commit, branch and push events |
| `internal/discover/` | Finds repos under scan paths for the discovery module |
| `internal/leftover/` | Finds stale worktrees, old stashes and unpushed work in a snapshot; read-only |
| `internal/autorecord/` | Decides when unrecorded work becomes a task and what it is called; pure |
| `internal/churn/` | The week's tracking strip: lines from commits, token spend per tool, commits credited to tools; pure |
| `internal/graph/` | The plan graph: one node per open task with its work folded in, its creator and who else worked on it; pure |
| `internal/recap/` | Builds the Friday recap from the work and move logs, and writes it as Markdown; pure |
| `internal/nudge/` | Picks the one nudge to ask and writes the daily digest; pure |
| `internal/daytime/` | Times of day and quiet hours, shared by config and nudges |
| `internal/display/` | Shared project-path shortening, left-truncation and grouping for CLI and TUI |
| `internal/filesave/` | Turns settled file writes into save events through fsnotify; never reads contents |
| `internal/aisource/` | Reads Claude Code, Codex and Cursor files for plans, sessions and tokens; never transcripts |
| `internal/hostsource/` | Asks GitHub and GitLab which reviews wait on you; read-only, token from the environment |
| `internal/metrics/` | The Prometheus exporter: the snapshot, its text format, and the Sink behind `cmd/herd-prometheus` |
| `internal/mcp/` | The small MCP server behind `herd mcp`: report_plan and add_note over stdio |
| `internal/handoff/` | Send to tool: the file target, and which clipboard tool and editor to run |
| `internal/linker/` | Links an event to a task by the rules in "Linking work to items" |
| `internal/core/` | Add, find, move, edit and search items; sweeps; records work and loose ends; change events |
| `internal/tui/` | The Bubble Tea terminal UI, a client of the API; golden files in `testdata/` |
| `internal/web/` | The optional web UI: embedded ES modules over the API (`app.js` views and keymap, `dom.js` keyed redraw, `lib.js` pure helpers with node tests in `jstest/`), with a host and same-origin guard. No build step; keep it CSP-clean (no inline scripts or styles) |
| `internal/api/` | Local JSON API on `$HERD_HOME/herd.sock`, plus its client |
| `internal/transport/` | Mesh transport: plain TCP for a tailnet, or mTLS with a small private CA |
| `internal/mesh/` | Mesh sync: hybrid logical clocks, the merge rules, and the pull-based engine |
| `internal/drift/` | Matches repos across machines by remote and finds which copy is ahead; pure |
| `internal/daemon/` | Wires store, index, core and API into the running daemon |
| `internal/plugin/` | Plugin discovery, checksum pins, and JSON-RPC over stdio (`Serve`, `Load`) |
| `internal/service/` | launchd, systemd and Task Scheduler files for `herd service` |
| `examples/` | Small programs to copy, starting with a plugin |
| `test/browser/` | Drives the web UI in headless Chrome against a real daemon; its own module so chromedp stays out of `go.mod` |
| `test/e2e/` | End-to-end tests run against the Docker mesh (build tag `e2e`) |
| `test/mesh/` | Docker Compose test mesh |
| `tools/` | Separate module pinning dev tools |
| `.githooks/` | Pre-commit and pre-push hooks, enabled by `task setup` |

## Don't edit by hand

- `go.sum`, `tools/go.sum`: use `go get` / `go mod tidy`.
- Anything under `testdata/fuzz/` that the fuzzer created, unless you mean to keep a regression case.
