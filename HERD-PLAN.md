# Herd: concept sketch

Herd your projects before they scatter. A personal open-source idea: a calm, self-hosted project and planning tool that lets you switch between projects faster and stop losing work or focus. It keeps track of everything you started, helps you pick up where you left off, and shows what you actually got done. You create tasks and notes yourself, and Herd quietly records the ones you forgot to write down. It works the same whether or not you use AI tools. It's local-first, has zero telemetry, and runs fully on one machine, with an optional mesh to sync between your own machines. It began as a sketch for discussion; most of it is now built, and each story's last column says where it stands.

> **This revision (14 Dec 2026):** adds goals and non-goals, principles, a glossary, one shared item format, rules for linking work to items, where state lives, a build order, an engineering section (TDD, linting, Taskfile, dev setup for humans and agents, a Docker mesh test harness), and recommendations on most open questions. It also fixes several contradictions in the earlier draft. See the changelog at the end for the full list. Items marked _Proposal_ are suggestions, not decisions.

## The problem

Switching between projects is slow, and every switch leaks a bit of work or focus. Herd is about making that switch fast and leaking nothing.

Engineers juggle many repos, branches, half-finished ideas and interruptions. A meeting lands, a bug report arrives, you switch branches, and what you were doing drops out of your head. Work ends up scattered across terminals, editor tabs, stashes, worktrees, notes apps and, for some people, AI tool histories. There's no single place that remembers what you started, where it got to, and what you finished, so you lose time rebuilding that picture again and again.

> **Origin story:** Herd was sketched by someone with suspected ADHD who kept opening repos and asking "what was I doing here?". It's built for everyone who has ever had that thought, which, let's be honest, is everyone.

## Goals and non-goals

_New in this revision. Proposal._

**Goals for v1**, written as tests a real week should pass:

| Goal | How we'd know |
| --- | --- |
| Switching back is fast | Open Herd after a week away from a repo and see what you were doing, where it got to and the next step, without opening the repo |
| Nothing leaks | Every branch, worktree, stash and unpushed commit in your watched folders is either linked to an item or shown as a loose end |
| No logging by hand | The Friday recap fills itself from Git and your items, with nothing typed for it |
| Calm | Never more than one nudge on screen, and nothing ever shows as overdue or failed |
| Works without AI | Every core feature works with no AI tool and no local LLM installed |

**Non-goals**, things Herd is deliberately not:

- **Not a team tracker.** No assignees, sprints, permissions or workflows for other people. Jira and Linear do that well.
- **Not a cloud service.** No accounts, no hosted version, no telemetry.
- **Not an AI agent.** It watches and remembers. It never writes code or acts in your tools for you.
- **Not surveillance.** No keystroke logging, screen capture, app tracking or productivity scores. Lines of code are shown as context, never as a score, streak or goal.
- **Never changes your work.** Herd never edits, commits, fetches, prunes or deletes anything in your repos or tools.

## Principles

_New in this revision. These pull together rules that were scattered through the draft._

1. **Human first.** Human-written tasks, notes and plans are first-class. Automation only fills gaps and never overwrites what you wrote.
2. **Local-first, zero telemetry.** No accounts, never phones home. Data leaves your machine only when you turn on the mesh (to your own machines) or a connector you configured (for example your own Git host).
3. **Read-only by default.** Connectors only read. Git is read with optional locks turned off (`GIT_OPTIONAL_LOCKS=0`) so Herd never contends with your own `git` commands, and Herd never runs `git fetch` unless you switch that on. The only outbound action is hand-off, and you trigger it.
4. **Herd only writes where you told it to.** It writes into a repo's `.herd` folder only for items you created or kept there. Auto-recorded items and machine state live in `~/.herd` until you keep them, so your `git status` stays clean.
5. **Metadata, not content.** File-save detection never reads files. AI tool connectors keep titles, timestamps, plan text and token counts, never full transcripts.
6. **Calm by design.** One nudge at a time, no red alarms, parking and dropping count as wins.
7. **Works the same without AI.** AI tool connectors and the local LLM are optional extras.

## Concepts in 30 seconds

_New in this revision. Proposal. The draft used "plan" and "task" without saying how they relate._

| Term | What it is |
| --- | --- |
| Space | A label for an area of life or work, such as Work, Personal or Org A. Everything can belong to one or more spaces. |
| Project | A named group of repos and items, for example Gantry. Usually one repo, sometimes several. |
| Repo | A Git repository Herd watches, found by auto-discovery or added by hand. |
| Item | Anything Herd tracks in a file: a **task** or a **note**. |
| Task | A unit of work. It has a lifecycle state and sits on the board. |
| Plan | A task with a written plan attached (a Markdown body, a checklist, or a link to a plan written in another tool). Most tasks never need one. |
| Note | Free text, optionally attached to a directory, file, repo or task. No lifecycle. |
| Capture | A note with no parent, made with one keystroke. The quick-capture inbox is just the list of these. |
| Loose end | Something Herd found that isn't linked to a task: a forgotten worktree, an old stash, unpushed commits, a diverged repo. |
| Nudge | One gentle question about one item, such as "keep going, park it, or let it go?" |

> **Wording in this sketch:** where the dashboard, nudges, graphs and metrics say "plan", read "task, with or without a written plan". They are one kind of item.

Hierarchy: **Space → Project → Repo → Task → Note**, with every level optional. A free-floating capture belongs to nothing until you file it.

## What it is, and what it isn't

_Decided 14 Dec 2026: it's a project and planning tool with automated context, kept separate from AI agent tooling._

The core of the tool is your own projects, tasks, notes and plans. You can create any of them by hand. Repos, commits, branches and file saves, plus AI tool sessions if you use them, are context the tool watches so it can keep that picture up to date for you. The aim is less time rebuilding context and more time doing the work.

When you do something without writing it down, Herd steps in and records the task for you.

_Decided 14 Dec 2026: detection is rule-based by default. An optional local LLM (for example through Ollama) can write nicer titles and summaries. Nothing is sent to the cloud either way._

| Something you did (example) | What Herd records |
| --- | --- |
| Started a branch with no matching task | A task named from the branch and its first commits |
| Wrote a plan in another tool, such as an AI tool session | A task with that plan attached, in the plan inbox |
| Pushed a fix with no task behind it | A done task, logged as a win for the Friday recap |

### Auto-recorded tasks: the rules

_New in this revision. Proposal. Fills gaps that would otherwise make auto-recording noisy._

- **Marked and reversible.** Every auto-recorded task carries an "auto" badge with Keep, Edit and Dismiss, each one tap.
- **Stored outside your repo.** Auto-recorded tasks live in `~/.herd` until you keep them. Keeping one in a repo that has a `.herd` folder moves it there.
- **Discovery doesn't create tasks.** The first scan of your folders establishes a baseline. It shows one "Herd found 42 repos and 9 loose ends" screen where you pick what to track. Finding another repo on a later scan doesn't create a task either.
- **Match before creating.** Before creating a task, Herd checks for an existing task linked to the same repo and branch, or with a similar title in the same project. A match gets a link, not a duplicate.
- **Dismissed means gone.** Herd remembers what you dismissed (by repo, branch and trigger) and never records it again.
- **Batched.** Several detections in a short window arrive as one card ("Herd noticed 3 things"), not three.
- **Optional LLM, never required.** With the LLM off, titles come from branch names and commit subjects.

> **Human first:** Human-written tasks, notes and plans are first-class. Auto-created tasks never overwrite them, and Herd only fills gaps.

## Single node by default

_Made explicit 14 Dec 2026, after a friend's review._

Herd is local-first. It runs fully on one machine as a single daemon, with the Go TUI and the optional web UI. No other nodes are needed, and nothing has to be set up beyond that one daemon.

The mesh is opt-in. Turn it on and Herd syncs peer to peer between your own machines, such as a laptop and a box you reach over SSH. A few features need it, because they compare more than one machine: cross-machine repo divergence detection and duplicate repo detection. Everything else works on one machine alone.

> **Not a distributed system you have to run:** Herd is a single-node tool that can sync between your machines if you want it to. You never have to run a cluster.

### How the pieces run

_New in this revision. Proposal._

- **One binary.** `herd` runs the daemon (`herd daemon`), the TUI (`herd` or `herd tui`), and quick commands (`herd capture "..."`, `herd status`). Command names are proposals.
- **Local API.** The TUI, web UI and CLI talk to the daemon over a local socket (a Unix domain socket, or a named pipe on Windows). Nothing listens on the network unless you turn on the web UI, the Prometheus exporter or the mesh.
- **Starts with your session.** Optional user-level service files for launchd (macOS), systemd (Linux) and Task Scheduler (Windows). If the daemon isn't running, `herd` offers to start it.
- **Where state lives.** Items are plain Markdown files. A SQLite index in `~/.herd/state/` makes search and the dashboard fast, and can always be rebuilt from the files. See "The .herd folder and ~/.herd".

## How it hooks together

_Each source gets a small read-only connector. Git and your own tasks and notes come first, and AI tools are an optional extra. The core turns every event into one simple shape: an item, its state, and its last activity._

**Diagram** nodes:

| Node | Detail |
| --- | --- |
| Repos | commits, branches, pushes, worktrees, stashes |
| File saves | editor and file system |
| Your tasks and notes | written by hand, kept in .herd or ~/.herd |
| Git host (optional) | merge requests and reviews, via your own token |
| AI tools (optional) | Cursor, Claude Code, Codex, chat bots |
| Plan inbox | normalises everything into items |
| Linker | attaches each event to the right task (see below) |
| Effort meter | code churn per task, plus AI spend if tracked |
| Calm dashboard | one screen, colour at a glance |
| Gentle nudges | one at a time, snoozable |

Flow:

- Repos → Linker
- File saves → Linker
- Git host (optional) → Linker (dashed line)
- AI tools (optional) → Plan inbox (dashed line)
- Your tasks and notes → Plan inbox
- Linker → Plan inbox
- Plan inbox → Effort meter
- Plan inbox → Calm dashboard
- Effort meter → Calm dashboard
- Calm dashboard → Gentle nudges

## Linking work to items

_New in this revision. Proposal. The draft said activity moves a task into Doing, but never said how a commit finds its task._

Each event (a commit, a push, a save, an AI session) is attached to a task by the first rule that matches:

1. **Explicit trailer.** A commit with a `Herd: <id>` trailer links to that task.
2. **Branch link.** The task's front matter names the repo and branch, and the event happened on that branch.
3. **Branch name.** The branch name contains the task's short ID or slug, for example `gantry-ops-api-7f3k`.
4. **Worktree or path.** The event happened in a worktree or folder linked to the task.
5. **Repo focus.** The repo has exactly one task in Doing, and it isn't linked to a different branch.
6. **No match.** The event becomes a loose end, or an auto-recorded task if that module is on.

Links are always visible on the task and can be changed by hand. A hand-made link always beats an automatic one.

## The dashboard at a glance

_Example data for the sketch only. One row per task, with a coloured state and almost no text. The lead column now uses the lifecycle state names._

| State | Title | Detail | Next | Colour |
| --- | --- | --- | --- | --- |
| Moving | Gantry ops API skeleton | feature branch, last commit 20 min ago | run tests | Green |
| Needs you | Price tracker spike | open MR, waiting on your review for 2 days | one decision needed | Amber |
| Going cold | Home lab LLM benchmark plan | branch quiet for 9 days | keep, park or drop? | Blue |
| Parked | Pokémon card valuation idea | parked on purpose, back in January | no nudges | Grey |
| Done | Turntable Confluence page | finished last week | win logged | Muted green |

## Plan lifecycle

_Every task has exactly one state. Parking and dropping count as good outcomes, not failures. Transitions marked new were missing from the draft._

**Diagram** nodes:

| Node | Detail |
| --- | --- |
| Captured | idea or task recorded, nothing written or started yet |
| Planned | a plan was written, no activity yet |
| Moving | activity within its Doing timeout |
| Needs you | blocked on your decision |
| Going cold | was moving, then no activity for its Doing timeout |
| Parked | on purpose, with a return date |
| Done | win logged |
| Dropped | let go, with a one-line why |

Flow:

- Captured → Planned
- Captured → Moving (new: most tasks start without a written plan)
- Planned → Moving
- Moving → Needs you
- Needs you → Moving (dashed line)
- Moving → Going cold
- Needs you → Going cold (new)
- Going cold → Moving (resume)
- Going cold → Parked (park)
- Going cold → Dropped (drop)
- Captured, Planned → Parked or Dropped (new: you can let go of an idea before starting it)
- Parked → Moving (dashed line, on its return date or by hand)
- Moving → Done
- Done, Dropped → Captured (new: reopen, kept in history)

