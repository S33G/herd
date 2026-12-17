<div align="center">

# Herd

**Herd your projects before they scatter.**

A calm, self-hosted, local-first project and planning tool for engineers who juggle too many repos.<br>
It remembers what you started, where it got to and what you finished, so you can pick up where you left off.

[![CI](https://github.com/S33G/herd/actions/workflows/ci.yml/badge.svg)](https://github.com/S33G/herd/actions/workflows/ci.yml)
![Status: pre-release](https://img.shields.io/badge/status-pre--release-orange)
![Telemetry: none](https://img.shields.io/badge/telemetry-none-brightgreen)
![Built with Go](https://img.shields.io/badge/built%20with-Go-00ADD8)
![Licence: TBD](https://img.shields.io/badge/licence-TBD-lightgrey)

![Herd web board with a Today strip, Todo, Doing and Done columns, and a nudge](docs/images/herd-board.png)

*Herd's web board, shown with sample data.*

</div>

> [!IMPORTANT]
> **Herd is pre-release.** Configuration and file formats may still change. See [HERD-PLAN.md](HERD-PLAN.md) for the design.

## Install

**Linux and macOS** (Intel and ARM64):

```bash
curl -fsSL https://raw.githubusercontent.com/S33G/herd/refs/heads/main/scripts/install.sh | sh
```

The [installer](scripts/install.sh) downloads the latest stable release, verifies its SHA-256 checksum, and puts `herd` in `~/.local/bin` without `sudo` or Go. Add `~/.local/bin` to your `PATH` if it isn't there already. Run the same command to upgrade, then restart the daemon.

**Windows:** Download the matching `herd_windows_amd64.zip` or `herd_windows_arm64.zip` from [GitHub Releases](https://github.com/S33G/herd/releases), extract it, and add its folder to your `PATH`. The Releases page also has manual downloads for Linux and macOS, with `checksums.txt` for all platforms.

> [!NOTE]
> The one-line installer needs a published stable release. Until then, use the `herd-packages` artifact from a successful [CI run](https://github.com/S33G/herd/actions/workflows/ci.yml) (GitHub sign-in required), or clone the repo and run `task build` with Go 1.26 and [Task](https://taskfile.dev). The executable is in `bin/`.

## Quick start

Start `herd daemon` in one terminal. In another:

```bash
herd add "Price tracker spike"
herd tui
```

To start the daemon at login, run `herd service install` and follow the instructions it prints. If you built from source and haven't put the binary on your `PATH`, use `./bin/herd` (or `.\bin\herd.exe` on Windows).

Run `herd add` inside a Git repo to link the task to that repo and your current branch (except shared branches such as `main`); use `--here=false` to leave it unlinked. To watch more repos, list them under `git.repos` in [configuration](#configuration).

Run `herd` with no arguments to list commands, `herd resume` to pick up the task on the current branch, or `herd recap` to export your week as Markdown.

## Why Herd?

Switching between projects is slow, and every switch leaks a bit of work or focus.

A meeting lands, a bug report arrives, you switch branches, and what you were doing quietly wanders off. Your work ends up spread across terminals, editor tabs, stashes, worktrees, notes apps and maybe a few AI chat histories. There's no single place that remembers what you started, where it got to, and what you finished, so you rebuild that picture again. And again.

Herd is that place. It watches your repos, keeps your own tasks and notes next to them, and gently tells you when something's wandered off.

I built Herd because I have suspected ADHD and kept opening repos and thinking *"what was I doing here?"*. It turns out that's not an ADHD thing. It's an everyone thing.

**Herd works the same whether or not you use AI tools.**

## Privacy, in one breath 🔒

Zero telemetry. No accounts. Never phones home. Herd runs on your machine, and your data stays on your machines.

## Features

### Your work, on one calm screen

- **Todo, Doing, Done.** A simple board that moves itself. Commit or push on a task's branch and it moves to Doing; merge that branch into main and it moves to Done. Items in Doing that go quiet move back to Todo, with a breadcrumb of where you got to (branch, last commit, uncommitted files) and a one-key undo. Parked tasks come back on the day you picked. Doing never fills up with yesterday's good intentions.
- **Your own tasks and notes.** Written by you, first-class, and never overwritten by automation. Notes can hang off a folder, a file, a repo or a task, or just float free.
- **A clear state for everything.** Captured, Planned, Moving, Needs you, Going cold, Parked, Done, Dropped. Parking and dropping count as wins. Nothing is ever "overdue".
- **A Today strip.** At most three things. The rest stays out of sight until you ask.
- **Spaces.** Tag things to Work, Personal or different orgs, and see one area at a time.

### Remembers so you don't have to

- **Auto-recorded tasks.** Started a branch or pushed a fix without writing a task? With auto-recording on, Herd can record one for you to keep, edit or dismiss. Local branch changes in watched repos are picked up without waiting for a rescan; no Git hooks required.
- **Pick up where you left off.** One tap shows your breadcrumb, branch, last commits, uncommitted changes and last note.
- **Loose ends.** Forgotten worktrees, old stashes and unpushed commits get flagged. Never touched, never pruned, never deleted.
- **Gentle nudges.** One at a time, snoozable, questions not alarms ("keep going, park it, or let it go?"), plus a three-line daily digest at a time you pick.
- **Friday recap.** A calm look back at your week by project, day or AI tool, leading with wins. Export it as Markdown for standup.

### Fits how you already work

- **Plain text in a `.herd` folder.** Plans, notes and repo config as Markdown with YAML front matter. Read it, diff it, commit it to share, or gitignore it to keep it personal. Your call, per repo.
- **Terminal first.** A keyboard-driven Go TUI, plus an optional web UI with live updates for phone and desktop. Both use the same keys.
- **Single node by default.** One daemon on one machine does everything. No cluster required, no cluster implied.
- **Optional mesh.** Sync between your own machines over transport you already trust: WireGuard, Tailscale, or mTLS. Herd doesn't roll its own crypto. The mesh spots when the same repo has quietly diverged between your laptop and that box you SSH into.
- **Plugins.** Four versioned contracts, out-of-process Go binaries, and the core uses the same API as everyone else.

### Optional modules, all off by default

File-save detection · time-boxing · quick-capture inbox · multi-repo auto-discovery · worktree and stash tracking · Send to tool plan hand-off (to your editor, clipboard, a file or another tool) · code churn with optional AI token spend (tokens per AI tool, rolled into one number) · Prometheus exporter

## Concepts in 30 seconds

| Term | What it is |
| --- | --- |
| **Space** | An area of life or work, such as Work or Personal |
| **Project** | A named group of repos and tasks |
| **Task** | A unit of work with one state, on the board |
| **Plan** | A task with a written plan attached. Most tasks don't need one |
| **Note** | Free text, attached to something or floating free |
| **Capture** | A note with no parent, made with one keystroke |
| **Loose end** | Work Herd found that isn't linked to a task, such as an old stash |
| **Nudge** | One gentle question about one thing |

## The web UI

Switch it on with `web.enabled: true` and open <http://127.0.0.1:7070>. It's one small page built into the binary: no build step, nothing loaded from elsewhere, and a strict content security policy. It follows the daemon's live feed, so changes from the TUI, the CLI or your commits show up straight away.

It's built for the keyboard and works with a screen reader:

| Key | What it does |
| --- | --- |
| <kbd>⌘K</kbd> or <kbd>/</kbd> | Search tasks and notes, or run any command (type `>` for commands only) |
| <kbd>h</kbd> <kbd>j</kbd> <kbd>k</kbd> <kbd>l</kbd> or arrows | Move between cards and columns |
| <kbd>Enter</kbd> | Open a task: breadcrumb, recent commits, uncommitted files, notes |
| <kbd>></kbd> <kbd><</kbd> | Move a task right or left |
| <kbd>!</kbd> <kbd>z</kbd> <kbd>D</kbd> <kbd>t</kbd> <kbd>u</kbd> | Needs you, park (with a return date), let go, pin to Today, undo Herd's last move |
| <kbd>a</kbd> <kbd>c</kbd> | Add a task, capture a note |
| <kbd>1</kbd>–<kbd>6</kbd> <kbd>,</kbd> | Board, Plans, Notes, Loose ends, Noticed, Recap, Settings |
| <kbd>?</kbd> | Every key |

You can also drag cards between columns, and on a phone swipe between them. The **Plans** view groups open tasks with a written plan by project. With hand-off enabled, copy a plan as Markdown or use `herd send <task> clipboard` from the command line.

## Configuration

Machine defaults live in `~/.herd/config.yaml`. Each repo can override them in `.herd/config.yaml`.

```yaml
# Example only. Field names are still subject to change.
scan:
  paths: [~/code, ~/work]
  ignore: [node_modules, vendor, build]

git:
  repos: [~/code/herd]   # watched even with discovery off
  fetch: false           # Herd never fetches unless you say so
  loose_ends:            # with worktrees_and_stashes on
    worktree_after: 14d
    stash_after: 30d
    unpushed_after: 2d

board:
  doing_timeout: 3d

file_save:               # with modules.file_save on
  paths: [~/notes]       # watched as well as your repos
  debounce: 500ms

spaces:
  work: [~/work]
  personal: [~/code/personal]

nudges:
  digest_time: "09:00"
  quiet_hours: "18:00-08:30"
  space_quiet_hours:
    work: weekends       # no work nudges at the weekend

modules:
  auto_record: true
  handoff: true          # Send to tool: clipboard, editor, file or a plugin
  mcp: true              # let tools report plans in through `herd mcp`
  churn: false           # lines added and removed this week, on the board
  token_spend: false     # adds AI token spend per tool to that strip
  file_save: false
  worktrees_and_stashes: true
  local_llm: false

handoff:
  dir: ~/handoff         # where `herd send <task> file` writes

sources:                 # AI tools Herd reads; metadata, plans and tokens only
  claude_code: {enabled: true}
  codex: {enabled: true}
  cursor: {enabled: false, dir: ""}   # dir defaults to the tool's own folder
  github: {enabled: false}             # reviews waiting on you; token in $GITHUB_TOKEN
  gitlab: {enabled: false, url: https://gitlab.example.com, token_env: GITLAB_TOKEN, interval: 5m}

web:
  enabled: false         # the web UI, on http://127.0.0.1:7070
  hosts: []              # other names you reach it by, e.g. a tailnet name

mesh:
  enabled: false
  name: laptop           # this machine's name in the mesh
  listen: 100.64.0.2:7071
  transport: mtls        # or plain, only over WireGuard or Tailscale
  peers:
    - {name: devbox, addr: 100.64.0.3:7071}
  interval: 30s
```

## Plans from your other tools

With `modules.mcp: true`, any tool that speaks MCP can hand its plans to Herd. The tool starts `herd mcp` itself and talks to it over standard input and output, so nothing listens on a port. Herd offers two tools, `report_plan` and `add_note`. What they report shows up as tasks and notes written by that tool. Herd never changes anything you wrote. If you edit a tool's plan, its next update is saved as a note under the plan instead.

```bash
claude mcp add herd -- herd mcp
```

For Codex, add it to `~/.codex/config.toml`:

```toml
[mcp_servers.herd]
command = "herd"
args = ["mcp", "--tool", "codex"]
```

Herd can also notice plans by itself. Switch on a tool under `sources:` and Herd reads the files that tool already writes: Claude Code's project logs, Codex's session files and Cursor's chat database, opened read-only. It keeps plan text, token counts and which repo and branch you were in, never the conversation. Plans it sees show up on the Noticed card, like other auto-recorded tasks.

Switch on `github` or `gitlab` and pull requests and merge requests waiting on your review show up as Needs you. Herd only reads, with a token you put in an environment variable (`GITHUB_TOKEN` or `GITLAB_TOKEN` unless you name another). A read-only token is enough. When the review stops waiting, its task moves to Done.

## Single node, optional mesh

Herd is one daemon on one machine. That's the whole install. Nothing listens on your network unless you turn on the web UI, the metrics exporter or the mesh.

If you work across machines, switch on the mesh and list your peers. Herd syncs your tasks, notes and nudge state between them over WireGuard, Tailscale or mTLS, and warns you when the same repo has drifted apart. It never changes a repo to fix it.

Without a tailnet, give the mesh its own certificates. On the first machine:

```bash
herd mesh init laptop
```

```bash
herd mesh invite devbox ./devbox-invite
```

Copy that folder to the new machine however you like, then on it:

```bash
herd mesh join ./devbox-invite
```

The invite holds the new machine's certificate and key, never the CA's key. To renew a certificate, invite the machine again. On WireGuard or Tailscale, set `transport: plain` and skip the certificates. `herd mesh` shows who is reachable.

Only `~/.herd/items` syncs, with nudge state and repo reports. Repo `.herd` folders travel with Git, and config stays on each machine. When the same body was edited on two machines, Herd keeps the later one and holds the other aside. Settle it with `herd mesh conflicts` and `herd mesh resolve`, the conflict card in the web UI, or `m` in the TUI.

Turn on `modules.divergence` or `modules.duplicate_repos` and every machine reports its repos' branch heads and unpushed commits. `herd drift`, the web UI's Across machines card, the TUI and the Friday recap then show repos cloned on more than one machine, and which copy is ahead:

```text
herd-core: laptop ahead by 2 commits (2 unpushed) on main, devbox behind
```

### Run on a home-lab box

To run Herd in a container, build the image from this repo. GitHub Releases publishes binary archives, not container images.

```yaml
services:
  herd:
    build: .
    restart: unless-stopped
    volumes:
      - ./herd-home:/home/herd/.herd
      - ~/code:/code:ro
```

## Why not Jira, Linear, Taskwarrior or Obsidian?

They're all great at what they do. Jira and Linear are built for teams coordinating work; Herd is just for you. Taskwarrior and Obsidian are wonderful if you keep them up to date by hand; Herd watches your repos so the picture stays current even on the days you don't. Plenty of people will use Herd alongside one of them.

## What Herd is not

- **Not a team tracker.** No assignees, sprints or workflows for other people.
- **Not a cloud service.** No accounts, no hosted version.
- **Not an AI agent.** It watches and remembers. It never writes code or acts for you.
- **Not surveillance.** No keystroke logging, no screen capture, no productivity scores.
- **Not allowed to touch your work.** Herd never edits, commits, fetches, prunes or deletes anything in your repos.

## Plugins

Plugins are Go binaries dropped into `~/.herd/plugins/` and enabled in config. Each runs as its own process over a small local RPC, because Go's built-in plugin package doesn't work on Windows. A crashing plugin can't take Herd down.

| Contract | What it covers |
| --- | --- |
| **Source** | Anything that feeds context in: Git, file saves, Git hosts, AI tools |
| **Sink** | Anything that acts on what Herd knows: nudges, hand-off, the Prometheus exporter |
| **Storage** | Where tasks, plans and notes live |
| **Transport** | How daemons reach each other when the mesh is on |

Each contract is versioned, and plugins negotiate capabilities on start-up. Interface names and methods are proposals until v1.

### Prometheus exporter

`herd-prometheus` ships with Herd as a Sink plugin. Pin it, switch metrics on, and Prometheus can scrape `http://127.0.0.1:9477/metrics`: items by state, loose ends, nudge answers, and, with those modules on, lines added and removed and token spend and session activity per AI tool.

Extract `herd-prometheus` from the same release archive as `herd`, or build it with `task build:plugins`. Copy it into `~/.herd/plugins/` before pinning it.

```bash
herd plugins describe herd-prometheus
```

```yaml
metrics:
  enabled: true
  addr: 127.0.0.1:9477
plugins:
  enabled:
    herd-prometheus: sha256:…   # the checksum `herd plugins describe` printed
```

## Roadmap

| Milestone | What it brings |
| --- | --- |
| **M0 Foundations** | Plugin contracts, the item format, the daemon, tests and tooling |
| **M1 One machine, by hand** | Board, tasks, notes, spaces, Git awareness, the TUI |
| **M2 Remembers for you** | Auto-recorded tasks, nudges, resume, loose ends, Friday recap |
| **M3 Reaches out** | Web UI, hand-off, MCP and AI tool connectors, metrics |
| **M4 Mesh** | Sync, divergence and duplicate repo detection across your machines |

Details and stories are in [HERD-PLAN.md](HERD-PLAN.md).

## Contributing

You're very welcome here, whether you're fixing a typo or writing a plugin. Herd is built test-first: every change starts with a failing test.

You need Go 1.26 and [Task](https://taskfile.dev). Docker is only for the mesh tests.

```bash
task setup
```

```bash
task check
```

```bash
task test:e2e
```

`task check` runs lint and the unit tests; `task test:e2e` spins up a three-node test mesh in Docker over mTLS, and `task test:e2e:wireguard` runs the same tests over WireGuard. Run `task --list` to see everything. Coding agents should start with [AGENTS.md](AGENTS.md). Humans might enjoy [CONTRIBUTING.md](CONTRIBUTING.md).

## FAQ

**Do I need AI tools to use Herd?**
No. Everything works without them. AI tool connectors and the local LLM are optional extras.

**Does Herd send my data anywhere?**
No. Zero telemetry, no accounts. Data only leaves your machine if you turn on the mesh (to your own machines) or a connector you set up yourself, such as your own Git host.

**Will Herd change my repos?**
No. It only reads. The one place it writes is a repo's `.herd` folder, and only when you save a task or note there.

**Do I have to run a cluster?**
No. One daemon on one machine is the whole thing. The mesh is opt-in.

## Licence

Licence: TBD.

<div align="center">

Made for anyone who has ever opened a repo and wondered what they were doing there. 🐑

</div>