## Kanban board (v1, core)

_Tasks, notes promoted to tasks, and plans show on a simple three-column board: Todo, Doing and Done._

| Column | Lifecycle states it holds | How things get here |
| --- | --- | --- |
| Todo | Captured, Planned, Going cold, Parked | New tasks you create, tasks Herd records, and anything that timed out of Doing |
| Doing | Moving, Needs you | You drag it here, or a commit or push lands on its branch (one notice, one-tap undo). File saves and repo-focus guesses count as activity but don't start a task |
| Done | Done, Dropped | You drag it here, or its branch is merged or its work is pushed and closed |

The draft left Going cold without a column. It sits in Todo, shown with its blue "went quiet" marker. Parked items are hidden from Todo by default behind a "Show parked" toggle, so Todo stays short.

Doing never silently fills up with stale work. Each item in Doing has a timeout. If nothing happens on it for that long, the tool moves it out of Doing automatically and tells you once, gently, with a one-tap undo.

_Decided 14 Dec 2026: a timed-out item goes back to Todo, with a breadcrumb of where it got to._

- **Configured timeout**: Set one default (for example 3 days) and override it per project or per task.
- **What counts as activity**: Commits and pushes, file saves in its repo, edits to the task or its notes, and linked sessions in other tools, such as an AI tool. Each source can be switched on or off. Herd's own writes to `.herd` never count.
- **Where it goes**: Back to Todo, in the Going cold state, with a breadcrumb such as "paused at: next step was run tests, last commit 'add health check'". Nothing counts as finished that isn't.
- **One clock, not two** (_Proposal_): the Doing timeout is the Going cold threshold. After a second, longer quiet period (default 14 days), the item gets one "keep, park or drop?" nudge, then nothing more until you act. Tasks that never started don't go cold, so a long backlog never nags.
- **No guilt**: A timed-out item isn't shown as failed or overdue. It's just back in the queue.

## Calm design rules

_Good for any brain that's had a busy week._

- **One screen, no digging**: Everything that matters fits without scrolling. History lives one click away.
- **Colour before words, but never colour alone**: Green moving, amber needs you, blue going cold, grey parked. Each state also has a small glyph, so the board works for colour-blind users and in a monochrome terminal. _Changed from red to blue for going cold: red reads as an alarm, which breaks the no-guilt rule._
- **Three things max**: A Today strip shows at most three tasks. Pinned tasks come first, then Needs you, then the most recently moving. The rest stays out of sight until you ask.
- **No guilt**: Parking and dropping are first-class buttons. Nothing shows as overdue or failed.
- **Resume in one tap**: Each task has a Pick up where I left off button that shows a short recap of where you were. See Session resume.
- **Quiet animations, respect reduced motion**: Small, quick transitions, turned off when the OS asks for reduced motion.

## Gentle nudges

- **One nudge at a time**: Never a pile of notifications. Order: Needs you first (oldest first), then Going cold (quiet longest first). Parked, done and dropped items never nudge, and nudges respect the current space.
- **A daily digest you choose the time of**: Three lines: one win, one waiting on you, one going cold.
- **Questions, not alarms**: Keep going, park it, or let it go? Each answer is one tap.
- **Snooze is generous**: Snooze for a day, a week, or until a date, with no penalty.
- **Quiet hours**: No nudges outside the hours you set, and none while a time box is running except its own end prompt.
- **Effort nudge**: A gentle flag when a task has had a lot of work, or a lot of AI tool spend if you track it, and then gone quiet, so the effort isn't wasted.

## Context sources to explore

_Ideas only. Git and the file system come first. AI tool connectors are optional, for people who use them. Each still needs checking against what the tool actually exposes._

| Source | Possible hook | What it would give |
| --- | --- | --- |
| Git repos | Read commits, branches, pushes, worktrees, stashes and PLAN.md files, with optional locks off and no fetch | Whether a plan turned into code |
| Git host (optional) | GitLab or GitHub API with your own token | Merge requests, reviews waiting on you. Local Git alone can't see these |
| Editor and file system | File-save events, from the file-save module | When you finish a chunk of work or switch context |
| Any MCP-speaking tool | Herd exposes a small MCP server; tools call it to report plans in | Other tools report their own plans in |
| Cursor / Grok Build (AI tool, optional) | Cloud agent API, local session files | Runs, status, pull requests |
| Claude Code (AI tool, optional) | Hooks and session transcripts on disk | Plans, last activity, token use |
| Codex CLI (AI tool, optional) | Local session history | Plans and last activity |
| Chat bots (AI tool, optional) | Exports or the MCP server | Plans made in chat |

## Optional module: file-save detection hooks

_One of several optional modules, each switched on or off in config. It's off unless the developer enables it._

A completed file save is treated as a sign the developer has finished a chunk of work, or is switching context. The nudge engine uses it to time activity-aware snoozes, so a nudge waits while you're mid-flow and lands just after a save. The module only listens for saves. It never reads file contents.

| Platform | Native API | Notes |
| --- | --- | --- |
| macOS | FSEvents | Batched and coalesced events, so a save may come through as several flags |
| Linux | inotify | IN_CLOSE_WRITE maps directly to a completed save. No recursive watches: one watch per folder, capped by `fs.inotify.max_user_watches` |
| Windows | ReadDirectoryChangesW | No close-after-write event, so a save has to be inferred |

- **Use a Go library** (_Fixed in this revision_: the draft named the Rust notify crate, but Herd is Go). Candidates: `rjeczalik/notify`, which wraps FSEvents, inotify and ReadDirectoryChangesW behind one interface (needs cgo on macOS), or `fsnotify`, which is more widely used but uses kqueue on macOS and needs one file descriptor per watched file. See open questions.
- **Count completed saves, including atomic saves**: Raw write events are ignored. A modify-then-close counts as a save, and so does a temp file renamed over the target, because many editors save that way. Without the rename rule, saves from those editors would be missed.
- **Ignore Herd's own writes**: Changes Herd makes under `.herd` never count, so Herd can't nudge itself.
- **Configurable**: Enable or disable the module, choose which folders to watch, set ignore patterns (for example .git, node_modules and build output), and set a debounce window.

## Plugin system (v1 requirement)

_Moved from parked to a v1 requirement on 14 Dec 2026. Made interfaces-first on 14 Dec 2026, after a friend's review._

Plugins are written in Go. Each one implements a Go interface from the core, for example a nudge type or a source hook for a Git host, an editor or an AI tool, and compiles to a single binary. That binary drops into a plugin slot in the core, so adding a plugin never means forking the project. Cross-compilation stays clean, so each plugin builds for macOS, Linux and Windows the same way the core does.

The abstractions get settled before any features are built. Like Factorio's modding API, Herd publishes a stable plugin API first, and the core features are built on that same API. Git tracking, file-save detection, nudges, hand-off, the Prometheus exporter and the mesh are all plugins of a sort, so the API gets real use from day one and outside plugins get exactly what the core gets.

- **Interfaces first**: The core publishes small, stable Go interfaces, starting with NudgeType and SourceHook (a context source such as Git, an editor or an AI tool). The four plugin contracts below are agreed before feature work starts.
- **One binary per plugin**: Each plugin builds to its own binary and is discovered from a plugin slot folder.
- **Discovered is not enabled** (_Proposal_): A binary in the slot folder does nothing until you enable it in config. Herd shows what the plugin says it does and which capabilities it asks for, and records the binary's checksum, refusing to run it if the file changes.
- **Out of process, over a small RPC**: Each plugin runs as its own process and talks to the core over a small local RPC, in the style of HashiCorp go-plugin. Go's built-in plugin package doesn't work on Windows, so in-process loading is ruled out. A crashing plugin can't take the core down with it.
- **Versioned contracts**: Every contract has a version number. A plugin says which versions it speaks, and the core picks the highest one both sides support.
- **Capability negotiation**: On start-up a plugin lists the optional capabilities it supports, for example live updates or back-fill of history. The core only uses what was offered, and ignores capabilities it doesn't know.
- **Contract test kit** (_Proposal_): Each contract ships with a shared test suite. Any implementation, built-in or outside, must pass it. See Engineering.
- **No fork needed**: Optional modules, such as file-save detection, can ship the same way.

| Contract | What it covers | Examples | Proposed interface and methods |
| --- | --- | --- | --- |
| Source | Anything that feeds context in. Builds on the existing SourceHook. | Repos, file saves, editor or terminal, Git hosts, the MCP server, optional AI tools | SourceHook: Describe() returns name, contract versions and capabilities; Start(ctx, emit) streams events in the one shared shape (an item, its state, its last activity); Stop() |
| Sink | Anything that acts on what Herd knows. | Notifications, nudges (NudgeType), hand-off or Send to tool, the Prometheus exporter | Sink: Describe(); Deliver(event) returns an outcome such as acted, snoozed or dismissed. HandoffTarget: Import(plan) takes a plan in the shared Markdown and YAML front-matter format |
| Storage | Where plans, tasks, notes and state live. | The .herd folder files, plus ~/.herd on the machine | Store: Get, Put, List and Watch for plans, tasks and notes |
| Transport | How daemons reach each other when the mesh is on. | WireGuard, Tailscale, mTLS | Transport: Listen(), Dial(peer), Peers(). Herd adds no encryption of its own, and the seam is where a crypto layer could come back later |

All interface names and methods in this section are proposals for discussion, apart from NudgeType and SourceHook, which were named earlier.

## Plan hand-off

A Send to tool button in the plan inbox and graph view sends a consolidated plan to another tool, such as your editor or an AI tool like Codex. The interchange is the shared plan format: Markdown with YAML front matter. Each tool gets one thin import adapter that reads that format, rather than a custom sender for each tool.

_Proposal: three built-in targets that need no adapter at all, so hand-off is useful on day one._

| Built-in target | What it does |
| --- | --- |
| Clipboard | Copies the plan as Markdown |
| File | Writes the plan file to a folder you pick, for example another repo's `.herd/plans/` |
| Editor | Opens the plan file in `$EDITOR` |

The draft also listed "a teammate's repo" as a target. That needs network access to someone else's machine, so it's out of v1. Writing into your local checkout of a shared repo (the File target) covers most of the need.

> **Design goal:** Reuse the one shared plan format across every tool, so there's one adapter per tool and not a sender for every pair of tools.

## More v1 features

_Added 14 Dec 2026. Each is a configurable module, off by default, like the others._

- **Time-boxing**: Set a time box on a task, with a visible countdown timer tied to it. When time's up you get a gentle prompt to keep going, park it or stop. _Proposal_: a running box holds other nudges; its end prompt waits for your next file save (up to a short grace period) so it doesn't land mid-sentence; a save never extends the box.
- **Quick-capture inbox**: A dump zone for half-thoughts that aren't tasks yet. Capture takes one keystroke, with no fields to fill in. Items can be promoted to a task, filed under a parent, or cleared. _Proposal_: a capture is simply a note with no parent, so notes and captures share one format, one search and one store.
- **Session resume**: When you reopen a piece of work, Herd shows a short recap: the breadcrumb, the branch and last commits, the last note you wrote on the task, uncommitted changes, and, if an AI tool connector is on, the last prompt from the linked session. This is the same thing as the Pick up where I left off button. _The draft described these as two features._

## Code churn, with optional AI spend

_Configurable module, off by default. Token spend is an optional part, for people who use AI tools. Charts use example data for the sketch only. Renamed from "Code churn and time saved", because nothing measures time saved._

Lines added and lines removed show what your week actually produced, with nothing to log by hand. That saves the time you'd spend piecing it together for a standup or a review. If you use AI tools, token spend is tracked per tool and rolled up into one number, as decided earlier, so you can set it against the code it produced. The dashboard shows a basic tracking strip: lines added and removed over the week, plus the token total with a per-tool split when that part is on.

- **Context, not a score.** No targets, streaks or leaderboards.
- **Attributing lines to an AI tool is approximate.** Git doesn't record who typed a line. Herd attributes a commit to a tool only when the commit has a co-author trailer from that tool (some AI tools add one) or was made during a linked session of that tool. Everything else counts as "you". Charts label this as approximate.

### Chart (columns, example data): lines added and removed per day

| Series | Mon | Tue | Wed | Thu | Fri |
| --- | --- | --- | --- | --- | --- |
| Lines added | 310 | 150 | 260 | 200 | 80 |
| Lines removed | 80 | 40 | 95 | 50 | 20 |

### Chart (bars, example data): AI token spend by tool

| Tool | Tokens |
| --- | --- |
| Codex CLI | 640k |
| Claude Code | 590k |
| Cursor / Grok Build | 375k |

Example week: 1,000 lines added and 285 removed, with 1.6M tokens across three AI tools for those who track it.

## Optional mesh and transport

_Changed 14 Dec 2026, after a friend's review: the mesh runs over transport people already trust, and Herd does no custom encryption._

The mesh is off by default. Herd runs fully on one machine as a single daemon, with the TUI and the optional web UI, and needs no other nodes. Turn the mesh on and the daemons on your own machines sync peer to peer, which is what cross-machine repo divergence detection and duplicate repo detection need.

Mesh traffic runs over transport people already trust. Herd doesn't roll its own encryption. That means less to maintain and better security, because the encryption is handled by tools built and reviewed for exactly that job.

| Transport | When to use it | Notes |
| --- | --- | --- |
| WireGuard | Your machines are already on a WireGuard network | Herd talks over the tunnel and adds no encryption of its own |
| Tailscale | Your machines are on a tailnet | Same as WireGuard, with the tailnet handling keys and reachability |
| mTLS | There's no tailnet | Standard mutual TLS between the daemons |

> **Transport seam:** Transport sits behind the Transport plugin contract, so a crypto layer could come back later if anyone needs it, without touching the rest of the core.

### What syncs, and how conflicts resolve

_New in this revision. Proposal. The draft never said what the mesh carries._

| Data | How it moves between machines |
| --- | --- |
| Items in a repo's `.herd` folder | Through Git, like the rest of the repo. The mesh never touches them |
| Items in `~/.herd` (captures, free notes, auto-recorded tasks, tasks not tied to a repo) | Mesh sync |
| Repo state reports (branch heads, unpushed commits, worktrees, stashes) | Mesh, as read-only reports. Used by divergence and duplicate detection |
| Nudge and snooze state | Mesh, so a nudge you answered on one machine doesn't reappear on another |
| Machine config (`~/.herd/config.yaml`) | Never synced. Each machine keeps its own |

- **Peers are listed, not discovered.** v1 uses a static list of your machines in config. Gossip-style discovery is overkill for two to five machines and can come later.
- **Every item has a stable ID** (a ULID), so files made on different machines never collide.
- **Conflicts**: front-matter fields resolve last-writer-wins by a hybrid logical clock. If two machines edit the body of the same item while apart, both versions are kept and the item shows a one-tap "pick one or merge" card. Nothing is silently lost.

### Deferred crypto adapters

These were the swappable crypto adapters in the earlier sketch. They're out of v1, not deleted, and could come back through the transport seam.

| Deferred to later (14 Dec 2026) | Role it had | Notes |
| --- | --- | --- |
| Noise | Default | Noise Protocol Framework handshakes for encrypted channels |
| libsodium | Fallback | Well-tested primitives for when Noise isn't available |
| ML-KEM | Post-quantum | NIST post-quantum key encapsulation (FIPS 203), usable alongside the others |

## Prometheus exporter plugin (v1)

_A v1 plugin, off by default and configurable like the other modules._

A Prometheus exporter, built as a plugin that implements the Go plugin interface and ships as a single binary dropped into a plugin slot. It exposes a /metrics endpoint so you can chart everything in Grafana. Like every plugin, it runs as a separate process over the small plugin RPC, because Go's built-in plugin loader doesn't work on Windows. It uses the Sink contract. It listens on localhost by default.

| Metric (proposed name) | Type | Labels |
| --- | --- | --- |
| herd_ai_tokens_total | Counter | tool, project |
| herd_lines_added_total | Counter | attributed_tool (or "none"), project |
| herd_lines_removed_total | Counter | attributed_tool (or "none"), project |
| herd_nudges_total | Counter | type, outcome (acted, snoozed, dismissed) |
| herd_items | Gauge | state (captured, planned, moving, needs_you, going_cold, parked, done, dropped) |
| herd_session_active_seconds_total | Counter | tool |
| herd_loose_ends | Gauge | kind (worktree, stash, unpushed, diverged) |

Metric names are proposals. Configuration covers the listen address and port, which metrics to export, and whether project names are exposed as labels.

## Git worktree and stash tracking (v1)

_Configurable module, off by default. It builds on the Git integration, which treats commits and pushes as the ground truth for progress._

Worktrees and stashes are where half-finished work goes to be forgotten. This module scans the repos you watch for loose ends and shows them in the dashboard and the Friday recap. It never deletes anything. Each loose end gets the same one-tap choices as a task: pick it up, park it, or let it go. "Let it go" only hides it in Herd; it never runs `git worktree prune` or `git stash drop`.

| Loose end | How it's spotted | Configurable |
| --- | --- | --- |
| Forgotten worktree | Listed by git worktree list with no commits or pushes for N days, or its branch already merged | Idle threshold, repos to watch |
| Stale worktree | Folder missing or locked, so it needs git worktree prune | On or off |
| Old stash | Stash older than the threshold in git stash list | Age threshold, for example 7 days |
| Unpushed work | Commits on a branch that aren't on its upstream, as of the last fetch you ran | On or off |

## Multi-repo auto-discovery (v1)

_Configurable module, off by default. It builds on the Git integration that uses commits and pushes as the ground truth._

Point the tool at one or more parent folders, for example ~/code or ~/work, and it finds every git repo under them on its own, with no registering repos one by one. It then tracks commits, pushes, worktrees and stashes across all of them. New repos are picked up when they appear, and repos that are deleted drop out. The first scan is a baseline: it records no tasks and shows one review screen (see Auto-recorded tasks).

| Setting | What it controls |
| --- | --- |
| Parent paths | Which folders to scan, one or more |
| Ignore patterns | Folders to skip, for example node_modules, vendor and build output |
| Scan depth | How deep to look under each parent path |
| Rescan interval | How often to look for new or removed repos |

## Cross-machine repo divergence detection (v1)

_Configurable module, off by default. It builds on multi-repo auto-discovery, the commits-and-pushes ground truth rule, and the mesh._

The same repo often lives on several machines, such as a local workstation and a remote box you reach over SSH. Working in two places can leave histories that have quietly diverged and are painful to reconcile. This module catches that early.

- **Match the same repo across machines**: Repos are matched by their remote URL, so the same project on different machines or in different folders is treated as one repo.
- **Detect divergence**: For each branch, compare the commit heads reported by each machine. Branches that have commits the others don't, in both directions, are flagged as diverged.
- **Surface it as a loose end**: Divergence shows as a warning on the dashboard and in the Friday recap, with one-tap choices like the other loose ends.
- **Optionally suggest who's ahead**: Where one machine simply has newer commits, it suggests which one is ahead and which needs a pull. True divergence is flagged for you to reconcile, never fixed automatically.

> **The helper is the Herd daemon** (_Resolved in this revision_): Git alone can't see other machines, and unpushed work never reaches the remote. The draft offered a helper daemon or a marker file read over SSH. Since the mesh already runs a Herd daemon on each machine, that daemon is the helper: it reports repo state over the mesh. No separate helper, and no SSH access from Herd.

## Duplicate repo detection (v1)

_Configurable module, off by default. It builds on the optional mesh of daemons (running over trusted transport such as WireGuard, Tailscale or mTLS; see Optional mesh and transport) and on cross-machine divergence detection._

The daemons in the mesh compare notes and spot when the same repo, matched by remote URL or path, is checked out or active on more than one machine at once. A typical case is working on a repo locally and over SSH at the same time.

Duplicate repo detection and divergence detection come together as one warning on the dashboard. The warning names every machine that has the repo. If the copies have drifted apart, with different commits or unpushed work on one machine, the same warning shows that too, and says which machine is ahead and which is behind.

| Repo (example) | Machines | State | Ahead / behind |
| --- | --- | --- | --- |
| gantry-ops | Nexus Lab, Home lab (SSH) | Duplicate, in sync | Level |
| herd-core | Laptop, Nexus Lab (SSH) | Duplicate, diverged | Laptop ahead by 3 commits (2 unpushed), Nexus Lab behind |

Example rows for the sketch only. Like every loose end, the warning offers one-tap choices and never changes a repo.

## Notes (v1, core)

_Core to the human-authoring flow, so always available rather than an off-by-default module. Display toggles control where notes show. Ties into the decision that human-written plans are first-class._

Notes are a first-class item alongside tasks. You can create one, and so can other tools you connect. Each note can optionally have a parent, which is a directory, a file (such as a plan file or repo path) or a task. Parents give notes a lightweight hierarchy without forcing a structure. A note with no parent is a free-floating capture, and the quick-capture inbox lists those.

Notes use the shared item format (below), so the same tools, search and hand-off adapters read both. Notes show in the dashboard and are fully searchable.

| Display toggle | What it controls |
| --- | --- |
| Show notes on the dashboard | Whether notes appear on the main screen at all |
| Show under their parent | Nest notes under the task, file or repo they belong to |
| Show free-floating notes | Whether captures appear in their own list |
| Show tool-written notes | Filter to your own notes only, or include notes other tools created |

## The shared item format

_New in this revision. Proposal. The draft defined front matter for notes only. Tasks, plans and notes now share one schema, so search, sync and hand-off handle one shape._

Every item is one Markdown file with YAML front matter. File names are `<slug>--<short id>.md`, for example `gantry-ops-api-skeleton--7f3k.md`, so they read well in a file browser and never collide.

```yaml
---
id: 01JFZ6Q8X4M2N7P3R5T7V9W1Y3   # ULID, stable across machines and renames
type: task                       # task | note
title: Gantry ops API skeleton
state: moving                    # tasks only: captured | planned | moving | needs_you | going_cold | parked | done | dropped
spaces: [work]
parent: ~/work/gantry-ops        # optional: a directory, a file, or another item's id
links:
  repo: git@example.com:me/gantry-ops.git   # matched by remote URL across machines
  branch: feature/ops-api
  worktree: ~/work/gantry-ops-wt/ops-api
origin: manual                   # manual | auto
author: you                      # you, or tool:<name>, e.g. tool:claude-code
created: 2026-12-14T09:12:00Z
updated: 2026-12-14T16:40:00Z
breadcrumb: "next: run tests"    # written when it leaves Doing
doing_timeout: 3d                # optional override
timebox: 45m                     # optional
park_until: 2027-01-05           # parked only
drop_reason: "superseded by the v2 API"   # dropped only
tags: [api]
---

## Plan

- [x] Router and health check
- [ ] Auth middleware
- [ ] Run tests
```

A task with a `## Plan` section, or a `plan_source` link to a plan written in another tool, is what this sketch calls a plan. Field names are proposals for discussion.

## Plans in the graphs

_v1. A plan is always one item, however many sessions, tools or people touched it._

In the graph view and every chart, each task shows as a single node. Its commits, sessions, edits and hand-offs are folded into it rather than drawn as separate items. Each node lists who created and worked on it: you or a teammate, a named tool such as an AI agent, or both.

| Plan (example) | Created by | Also worked on by |
| --- | --- | --- |
| Gantry ops API skeleton | You | A teammate, Codex CLI |
| Price tracker spike | You | None |
| Home lab LLM benchmark plan | Claude Code (AI tool) | You |

Example rows for the sketch only. A filter shows human-created plans, tool-created plans, or both. "A teammate" here means someone who edited a committed `.herd` file in a shared repo; Herd has no accounts, so it reads the name from Git.

## The .herd folder and ~/.herd

_v1. Plans and config live with the code they belong to. Machine state lives in your home folder._

The tool looks for a .herd folder at the root of each repo it watches, including repos found by multi-repo auto-discovery. Plan files and config files both live there, in the shared Markdown and YAML front-matter format, so they're plain text you can read, diff and commit.

_Decided 14 Dec 2026: committing `.herd` or ignoring it is your choice per repo, and both are documented. Commit it to share plans with collaborators, or add it to `.gitignore` to keep it personal._

| Path (proposed) | What it holds |
| --- | --- |
| .herd/plans/ | Task and plan files for this repo, written by you or another tool |
| .herd/notes/ | Notes whose parent is this repo or one of its files |
| .herd/config.yaml | Repo-level config: timeouts, module switches, ignore patterns, default spaces |
| ~/.herd/items/ | Items not tied to a repo: captures, free notes, auto-recorded tasks not yet kept, private tasks about a repo |
| ~/.herd/state/ | The SQLite index, nudge and snooze history, dismissed detections. Rebuildable from the files except history |
| ~/.herd/plugins/ | The plugin slot folder |
| ~/.herd/config.yaml | Machine-level defaults that repo config can override, plus spaces, peers and module switches |

- **Private items about a shared repo** (_Proposal_): mark a task `private: true` and it lives in `~/.herd/items/` with a link to the repo, so it never lands in a committed `.herd` folder.
- **No `.herd` folder, no writes.** Herd never creates a `.herd` folder in a repo on its own. It asks the first time you save an item to a repo.
- **Changes to `.herd` files show up without a restart**, including ones that arrive through `git pull`.

Folder and file names beyond .herd itself are proposals for discussion.

## Interfaces: Go TUI and optional web UI

_v1. The terminal UI is the main interface. The web UI is optional._

- **Go TUI**: A terminal UI written in Go ships with the core: the Kanban board, Today strip, plan inbox, notes, loose ends and nudges, all keyboard-driven. Bubble Tea is the obvious library to evaluate first.
- **Optional web UI on any node**: On a single machine the web UI runs from the one daemon, with no mesh needed. Any node in the mesh can optionally host the web UI. Turning it on doesn't change the mesh setup, so the node keeps gossiping state with the others either way.
- **Real-time updates**: The web UI updates live as state changes anywhere in the mesh, with no refresh button. _Proposal_: server-sent events, because updates only flow one way and actions are plain HTTP requests.
- **Safe by default** (_Proposal_): The web UI binds to localhost. To reach it from a phone, expose it on your tailnet or WireGuard address, or put it behind your own reverse proxy. It never listens on all interfaces unless you set that explicitly.
- **Simple UI, simple animations**: A calm layout with small, quick animations, such as a card sliding between columns, and nothing flashy.
- **Phone and desktop**: One responsive web UI that works on a phone and on a desktop browser.

## UI wireframes

_Low-fidelity sketches added 14 Dec 2026. All names, repos, machines and numbers in them are example data for the sketch only._

Grey boxes and placeholder text, to agree layout and flow before any visual design. Each one maps to features described above. _Note: the wireframes still show going cold in red; update to blue with a glyph when they're next revised._

### Wireframe 1

_1. Go TUI main screen. Keyboard-first Kanban with the Today strip on top, one nudge line, a loose-ends count and key hints along the bottom._

Image file: wf-01-tui-board.png (not included). What it shows: Terminal-style Kanban wireframe with Todo, Doing and Done columns, a Today strip of three items, a went-quiet card, an auto-recorded card, a nudge line and keyboard hints along the bottom.

### Wireframe 2

_2. Web UI on desktop. Board with timeout bars in Doing, the loose-ends panel and nudge area on the right, and the undo toast after an auto-move._

Image file: wf-02-web-desktop.png (not included). What it shows: Desktop web UI wireframe showing the Today strip, a three-column board with timeout bars, a loose-ends panel with a duplicate repo card, a nudge card and an undo toast.

### Wireframe 3

_3. Web UI on a phone. One column at a time with the Today strip pinned on top; swipe between Todo, Doing and Done._

Image file: wf-03-web-phone.png (not included). What it shows: Two phone wireframes: the Doing column by default, and the Todo column after a swipe with a went-quiet card, an auto-recorded card and an undo toast.

### Wireframe 4

_4. Plan graph. Each plan is one node with a Created by label and who else worked on it, linked to its repo and its notes._

Image file: wf-04-plan-graph.png (not included). What it shows: Plan graph wireframe with repos on the left, one node per plan in the middle labelled with who created it, and notes linked on the right, plus a Created by filter.

### Wireframe 5

_5. Task and note detail. Front matter fields, the auto-recorded badge with Keep, Edit and Dismiss, and a note's parent path and raw .herd file. Field names are proposals._

Image file: wf-05-task-note-detail.png (not included). What it shows: Detail wireframe: an auto-recorded task with Keep, Edit and Dismiss and its front matter fields, beside a note showing its parent path, front matter and raw .herd file.

### Wireframe 6

_6. Duplicate repo and divergence warning. One card names each machine, shows which is ahead or behind and what isn't pushed, and never changes a repo._

Image file: wf-06-duplicate-repo-warning.png (not included). What it shows: Warning card wireframe for a repo checked out on two machines, with a table of heads, an ahead and behind state per machine, a small commit lane diagram and action buttons.

## Spaces (v1, core)

_Separate areas of your life and work, such as Work and Personal, or Org A, Org B and Org C._

A space is a simple label for a part of your life or work. Projects, repos, plans, tasks and notes can each belong to one space or to several. Switch to a space and you see only what's tagged to it. Choose All to see everything at once.

| Space (example) | What's tagged to it (example) |
| --- | --- |
| Work | Gantry ops API, Turntable page, the work repos under ~/work |
| Personal | Home lab benchmarks, this planning tool, Pokémon card idea |
| Org A, Org B, Org C | Client or org-specific repos and notes, kept apart from each other |
| Work and Personal | A shared dotfiles repo tagged to both |

- **Tag once, inherit down**: Tag a project or a parent folder, and its repos, plans, tasks and notes pick up the same spaces unless you override them.
- **Auto-tag by path**: Map folders to spaces in config, for example ~/work to Work and ~/code/personal to Personal, so auto-discovered repos and auto-recorded tasks land in the right space.
- **Everything respects the current space**: The board, Today strip, nudges, graph, search and Friday recap all filter to the space you're in.
- **Stored in front matter**: Spaces are a spaces list in each item's YAML front matter, and in .herd/config.yaml for repo defaults.
- **Per-space quiet hours** (_Proposal_): for example, no Work nudges at weekends.

Example rows for the sketch only. This also answers the earlier question on keeping personal and work items separate.

## Friday recap view

_Example data for the sketch only. A weekly look back you can group by project, day or AI tool._

Every Friday the tool puts together a calm recap of the week: what moved, what got done, what went cold, loose ends found, and how much code changed. It saves you piecing the week together for a standup or a review. Group it by project or day, or by AI tool if you use them and track their cost. It leads with wins and treats parked or dropped plans as good outcomes. _Proposal_: one-key export as Markdown, for pasting into a standup or review.

**By project** (example data)

| Project | Plans moved | Done | Tokens | Lines +/- |
| --- | --- | --- | --- | --- |
| Gantry | 3 | 1 | 1.2M | +840 / -210 |
| Home lab benchmarks | 1 | 0 | 310k | +120 / -15 |
| Turntable | 1 | 1 | 95k | +40 / -60 |

**By day** (example data)

| Day | Plans moved | Done | Tokens | Lines +/- |
| --- | --- | --- | --- | --- |
| Mon | 2 | 0 | 420k | +310 / -80 |
| Tue | 1 | 1 | 260k | +150 / -40 |
| Wed | 1 | 0 | 380k | +260 / -95 |
| Thu | 2 | 1 | 310k | +200 / -50 |
| Fri | 1 | 0 | 235k | +80 / -20 |

**By AI tool** (example data, lines attributed approximately)

| AI tool (optional) | Plans moved | Done | Tokens | Lines +/- |
| --- | --- | --- | --- | --- |
| Codex CLI | 2 | 1 | 640k | +520 / -140 |
| Claude Code | 2 | 1 | 590k | +390 / -120 |
| Cursor / Grok Build | 1 | 0 | 375k | +90 / -25 |

## Engineering: tests, linting and dev setup

_New in this revision, added at the author's request on 14 Dec 2026: TDD and unit tests from the first commit, linting, a great dev setup for humans and agents, a Taskfile for common tasks, and Docker for testing the mesh. Tool choices are proposals._

### Test-driven from the first commit

Every story starts as a failing test written from its acceptance criteria. Red, green, refactor. A pull request that adds behaviour without a test that would have caught its absence doesn't merge.

| Layer | What it covers | How it runs | Speed target |
| --- | --- | --- | --- |
| Unit | Domain logic: lifecycle transitions, the linker, timeouts, nudge ordering, front-matter parsing, conflict resolution | `task test:unit`. No network, no Docker, no real clock | Whole suite in seconds |
| Contract | Every Source, Sink, Storage and Transport implementation, built-in or outside, against one shared suite | `task test:contract` | Seconds |
| Integration | Real Git repos in temp folders, real file-system events, the real SQLite index, the daemon's local API | `task test:integration` (Go build tag `integration`) | Under a minute |
| TUI | Board, Today strip and nudge rendering, checked against golden files | Part of `task test:unit`, using Bubble Tea's test helpers | Seconds |
| Mesh end-to-end | Several daemons syncing, divergence and duplicate detection, partitions and conflicts | `task test:e2e`, in Docker (see below) | A few minutes |

Testing rules that make TDD practical here:

- **A clock you can control.** Doing timeouts, going cold, time boxes, snoozes, quiet hours and the Friday recap all depend on time. All of them read time through one `Clock` interface, so tests move time forward instantly. No `time.Sleep` in tests.
- **Fakes at every seam.** In-memory Store, fake Source that emits scripted events, fake Transport that can drop and delay messages. The plugin contracts double as the test seams.
- **Real Git in integration tests, never mocked.** Tests build small repos with branches, worktrees, stashes and unpushed commits in `t.TempDir()`.
- **Fuzzing for parsers.** Go's built-in fuzzing on the front-matter parser and the plan-file importer, because those read files other tools write.
- **Race detector on.** CI runs unit and integration tests with `-race`.
- **Coverage is reported, not worshipped.** Coverage is published on each pull request. The domain packages (lifecycle, linker, nudges, sync) aim for 80% or more; everything else is judged in review.
- **Cross-platform.** Unit and integration tests run on Linux, macOS and Windows in CI, because file events and paths differ on each.

### Linting and formatting

| Tool | Checks |
| --- | --- |
| golangci-lint | One config (`.golangci.yml`) with govet, staticcheck, errcheck, gosec, revive, gofumpt and goimports, plus misspell set to British spelling |
| markdownlint | Docs, README and the plan itself |
| yamllint | Config examples, compose files, CI files |
| hadolint | Dockerfiles |
| shellcheck | Any shell scripts |

- **Pre-commit hooks with lefthook**: `task fmt` and a fast lint on staged files before each commit, `task check` before each push. Hooks are opt-in, installed by `task setup`.
- **Tools pinned in `go.mod`** with Go's `tool` directives, so everyone and every agent runs the same versions with no global installs.

### Taskfile for common tasks

One `Taskfile.yml` (go-task) is the single front door for humans, agents and CI. CI runs the same task names, so "works on my machine" and "works in CI" mean the same thing.

```yaml
# Taskfile.yml, abridged. Task names are proposals.
version: "3"

tasks:
  setup:            # install pinned tools, git hooks, generate test certs
  build:            # build herd and the built-in plugins for this machine
  run:              # start the daemon in the foreground with a dev config
  tui:              # open the TUI against the dev daemon
  fmt:              # gofumpt, goimports, markdownlint --fix
  lint:             # golangci-lint, markdownlint, yamllint, hadolint, shellcheck
  test:             # alias for test:unit, the fast default
  test:unit:        # go test ./... with -race, no network or Docker
  test:contract:    # run every plugin against the shared contract suites
  test:integration: # real git, file events and SQLite
  test:e2e:         # docker compose mesh tests, then tear down
  test:fuzz:        # run fuzz targets for a fixed time
  cover:            # coverage report, HTML and summary
  check:            # fmt + lint + test:unit + test:contract, the pre-push gate
  mesh:up:          # start the Docker test mesh and leave it running
  mesh:down:        # stop it and remove volumes
  mesh:logs:        # follow logs from every node
  mesh:partition:   # cut one node off the network, for poking by hand
  plugins:build:    # cross-compile built-in plugins
  release:snapshot: # goreleaser build for all platforms, no publish
  clean:            # remove build output and test caches
```

`task --list` prints every task with a one-line description, so it doubles as documentation.

### Dev setup for humans

- **Three things to install**: Go, Task and Docker (Docker only for mesh tests). `task setup` does the rest.
- **Dev container**: a `.devcontainer/` config with all of the above, for one-click setup in VS Code, JetBrains or Codespaces-style environments.
- **A dev config that can't touch your real data**: `task run` uses `./.dev/herd-home` instead of `~/.herd` and watches `./testdata/repos`, so hacking on Herd never disturbs your own Herd.
- **Seeded example data**: `task run` starts with a handful of example repos, tasks, notes and loose ends, so every screen has something on it.
- **CONTRIBUTING.md**: setup, the TDD rule, how to write a plugin, how to run the mesh, and the commit message style.

### Dev setup for coding agents

- **AGENTS.md is the source of truth** for any coding agent: the commands to run, the architecture map, conventions, the TDD rule and the definition of done. `CLAUDE.md` contains one line that imports it, so there's one file to keep current.
- **Definition of done an agent can check**: a new failing test first, then code, then `task check` passing. Agents are told to run `task test:unit` after every change and `task check` before saying they're finished.
- **Fast, deterministic, offline commands.** Unit and contract tests need no network, no Docker and no real clock, so agents in sandboxes can run them.
- **Clear boundaries**: AGENTS.md lists generated files not to edit by hand, the contracts that need a version bump when changed, and where test fixtures live.
- **Small packages with doc comments** on every exported type, so an agent reading one folder understands it without reading the whole repo.
- **Shared agent settings** (_Proposal_): a checked-in project settings file that allows `task` commands, so agents don't stall on permission prompts for routine work.

### Docker for testing the mesh

The mesh is the only part of Herd that needs more than one machine, so it's the part most likely to break quietly. A Docker Compose setup runs a small fake fleet on one laptop or CI runner.

```yaml
# test/mesh/compose.yaml, abridged. Service names are example data.
services:
  certs:        # one-shot: makes a test CA and mTLS certs for each node
  git-remote:   # a bare "origin" that every node clones from
  laptop:       # herd daemon, mesh on, mTLS transport
  devbox:       # herd daemon, mesh on, mTLS transport
  homelab:      # herd daemon, mesh on, web UI on
  seed:         # one-shot: clones repos on each node and creates the scenario
```

- **Scenarios as Go tests.** `task test:e2e` brings the mesh up, runs Go tests (build tag `e2e`) that drive each node through its local API, checks results, and tears everything down.
- **Scenarios to cover first**: items sync between three nodes; a nudge answered on one node disappears on the others; the same repo on two nodes in sync (one "duplicate, level" warning); the same repo diverged with unpushed commits (one "ahead by 3, 2 unpushed" warning); a node partitioned with `docker network disconnect`, edited on both sides, then rejoined (conflict card, nothing lost); a node restarted mid-sync.
- **mTLS by default, WireGuard as a profile.** mTLS runs anywhere. A Compose profile adds WireGuard between nodes (it needs `NET_ADMIN`), so the WireGuard transport is tested too. Tailscale is tested by hand.
- **Same image as releases.** The test nodes run the daemon image that releases ship, so the image is tested on every pull request.

> **What Docker can't test:** file-save events on macOS and Windows, and launchd or Task Scheduler start-up. Those are covered by the cross-platform CI jobs, not the mesh harness.

### Builds and releases

- **GoReleaser** builds `herd` and `herd-prometheus` for macOS, Linux and Windows on amd64 and arm64, with SHA-256 checksums. CI uploads snapshots to Actions; pushing a version tag publishes the archives to GitHub Releases. The Linux and macOS installer verifies the checksum before installing from the latest stable release.
- **A container image for the daemon**, for a home-lab node or a web UI host. On a laptop, the binary is the recommended way to run Herd, because it needs to see your repos and file events directly.
- **CI runs `task check`** on every pull request, plus `task test:integration` on all three operating systems and `task test:e2e` on Linux.

## Release order

_New in this revision. Proposal. Everything in the draft was marked v1. These milestones don't drop anything from v1; they say what gets built first, so there's something useful early._

| Milestone | Theme | Stories | Useful on its own? |
| --- | --- | --- | --- |
| M0 Foundations | Contracts, item format, daemon, and the engineering setup | PL-2, DM-1, DA-1, PL-1, DX-1, QA-1, LT-1, RL-1 | For contributors |
| M1 One machine, by hand | Your tasks and notes on a board, fed by Git | TK-1, NT-1, KB-1, LC-1, GT-1, MR-1, HD-1, SP-1, TU-1, SN-1, SE-1 | Yes: a calm, Git-aware board |
| M2 Remembers for you | Auto-recording, nudges, resume, loose ends, recap | AT-1, NG-1, SR-1, GW-1, FR-1, QC-1, TB-1, FS-1 | Yes: the full single-machine Herd |
| M3 Reaches out | Web UI, hand-off, connectors, metrics | WU-1, HO-1, MC-1, AI-1, GH-1, TS-1, PM-1, PG-1 | Yes |
| M4 Mesh | Sync between your machines | MX-1, TR-1, SY-1, XM-1, DR-1 | Yes, for multi-machine users |
| Later | Deferred | CR-1 | |

## Work breakdown

_Stories ready for tracking. Stories marked new were added in this revision; stories marked updated had their acceptance criteria corrected._

| ID | Story | Acceptance criteria | Release | Status |
| --- | --- | --- | --- | --- |
| DM-1 (new) | As a contributor, I want one item format for tasks, plans and notes, so every feature reads and writes the same shape. | One Markdown and YAML front-matter schema with a stable ULID, type, state, spaces, parent, links, origin and author. Parser and writer round-trip without loss. Fuzz-tested. Unknown fields are kept, not dropped. | M0 | Done |
| DA-1 (new) | As a developer, I want one `herd` binary with a daemon and a local API, so the TUI, web UI and CLI all see the same state. | Daemon runs in the foreground or as a user service on macOS, Linux and Windows. Local API over a Unix socket or named pipe. Nothing listens on the network by default. SQLite index rebuildable from the item files. | M0 | Done |
| PL-1 | As a contributor, I want to write a plugin in Go and drop its binary into a plugin slot, so I can add nudge types or source hooks without forking the core. | v1 scope. Core publishes Go interfaces for nudge types and source hooks (context sources such as Git hosts, editors and AI tools), plus the source, sink, storage and transport contracts. Each plugin builds to a single binary, is discovered from the plugin slot, runs as its own process over a small RPC, and needs no core rebuild or fork. A discovered plugin only runs once enabled in config, and is refused if its checksum changes. Each contract is versioned, and the plugin and core agree a version and capabilities on start-up. Builds cleanly for macOS, Linux and Windows. | M0 | Done |
| PL-2 | As a contributor, I want the plugin contracts settled before features are built, and the core features built on them, so the API is proven and stable from the start. | v1 scope. Source, sink, storage and transport contracts are written down and versioned before feature work starts, each with a shared contract test suite. Core features (Git tracking, file-save detection, nudges, hand-off, the Prometheus exporter and mesh transport) use the same contracts as outside plugins, with no private shortcuts. Interface names and methods are proposals until agreed. | M0 | Done |
| DX-1 (new) | As a contributor, human or coding agent, I want a one-command setup and one front door for every common task, so I can be productive in minutes. | `Taskfile.yml` with setup, build, run, tui, fmt, lint, test, check, mesh and release tasks, each with a description. Tools pinned in `go.mod`. Dev container provided. `task run` uses a throwaway Herd home and seeded example data. AGENTS.md documents commands, architecture, conventions and the definition of done; CLAUDE.md imports it. CONTRIBUTING.md covers setup, TDD and plugins. | M0 | Done |
| QA-1 (new) | As a contributor, I want TDD to be the easy path, so every feature ships with tests that would catch it breaking. | Unit, contract, integration, TUI golden-file and end-to-end layers, each runnable alone via Task. One `Clock` interface used everywhere time matters, with a fake for tests. In-memory fakes for every contract. Real Git in integration tests. Fuzz targets for parsers. `-race` in CI. Coverage reported on each pull request; domain packages aim for 80%. Unit and integration tests run on Linux, macOS and Windows. | M0 | Done |
| LT-1 (new) | As a contributor, I want linting and formatting enforced the same way locally and in CI, so reviews are about design, not style. | golangci-lint config with govet, staticcheck, errcheck, gosec, revive, gofumpt, goimports and misspell (British). markdownlint, yamllint, hadolint and shellcheck. Opt-in lefthook pre-commit and pre-push hooks. CI fails on any lint error. | M0 | Done |
| RL-1 (new) | As a self-hoster, I want signed-off builds for my platform and a container image for my home lab, so installing Herd is boring. | goreleaser builds for macOS, Linux and Windows on amd64 and arm64, with checksums. Daemon container image built and used by the mesh tests. CI uploads snapshot archives; tagged releases feed the one-line installer. | M0 | Done |
| TK-1 | As a developer, I want to create and manage my own tasks directly in the tool, so it's my own planning tool and not just a view of activity in my repos and tools. | v1, core and always available. Tasks can be created, edited, linked to a project, repo, branch, plan or note, and moved through the same lifecycle as plans. Uses the shared item format. Human-created tasks are first-class and are never overwritten by automation. | M1 | Done |
| NT-1 | As a developer, I want to jot notes, loose or attached to a task, file or repo, so my own thinking sits alongside the plans and never gets lost. | v1, core and always available, with display toggles. You can create notes, and so can connected tools. A note has an optional parent (a directory, a file or a task), forming a lightweight hierarchy. A note with no parent is a free-floating capture. Uses the shared item format. Notes appear in the dashboard and are searchable. Toggles cover showing notes, nesting under parents, free-floating notes and tool-written notes. | M1 | Done |
| KB-1 (updated) | As a developer, I want my work on a Todo, Doing, Done board that clears stale items out of Doing on its own, so Doing only shows what I'm really working on. | v1, core and always available. Three columns mapped to lifecycle states, with Going cold and Parked in Todo (Parked hidden behind a toggle). Items can be dragged between columns. Each Doing item has a configurable timeout, with a global default and per-project or per-task overrides. When nothing happens on an item for that long, it moves back to Todo in the Going cold state with a breadcrumb, with a single gentle notice and one-tap undo. Herd's own writes never count as activity. Activity sources can be switched on or off. Tested with a fake clock. | M1 | Done |
| LC-1 (new) | As a developer, I want every task to have one clear state and a calm dashboard with a Today strip, so I can read where everything stands at a glance. | Eight lifecycle states with the transitions in this sketch, including reopen. Dashboard fits one screen. Each state has a colour and a glyph. Today strip shows at most three tasks: pinned, then Needs you, then most recently moving. Respects the current space and reduced-motion settings. | M1 | Done |
| GT-1 (new) | As a developer, I want Herd to read my repos and link commits, branches and pushes to the right task, so progress is tracked without logging anything. | Reads commits, branches, upstream status, worktrees and stashes with optional locks off. Never fetches unless switched on, never writes to a repo. Links events to tasks by the rules in Linking work to items. Unlinked work becomes a loose end. Integration-tested against real temp repos. | M1 | Done |
| MR-1 | As a developer, I want every git repo under my code folders found automatically, so I never have to register repos one by one. | v1, configurable, off by default. Scans one or more user-set parent paths, with ignore patterns and scan depth. The first scan records no tasks and shows one review screen. Picks up new repos and drops removed ones on rescan. Tracks commits, pushes, worktrees and stashes across all found repos, building on GT-1. | M1 | Done |
| HD-1 (updated) | As a developer, I want plans and config kept in a .herd folder in each repo, so they live with the code and can be versioned. | v1. The tool looks for a .herd folder at the root of each watched repo, including auto-discovered repos. Plan files and config files are read from it, in the shared item format. Repo config overrides machine-level defaults. Herd never creates a .herd folder without asking, and never writes auto-recorded or private items into one. Committing or ignoring .herd is documented as the user's choice. Changes to .herd files, including ones from git pull, show up without a restart. | M1 | Done |
| SP-1 | As an engineer with several areas of work and life, I want to tag projects, notes and other items to one or more spaces, so I can focus on one area without the others leaking in. | v1, core and always available. Spaces are user-defined (for example Work, Personal, Org A, Org B). Projects, repos, plans, tasks and notes can be tagged to one or many spaces. Tags inherit from a project or parent folder unless overridden. Folder-to-space mapping in config auto-tags discovered repos and auto-recorded tasks. The board, Today strip, nudges, graph, search and Friday recap filter to the current space, with an All view. Stored as a spaces list in YAML front matter and .herd/config.yaml. | M1 | Done |
| TU-1 | As a developer, I want a Go terminal UI, so I can run the whole tool from the terminal. | v1, ships with the core. Written in Go. Covers the Kanban board, Today strip, plan inbox, notes, loose ends and nudges. Fully keyboard-driven. Works on macOS, Linux and Windows. Rendering covered by golden-file tests. | M1 | Done |
| SN-1 | As a developer, I want Herd to run fully on one machine, so I can use it without setting up a mesh or other nodes. | v1, core. A single daemon with the Go TUI and optional web UI covers every feature except those that compare machines (cross-machine divergence and duplicate repo detection). The mesh is opt-in and off by default. | M1 | Done |
| SE-1 (new) | As a developer, I want to search everything Herd knows, so I can find that note or half-finished idea in seconds. | Full-text search over titles, bodies and tags of tasks, plans and notes, using the SQLite index. Filters by space, state, repo and type. Available in the TUI and web UI. | M1 | Done |
| AT-1 (updated) | As a developer, I want Herd to record tasks for things I did without writing them down, such as starting work on a branch, so my picture of what I'm doing stays complete. | v1, configurable, off by default. Rule-based detection by default; an optional local LLM (for example through Ollama) only improves titles and summaries. Nothing is sent to the cloud. Triggers include a new branch with no matching task, a plan written in another tool, and a push with no task behind it. Repo discovery never creates tasks. Matches against existing tasks before creating one. Remembers dismissals. Batches several detections into one card. Auto-created tasks are clearly marked, live in ~/.herd until kept, and can be kept, edited or dismissed in one tap. Never duplicates or overwrites a human-written task. | M2 | Done (the plan-in-another-tool trigger came with AI-1; LLM titles not built) |
| NG-1 (new) | As a developer, I want gentle nudges and a daily digest, so things that need me surface one at a time without a pile of notifications. | One nudge on screen at a time, ordered Needs you then Going cold. Keep, park or drop in one tap. Snooze for a day, a week or until a date. Quiet hours, including per space. A daily three-line digest at a chosen time. Parked, done and dropped items never nudge. Tested with a fake clock. | M2 | Done |
| SR-1 (updated) | As a developer, I want a short recap of where I left off when I return to a task, so I can resume straight away. | v1, configurable, off by default. One Pick up where I left off view per task: breadcrumb, branch, last commits, uncommitted changes, last note, and the last prompt from a linked AI session if that connector is on. Works with no AI tools. | M2 | Done |
| GW-1 | As a developer, I want forgotten git worktrees and old stashes flagged as loose ends, so half-finished work doesn't vanish. | v1, configurable, off by default. Builds on GT-1. Detects worktrees with no activity past a threshold, merged or stale worktrees, stashes older than a configurable age, and unpushed commits. Shows them as loose ends in the dashboard and the Friday recap. Read-only, so it never deletes or prunes anything. | M2 | Done |
| FR-1 | As a developer, I want a Friday recap I can group by project, day or AI tool, so I can see my week at a glance. | Recap view switches between project, day and AI tool groupings. Shows plans moved, done, loose ends, lines added and removed, and tokens. Leads with wins. Exports as Markdown. | M2 | Done |
| QC-1 (updated) | As a developer, I want a quick-capture inbox for half-thoughts, so ideas don't get lost before they're real plans. | v1, configurable, off by default. A capture is a note with no parent. Capture takes one action, with no required fields, from the TUI, the web UI or `herd capture`. Items can be promoted to a task, filed under a parent, or cleared. | M2 | Done |
| TB-1 | As a developer, I want to put a time box on a task with a visible countdown, so I don't lose hours to one thing. | v1, configurable, off by default. Time box can be set per task. Countdown is visible while it runs. A running box holds other nudges. When time's up, a gentle prompt offers keep going, park or stop, landing after the next file save within a short grace period. The timer can be paused, extended or cancelled. | M2 | Done |
| FS-1 (updated) | As a developer, I want the tool to notice when I finish saving a file, so nudges snooze while I'm working and land after a natural break. | Optional module, off by default and configurable. Uses a Go file-watching library over FSEvents, inotify and ReadDirectoryChangesW. Emits a save event on modify-close and on atomic rename-over saves, not on raw writes. Ignores Herd's own writes. Watched folders, ignore patterns and debounce are configurable. Never reads file contents. Tested on macOS, Linux and Windows. | M2 | Done |
| WU-1 | As a developer, I want an optional web UI with live updates that works on my phone and desktop, so I can glance at my work from anywhere in the mesh. | v1, optional and off by default. Binds to localhost unless configured otherwise. Any mesh node can host it, and enabling it doesn't change that node's mesh setup. Updates in real time as state changes anywhere in the mesh. Simple layout with small, quick animations that respect reduced motion. Responsive across phone and desktop. | M3 | Done |
| HO-1 | As a developer, I want to send a consolidated plan from the plan inbox or graph view to another tool, such as my editor or an AI tool like Codex, so I can carry on there without copying and pasting. | Send to tool button in the plan inbox and graph view. Exports the plan in the shared item format. Built-in clipboard, file and editor targets. Each other tool has one thin import adapter that reads that format. No tool-specific sender. | M3 | Done |
| MC-1 (new) | As a developer, I want other tools to report their plans into Herd through MCP, so plans made anywhere end up in one place. | Herd exposes a small local MCP server as a Source plugin. Tools can create or update plans and notes, always marked with the tool as author. Never overwrites a human-written item. Local only by default. | M3 | Done |
| AI-1 (new) | As a developer who uses AI tools, I want Herd to notice plans, activity and token use in those tools, so AI work shows up next to everything else. | Optional Source plugins for Claude Code, Codex CLI and Cursor, each checked against what the tool actually exposes. Keeps metadata, plan text and token counts, never full transcripts. Each can be switched off. | M3 | Done |
| GH-1 (new) | As a developer, I want merge requests and reviews that wait on me to show as Needs you, so I don't miss them. | Optional Source plugins for GitLab and GitHub, using a token you provide. Read-only. Off by default. Polling interval configurable. | M3 | Done |
| TS-1 (updated) | As a developer, I want to see lines added and removed, and my AI token spend rolled up into one number if I use AI tools, so I can see what my work and spend produced. | Configurable, off by default. Lines added and lines removed tracked. Token spend, for people who use AI tools, tracked per tool and rolled up into one total. Lines are attributed to a tool only by co-author trailer or a linked session, and labelled approximate. No targets or streaks. A basic tracking element on the dashboard shows all three. | M3 | Done |
| PM-1 (updated) | As a self-hoster, I want a Prometheus exporter plugin, so I can chart my code churn, nudges, plans, sessions and token spend in Grafana. | v1 plugin, off by default and configurable. Implements the Sink contract and ships as a single binary dropped into a plugin slot, running out of process like every plugin. Listens on localhost by default. Exposes /metrics with lines added, lines removed, nudge counts, item counts by state, loose ends, session activity and token spend. | M3 | Done |
| PG-1 | As a developer, I want each plan to appear as one item in the graphs, with who created it, so I see plans rather than a scatter of sessions. | v1. Each task is a single node in the graph view and every chart, with its sessions, edits and hand-offs folded in. Each node lists its creator (a person, or a named tool such as an AI agent) and anyone else who worked on it. A filter shows human-created plans, tool-created plans, or both. | M3 | Done (teammates read from Git not built) |
| MX-1 (new) | As a contributor, I want a Docker test mesh, so I can test syncing, divergence and partitions on one machine and in CI. | `task test:e2e` brings up a Compose fleet (a cert maker, a bare Git remote, three Herd nodes and a seeder), runs Go end-to-end tests against each node's local API, and tears down. Covers sync, nudge state, duplicate and diverged repos, a network partition with edits on both sides, and a node restart. mTLS by default, with a WireGuard profile. Uses the release container image. `task mesh:up`, `mesh:down`, `mesh:logs` and `mesh:partition` for hands-on poking. | M4 | Done |
| TR-1 | As a self-hoster, I want mesh traffic to run over transport I already trust, so my machines talk securely without Herd maintaining its own encryption. | v1, only when the mesh is on. Mesh traffic runs over WireGuard or Tailscale, or mTLS when there's no tailnet. Herd does no custom encryption. Transport sits behind the transport plugin contract, so a crypto layer could be added later. Covered by MX-1. | M4 | Done |
| SY-1 (new) | As a developer with more than one machine, I want my ~/.herd items and nudge state to sync between my machines, so I see the same picture everywhere. | Syncs ~/.herd items, nudge and snooze state, and repo state reports between listed peers. Never syncs repo .herd folders (Git does that) or machine config. Front-matter conflicts resolve last-writer-wins by hybrid logical clock. Concurrent body edits keep both versions and show a pick-or-merge card. Covered by MX-1. | M4 | Done |
| XM-1 (updated) | As a developer who works on more than one machine, I want to know when the same repo has diverged between them, so I can reconcile it before it gets painful. | v1, configurable, off by default. Needs the mesh. Builds on MR-1 and the commits-and-pushes rule. Matches the same repo across machines and locations by remote URL. Each machine's Herd daemon reports branch heads and unpushed commits over the mesh. Detects branches that have diverged across locations. Shows divergence as a loose end or warning on the dashboard and in the Friday recap. Optionally suggests which machine is ahead. Never changes any repo. | M4 | Done |
| DR-1 | As a developer, I want to know when the same repo is active on more than one machine, and whether those copies have drifted apart, so I don't end up with two histories to untangle. | v1, configurable, off by default. Builds on the mesh daemons and XM-1. Detects the same repo, by remote URL or path, checked out or active on more than one machine at once. Shows one combined dashboard warning listing the machines involved. Where copies have diverged (different commits or unpushed work), the same warning shows which machine is ahead or behind. Never changes any repo. | M4 | Done |
| CR-1 | As a self-hoster, I want pluggable crypto adapters, so traffic between parts of the tool is encrypted and future-proof. | Deferred from v1 on 14 Dec 2026, replaced by TR-1. Was: Noise is the default adapter, libsodium is the fallback, and ML-KEM is the post-quantum option, chosen in config. Could come back later through the transport seam. | Later | Deferred |

## README prompt for your coding agent

_Added 14 Dec 2026. Updated in this revision with the decisions made on 14 Dec 2026. A README written from this prompt is in `README.md` next to this file._

Everything the agent needs to write a README that's clear, friendly and a bit funny, without inventing stats or install commands.

````markdown
You're writing the README.md for Herd, an open-source project. Write it in Markdown at the repo root. Make it clear, friendly and genuinely a bit funny, in the style of the best self-hosted project READMEs: a centred hero, a few static badges, a screenshot slot, a scannable feature list, a quick start, and a short "why".

WHAT HERD IS
Herd is a self-hosted, local-first project and planning tool for engineers. Tagline: "Herd your projects before they scatter."
Why it exists: to let you switch between projects faster and stop losing work or focus. Engineers juggle repos, branches, half-finished ideas and interruptions. A meeting lands, you switch branches, and what you were doing falls out of your head. Herd remembers what you started, where it got to and what you finished, so you can pick up where you left off.
Herd is for everyone. It works the same whether or not you use AI tools.

STATUS (must be obvious at the top)
Herd is at the design stage. Nothing is built yet. Every feature is planned. Put a clear status banner under the hero and say "planned" honestly.

ORIGIN NOTE (one or two light lines, in "Why")
First person, unnamed: "I built Herd because..." The author has suspected ADHD and kept opening repos and thinking "what was I doing here?". It's a fun origin story, not the target audience. No medical claims, and no jokes at anyone's expense.

CONCEPTS IN 30 SECONDS
A short glossary: space, project, repo, task, plan (a task with a written plan), note, capture (a note with no parent), loose end, nudge.

KEY FEATURES (describe each in a line or two)
- Kanban board with Todo, Doing and Done. Items in Doing time out after a configurable idle period and go back to Todo on their own, with a breadcrumb of where you got to, one gentle notice and a one-tap undo. Doing never fills up with stale work.
- Your own tasks and notes, written by hand. Human-written items are first-class and never overwritten by automation. Notes can hang off a directory, file, repo or task, or float free.
- Auto-recorded tasks: rule-based detection notices things you did without writing them down (a branch with no task, a push with no task) and records a task, clearly marked so you can keep, edit or dismiss it. An optional local LLM can write nicer titles. Nothing goes to the cloud.
- Plan lifecycle: Captured, Planned, Moving, Needs you, Going cold, Parked, Done, Dropped. Parking and dropping count as good outcomes, not failures.
- Gentle nudges: one at a time, snoozable, questions not alarms, plus a short daily digest at a time you choose.
- Pick up where you left off: a short recap of the branch, last commits, last note and breadcrumb.
- Loose ends: forgotten worktrees, old stashes and unpushed commits, flagged but never touched.
- Spaces: tag projects, repos, plans, tasks and notes to areas like Work, Personal or different orgs, and see only one area at a time.
- The .herd folder in each repo: plans, notes and repo config as plain Markdown with YAML front matter that you can read, diff and commit, or gitignore. Your choice, per repo.
- Go TUI as the main, keyboard-driven interface, plus an optional web UI with live updates that works on phone and desktop.
- Single node by default: one daemon on one machine does everything. The mesh is opt-in peer-to-peer sync between your own machines, running over transport you already trust (WireGuard, Tailscale, or mTLS when there's no tailnet). Herd doesn't roll its own crypto. The mesh powers cross-machine repo divergence and duplicate-repo detection.
- Plugins, interfaces first: four versioned contracts (Source, Sink, Storage, Transport) with capability negotiation. Plugins are Go binaries in a plugin slot and run out of process over a small RPC, because Go's built-in plugin package doesn't work on Windows. Core features use the same API as everyone else.
- Optional modules, off by default: file-save detection, time-boxing, quick-capture inbox, worktree and stash tracking, multi-repo auto-discovery, Send to tool plan hand-off (sends a plan to your editor, clipboard, a file or another tool), code churn tracking with optional AI token spend (tokens used per AI tool, rolled into one number), and a Prometheus exporter plugin.
- Friday recap: a calm weekly look back, grouped by project, day or AI tool, that leads with wins.

PRIVACY (state it plainly, near the top)
Zero telemetry. No accounts. Never phones home. Your data stays on your machines.

SUGGESTED STRUCTURE
1. Hero: name, tagline, one-sentence pitch, a few static badges (status, licence TBD, telemetry: none), screenshot placeholder.
2. Status banner.
3. Why Herd: the problem, the goal (faster switching, less lost work or focus) and the origin note.
4. Features: a scannable list based on the list above, each marked planned.
5. Concepts in 30 seconds.
6. Quick start: install, start the daemon, open the TUI, plus a Docker Compose example for a home-lab node. Use placeholder commands and label them clearly, for example "# placeholder, real commands TBD" above each block.
7. Configuration: a short example of ~/.herd/config.yaml and .herd/config.yaml (timeouts, module switches, ignore patterns, spaces), labelled as an example with field names still subject to change.
8. Privacy and single node, plus the optional mesh.
9. Why not Jira, Linear, Taskwarrior or Obsidian? Two or three respectful lines on what Herd does differently. No digs, no comparative claims.
10. What Herd is not.
11. Plugins: the four contracts and how a plugin is loaded. Mark interface names and methods as proposals.
12. Roadmap: the milestones M0 to M4.
13. Contributing: a friendly welcome, the Taskfile commands, TDD, and that coding agents should read AGENTS.md. Placeholder links.
14. FAQ: three or four likely questions, answered only from facts here.
15. Licence: "Licence: TBD" placeholder.

TONE RULES
- Dry and witty, never cringe. One understated joke or herding line per section at most. Reference sections (config, plugins) stay plain.
- Inclusive: written for everyone, and never makes fun of anyone or any condition.
- Plain words, short sentences, and features explained by what they save you.
- Emoji sparingly, a handful at most in the whole README.
- British spelling (colour, licence, organise).

HARD RULES
- Don't invent benchmarks, user counts, stars, testimonials, stats or performance numbers.
- Don't invent install commands, URLs, package names or a licence. Use clearly marked placeholders.
- Don't claim features beyond the list above. Everything is planned; say so.
- No comparative claims about other tools ("faster than X").
````

## Decisions and changelog

| Date | Decision | Reason |
| --- | --- | --- |
| 14 Dec 2026 | Remove the swappable crypto adapters (Noise, libsodium, ML-KEM) from v1 and defer them. Mesh traffic runs over WireGuard, Tailscale, or mTLS when there's no tailnet. Herd does no custom encryption, and keeps a transport seam so a crypto layer could come back. | Less to maintain and better security. Build on transport people already trust and let that ecosystem handle encryption. |
| 14 Dec 2026 | Plugins are interfaces-first: source, sink, storage and transport contracts, each versioned with capability negotiation, settled before features. Plugins run out of process over a small RPC, and core features use the same API. | A pluggable system needs its abstractions ironed out first. Go's built-in plugin package doesn't work on Windows. |
| 14 Dec 2026 | Herd is for everyone, not only people with ADHD. The core purpose is switching between projects faster and losing less work or focus. The author's suspected ADHD is a light origin note, not the target audience. | The author didn't want to limit it to people with ADHD. The problem it solves is common to anyone juggling projects. |
| 14 Dec 2026 | Herd is single node by default. The mesh is opt-in peer-to-peer sync between your own machines. | Herd shouldn't read as a distributed system you have to run. It runs fully on one machine. |
| 14 Dec 2026 | Auto-recording is rule-based by default, with an optional local LLM for nicer titles and summaries. | Keeps "works the same without AI" true, and needs no special hardware. |
| 14 Dec 2026 | An item that times out of Doing goes back to Todo, with a breadcrumb of where it got to. | Simple, and nothing counts as finished that isn't. |
| 14 Dec 2026 | Committing or ignoring a repo's .herd folder is the user's choice per repo, and the README documents both. | Sharing plans and keeping notes private are both valid. |
| 14 Dec 2026 | Zero telemetry, no accounts, never phones home, stated plainly in the README. | It's true by design and it's a selling point. |
| 14 Dec 2026 | README origin note is first person and unnamed. README includes a respectful "Why not Jira, Linear, Taskwarrior or Obsidian?" section with no digs. Keep the name Herd with no disambiguation line. | Personal but private; readers will ask the comparison question; the name stays. |
| 14 Dec 2026 | Add TDD and unit tests from the first commit, linting, a dev setup for humans and coding agents, a Taskfile for common tasks, Docker for testing the mesh, and a self-hosted style README. | Requested by the author. A plugin-first, multi-platform, multi-machine tool needs a strong test harness from day one. |
| 14 Dec 2026 | The daemon's local API is JSON over HTTP on a Unix socket on every platform, Windows included (AF_UNIX, Windows 10 1803 and later), with changes streamed as server-sent events. No named pipe. | One transport to build and test everywhere; the web UI can reuse the same handlers. |
| 14 Dec 2026 | Plugins speak JSON-RPC (Go's net/rpc with the JSON codec) over their standard input and output, not HashiCorp go-plugin with gRPC. Herd does its own handshake cookie, version negotiation and checksum pinning. Transport plugins stay in-process until that contract settles. | No protobuf toolchain or extra dependency for contributors; JSON-RPC is easy to speak from other languages later; the features go-plugin adds are small to do directly. Supersedes the recommendation in Open questions. |
| 14 Dec 2026 | File-save detection uses fsnotify (kqueue on macOS, inotify on Linux, ReadDirectoryChangesW on Windows). A save is a write followed by a quiet debounce, or a file created by an atomic rename-over; editors' temp files that are gone by then don't count. | No cgo, so Herd stays one static binary; modify-close isn't reported portably, so quiet-after-write stands in for it. Big trees are kept in check by ignore patterns. Supersedes the open question on the library. |
| 14 Dec 2026 | Auto-recording keys each detection by trigger, repo and branch (and commit, for pushes). A known key is never recorded again, kept or dismissed. Similar titles are words in common: the same words, or every word of a two-word-or-longer title. Repo focus no longer links work on one branch to a task linked to another. | Keeps dismissals permanent and duplicates out without a model. Without the repo-focus change, the first auto-recorded branch task would catch every later branch in the repo. |
| 14 Dec 2026 | The Friday recap covers Monday to Sunday in your time zone, built from two logs Herd keeps: work (commits, pushes and AI sessions, with lines and tokens) and every task's state changes, hand edits included. Plans moved counts tasks whose state changed; making a task isn't a move. Export is Markdown from `herd recap` or the API. | Activity alone only remembers the latest touch, which can't say what happened on Tuesday. |
| 14 Dec 2026 | One time box runs at a time. When it runs out, "keep going" starts another box of the same length, "park" parks the task (through Going cold, as the lifecycle requires) and "stop" ends the box and leaves the task where it is. A needs-you nudge offers keep, snooze or later, since Needs you can't be parked or dropped directly. | Keeps the lifecycle's transitions intact and the answers simple. |
| 14 Dec 2026 | Git hooks are plain scripts in `.githooks/`, switched on by `task setup`, instead of lefthook. Markdown, YAML and Dockerfile linting run in CI and through `task lint:docs` with Docker. | lefthook needs a newer Go than the project pins; plain hooks need nothing installed. |
| 14 Dec 2026 | Send to tool runs the clipboard and editor targets where you are (CLI, TUI, or the browser's clipboard in the web UI) and the file and plugin targets in the daemon. The file target never replaces a file and refuses a folder inside a watched repo unless it's under `.herd`. Plugin targets are named by their file in the plugin slot. The editor gets a temporary copy, so edits there don't change Herd's item. | The daemon has no terminal or clipboard. Herd never writes into your work. |
| 14 Dec 2026 | The MCP server is `herd mcp`, started by the tool over stdio and passing reports to the daemon's local API, rather than a plugin the daemon loads. It turns tool calls into the shared plan and item events and offers only report_plan and add_note. A report updates the same tool's item with the same key, or the same title when no key is given. If a person has edited that item since the tool's last report (checked against a checksum Herd keeps), their version stays and the update is saved as a note under it. | MCP tools start their servers themselves, and stdio means nothing listens. Keeps "never overwrites a human-written item" true even for items a tool created. |
| 14 Dec 2026 | The AI tool sources read the files each tool already writes, checked against real files: Claude Code's project logs (plans from ExitPlanMode), Codex CLI's session rollouts (Plan items and update_plan checklists) and Cursor's chat database, opened read-only (chat todo lists). Token counts leave out cache reads. Cursor keeps no token counts on disk, so its sessions carry lines changed only. On first sight a source looks back one week. A plan seen in a tool becomes an auto-recorded task, updated as the plan changes, and stays gone once dismissed. A session that links to no task becomes a loose end. | Nothing to install in the tools; reading is cheap and private. Cache reads would swamp the figures without meaning more work. A week of backfill fills the first recap without importing years of history. |
| 14 Dec 2026 | The GitHub and GitLab sources are built in, like the AI tool sources, rather than separate plugins. GitHub is asked for open, non-draft pull requests with your review requested (yourself or a team); GitLab for open, non-draft merge requests listing you as reviewer, which stay until merged, closed or you're taken off. Each becomes an auto-recorded task in Needs you, authored by the host, and moves to Done when it stops waiting and back when you're asked again. Herd never revives one you dropped or dismissed. The token is read from an environment variable named in config, never stored. Polls every five minutes by default, at most once a minute. | Plugins would add a binary to install for two everyday hosts. GitLab's list API can't leave out merge requests you've already approved without a call per merge request. |
| 14 Dec 2026 | Code churn is two switches: `modules.churn` for lines and `modules.token_spend` for the token part. Lines come from commits only, not from AI sessions, so nothing is counted twice. A commit goes to a tool when its Co-Authored-By trailer names one (Claude, Codex, Cursor, Copilot, Aider, Gemini), or else to the nearest session of a tool on the same task (or the same repo, for a commit with no task) within 30 minutes either side. Everything else is "you". The recap's by-tool view credits commits the same way. The strip sits under Today on the board in the TUI and as a card in the web UI. | "During a linked session" needs a window, since sessions are seen in polls; 30 minutes keeps a long session's commits without catching the next morning's. |
| 14 Dec 2026 | The Prometheus exporter is `herd-prometheus`, a Sink plugin built from this repo and shipped in releases. With `metrics.enabled` on, the daemon sends enabled sinks a `metrics` notice every 15 seconds carrying a JSON snapshot. The plugin keeps the latest and serves it on `metrics.addr`, passed to it in `HERD_METRICS_ADDR`. Lines, tokens and session activity are all-time counters from the work log, so `rate()` works. Lines are left out while `modules.churn` is off, and tokens and sessions while `modules.token_spend` is off. Session activity counts polls that found new activity, not sessions. The daemon starts each enabled plugin once and keeps it only if a switched-on part of Herd uses its kind. | Sink was the contract already there; counters suit Prometheus better than week-to-date gauges. Starting each plugin once means the exporter never binds its port for a hand-off check. |
| 14 Dec 2026 | The plan graph shows every task that isn't done or dropped as one node, grouped by its repo, with its notes beside it. A node's creator comes from the item's author: you, or the tool named in `tool:<name>`. Who else worked on it comes from its notes' authors, its commits (you, or the tool the commit is credited to), its sessions' tools and tools' reports. Hand-offs are counted, not listed as workers. The graph is in the web UI (the Graph button, with Send to tool on each plan) and `herd graph`; the TUI's Plans screen already lists who made each plan. Teammates read from Git history of a shared `.herd` folder aren't built yet. | Hand-off targets receive a plan, they don't work on it here. Reading teammates needs Git history of `.herd` files, which fits with the mesh work. |
| 14 Dec 2026 | The mesh's mTLS uses a small private CA (ed25519, TLS 1.3, both sides verify) kept in `~/.herd/mesh`. `herd mesh init <name>` makes it; `herd mesh invite <name> <dir>` writes a new machine's certificate and key, never the CA key, to a folder you copy over yourself; `herd mesh join <dir>` installs it. Certificates last a year and are renewed by inviting the machine again, not on a timer. `transport: plain` is plain TCP for WireGuard or Tailscale. | Files need no listening enrolment service and no code to type in, and you already have a way to copy files between your machines. |
| 14 Dec 2026 | Sync is pull-based HTTP over the transport: each daemon asks each peer for its changes since the last sequence number it saw, every 30 seconds by default, and nobody pushes. A ledger in the state database keeps each item's clock stamp, the agreed body and a change sequence. Front matter is last-writer-wins per item, by hybrid logical clock, not per field. Each copy remembers the bodies it descends from (up to 64). A body that descends from the other copy's wins; otherwise both machines edited while apart, the later stamp wins and the other body is kept as a conflict to settle. The lineage is what stops an edit vanishing when a third machine passes it on, or when the winner's merge reaches the loser; one agreed body per machine wasn't enough. An edit outlives a delete. Nudge marks merge by keeping the later of each field. | Pulling means a machine that was asleep or cut off catches up by itself, and per-item stamps keep the ledger small. Field-level merging can wait until someone needs it. |
| 14 Dec 2026 | Divergence and duplicate repos both need the mesh. Each daemon reports its repos (remote, path, up to 50 branches with recent heads and unpushed counts) over the mesh, using read-only git. Copies match by normalised remote, or by path when there is no remote. A copy is ahead when its recent history holds every other copy's head; otherwise the copies have diverged. `modules.duplicate_repos` shows every repo on more than one machine; `modules.divergence` only those that differ. Duplicates count across machines, not two clones on one machine. Warnings show in `herd drift`, the web UI, the TUI and the current week's recap. | One report serves both stories, and nothing needs to reach a Git host or touch a repo. |
| 14 Dec 2026 | The Docker test mesh builds every node's certs with Herd's own `herd mesh init`, `invite` and `join`, seeds a bare Git remote with one commit, and clones it onto three nodes that keep their homes in slices of one volume. The WireGuard profile is an override file: each node shares the network of a sidecar running kernel WireGuard, and Herd uses `transport: plain` across the tunnel. `WG=1` picks it, from the environment, for `task test:e2e` and the `mesh:*` tasks; `task test:e2e:wireguard` runs it. | The tests exercise the same commands a person would run, and both transports run the same tests. |
| 16 Dec 2026 | The web UI was rebuilt around the keyboard. It loads everything it shows with one `GET /v1/snapshot` per change, redraws in place so focus, scroll and half-typed text survive live updates, and uses the TUI's keys, driven from one table that also feeds a command palette (⌘K or /) and the keys help. Cards and rows take focus, dialogs keep and return it, results are announced to screen readers, and confirmations happen in the page. Cards can be dragged between columns (KB-1), and parking asks for an optional return date. The Graph button is now the Plans view, and plans there are copied as Markdown or by path rather than sent to a tool; `herd send` still does that. | The old page rebuilt itself on every event and couldn't be driven from the keyboard. One request per change keeps it fast, and one keymap keeps the TUI and the web UI the same to learn. |
| 16 Dec 2026 | Herd acts on the Git work it records. A commit or push linked by a sure rule (trailer, branch link, branch name, worktree; not repo focus, saves or sessions) moves a Captured, Planned or Going cold task to Moving, with one item.started notice and one-tap undo. Parked tasks come back to Moving on their return date. Sweep breadcrumbs name the branch, last commit, uncommitted files and latest note, and Herd only refreshes breadcrumbs it wrote itself. A task in a repo's `.herd` folder belongs to that repo for linking. A tool's plan on a branch an open task already owns becomes the tool's note under it. Unpushed commits and quiet worktrees on an open task's branch aren't loose ends. `herd add` in a repo links its repo and branch (never main, master or trunk; `--here=false` opts out), and `herd resume` with no task picks the one for the repo and branch you're in. | Removes the bookkeeping of moving tasks by hand while keeping a person's words and choices first. Guesses only count as activity, so a wrong guess never moves anything. |
| 16 Dec 2026 | A task moves to Done when its branch is merged. Each sweep reads the task's repo with read-only Git and local refs only (never fetching): the linked branch must exist locally, not be named main, master, trunk or develop, be contained in the repo's trunk (a local main, else master, else trunk; never a guess from what is checked out), and its head must not be on the trunk's first-parent line, so a branch made from main with no work of its own never counts. Merges with a merge commit count however long ago they happened; fast-forward, squash and rebase merges aren't recognised. Only tasks the lifecycle lets go to Done move (today that is Moving); parked tasks never do. The move publishes one `item.finished` event (from, cause `merged`, repo, branch), writes the breadcrumb `merged into main` (or the trunk's name) only over an empty or Herd-written one, and can be undone once like a sweep. Herd remembers the branch head it acted on, so after an undo or a reopen the same merge never moves the task again; new work merged later does. It is off when commits are switched off as an activity source. | The board said merged work lands in Done; this makes it so without fighting the person. The first-parent rule tells real merged work from a branch that never left main using Git alone, so it also works for merges Herd didn't see happen. |

| Date | Change | Details |
| --- | --- | --- |
| 14 Dec 2026 | Changes from a friend's review | Encryption: crypto adapters section replaced by Optional mesh and transport, old adapters kept as deferred, story CR-1 deferred and TR-1 added, duplicate repo caption updated. Pluggability: plugin section rebuilt interfaces-first with four contracts, versioning, capability negotiation and out-of-process RPC, PL-1 updated and PL-2 added, Prometheus plugin text updated, plugin loading question answered and new questions added. Single node: summary and new Single node by default section, mesh section and web UI step updated, SN-1 added. |
| 14 Dec 2026 | Reframed for everyone, plus a README prompt | Retitled from Planning tool for ADHD brains to Herd: concept sketch, with the tagline Herd your projects before they scatter. Summary and problem statement now lead with switching projects faster and losing less work or focus. Added a light origin note about the author's suspected ADHD. Renamed ADHD-friendly design rules to Calm design rules. Added the README prompt for your coding agent section. |
| 14 Dec 2026 | Review and gap-filling revision | **Added:** goals and non-goals; principles; concepts glossary (a plan is a task with a written plan); auto-recording rules (first-run baseline, match before create, dismiss memory, batching, stored in ~/.herd); how the pieces run (one binary, local socket, user service); linking work to items; one shared item format with ULIDs; what the mesh syncs and how conflicts resolve; ~/.herd layout and private items; built-in hand-off targets; Engineering section (TDD layers, fake clock, contract test kit, linting, Taskfile, dev setup for humans and agents, Docker mesh harness, releases); release order M0 to M4; stories DM-1, DA-1, DX-1, QA-1, LT-1, RL-1, LC-1, GT-1, SE-1, NG-1, MC-1, AI-1, GH-1, MX-1, SY-1; README.md. **Fixed:** Going cold had no Kanban column; missing lifecycle transitions; the file-save module named a Rust crate in a Go project, and missed atomic saves and Herd's own writes; PM-1 said plugins could load in-process, which contradicts the out-of-process decision; XM-1 offered an SSH helper, now the mesh daemon; "time saved" claimed something nothing measures; lines per AI tool are now labelled approximate; the changelog table used the dashboard's column headings. **Changed:** going cold is blue, not red, and every state has a glyph; Session resume and Pick up where I left off merged; quick-capture items are notes with no parent; web UI binds to localhost; a teammate's repo dropped as a hand-off target for v1; personal names and the employer name removed from the plan, since it's meant to be open source. **Recorded** the decisions made on 14 Dec 2026 in the README discussion. |

## Open questions for discussion

### Leaning towards

- Local-first, read-only connectors to start
- An MCP server so other tools, AI tools included, can push plans in themselves (now story MC-1)
- Treat parking and dropping as wins

### Answered

- **Desktop app, menu-bar widget, or web page?** Go TUI plus optional web UI for v1. A menu-bar widget could come later as a plugin.
- **Keep personal and work items fully separate?** Spaces (SP-1), with per-space quiet hours.
- **How quiet counts as going cold, per plan or global?** Both: a global default with per-project and per-task overrides.
- **Helper daemon or marker file for divergence detection?** The Herd daemon on each machine, over the mesh (XM-1).
- **Plugin loading?** Separate processes over a small RPC (14 Dec 2026).
- **Doing timeout destination?** Back to Todo with a breadcrumb (14 Dec 2026).
- **Should .herd be committed or ignored?** Your choice per repo, documented (14 Dec 2026).

### Still to decide, with a recommendation

| Question | Stories | Recommendation |
| --- | --- | --- |
| Is "a plan is a task with a written plan attached" the right model, or should plans be a separate item type? | DM-1, TK-1 | One item type. Two types would need two boards, two lifecycles and rules for how they relate. |
| Should the Doing timeout and the Going cold threshold be one clock? | KB-1, NG-1 | Yes. Doing timeout moves the item to Going cold in Todo; a second, longer quiet period triggers one keep, park or drop nudge. |
| Which RPC for plugins: gRPC as in HashiCorp go-plugin, or something lighter over stdin and stdout? | PL-1, PL-2, PM-1 | **Decided 14 Dec 2026: JSON-RPC over stdin and stdout; see Decisions.** Earlier recommendation: go-plugin with gRPC. It already handles the handshake, protocol version negotiation, health checks and checksum verification, and gRPC would even let plugins be written in other languages later. |
| How many contract versions does the core support at once, and for how long? | PL-1, PL-2 | Current and previous major version, with a deprecation warning for at least one minor release before dropping the old one. |
| Do plugins need a permission model? | PL-1 | For v1: explicit enable, declared capabilities shown at enable time, and checksum pinning. A real sandbox can wait. |
| Do Storage and Transport need to be pluggable in v1? | PL-2 | Defined and versioned in v1, with one built-in implementation each. Open them to outside plugins once the contracts have settled. |
| Which Go file-watching library: rjeczalik/notify or fsnotify, and are per-OS fallbacks needed? | FS-1 | **Decided 14 Dec 2026: fsnotify; see Decisions.** Earlier note: spike both in M2. Check maintenance status of rjeczalik/notify, and whether fsnotify's kqueue backend copes with large trees on macOS. Test atomic saves from common editors on all three OSes. |
| How does time-boxing interact with the activity-aware snooze? | TB-1, FS-1 | A running box holds other nudges; its end prompt waits for the next save within a short grace period; a save never extends the box. |
| How do notes and the quick-capture inbox relate? | NT-1, QC-1 | Merge: a capture is a note with no parent. |
| Which local model and runtime for the optional LLM, and how to avoid noisy or duplicate tasks? | AT-1 | Talk to any local runtime with an OpenAI-compatible or Ollama API, model chosen by the user. De-duplication is done by the rules (match before create, remember dismissals), not by the model. |
| How are mTLS certificates issued and rotated without a tailnet? | TR-1 | **Decided 14 Dec 2026: `herd mesh invite` and `join` with files; see Decisions.** Earlier note: a one-time code, rotation on a timer. |
| How does the web UI get live updates, and how is it secured for a phone on another network? | WU-1 | Server-sent events. Localhost by default; reach it over your tailnet, WireGuard or your own reverse proxy. |
| How to spot that a plan exists in each AI tool's logs? | AI-1 | **Decided 14 Dec 2026; see Decisions.** Claude Code: the ExitPlanMode tool call. Codex CLI: Plan items and update_plan calls. Cursor: a chat's todo list. |
| How are front-matter and body conflicts resolved when syncing? | SY-1 | **Decided 14 Dec 2026; see Decisions.** Last-writer-wins by hybrid logical clock, per item rather than per field; keep both versions and ask for body conflicts. |
| Should Herd ever run `git fetch` to see what's merged upstream? | GT-1, GW-1 | Off by default. An opt-in background fetch, clearly labelled, for people who want merged-branch detection to stay current. |

> **Status (16 Dec 2026):** Most of this plan is built and tested, but nothing is released. Where the code and this plan disagree, the Decisions table records why.
