# Herd UI, Help & Project Clarity Design

## Goal

Make every Herd surface (CLI, TUI, and Web UI) clearer, better grouped, and calmer to scan, with unmistakable project context on every task, plan, note, and loose end — showing the repo name and a small shortened path so you always know which project an item belongs to.

## Principles & Constraints

- **Calm design**: No red alarms, no guilt language, British spelling in user-facing copy and comments (`colour`, `licence`).
- **Read-only on watched repos**: Herd never mutates a watched repo outside `.herd/`.
- **Zero backend contract changes**: Every Web UI and TUI feature uses the existing `/v1/*` JSON API and `api.Client` endpoints.
- **TDD & deterministic tests**: No `time.Now` or `time.Sleep`; pass `clock.Clock` and configurable home directory where paths are shortened.

---

## Part 1: Shared Project Path & Grouping (`internal/display`) + CLI (`cmd/herd`)

### 1.1 `internal/display` Package

A small, pure package shared by `cmd/herd` and `internal/tui` (with identical rules mirrored in `internal/web/static/app.js`):

- `ShortPath(raw, home string) string`
  - Cleans leading/trailing whitespace. Returns `""` for empty input.
  - When `home != ""` and `raw` equals `home` or starts with `home + "/"` (or OS path separator), replaces the prefix with `~`.
  - Leaves non-filesystem references (such as git URLs or bare names like `gantry-ops`) intact.
- `ProjectName(raw string) string`
  - Returns the human-readable project name for `raw`:
    - Empty → `""`
    - Strips trailing `/` and `.git`.
    - For SCP-style git URLs (`git@host:org/repo.git`), takes the last `/` or `:` segment (`repo`).
    - For file paths (`/Users/cj/code/gantry`), takes `filepath.Base` (`gantry`).
- `FitPath(path string, maxW int) string`
  - Fits `path` into `maxW` display cells by **left-truncating** so the trailing project folder name stays visible:
    - If `len` (in display cells) ≤ `maxW`, returns `path`.
    - Prefers breaking on `/` boundaries from the right (`…/code/gantry`, `…/gantry`).
    - Falls back to `…` + rightmost `maxW-1` runes if the final segment alone exceeds `maxW`.
- `Group[T]` and `GroupByProject[T](items []T, repoOf func(T) string) []Group[T]`
  - `Group[T]` holds `Name string`, `Path string`, and `Items []T`.
  - Groups items by canonical repo string (`strings.TrimRight(strings.TrimSpace(repo), "/")`).
  - Preserves first-seen order across linked project groups (so activity-sorted inputs keep the most recently active project first).
  - Places all unlinked items (`repo == ""`) last in one group with `Name: "General"`, `Path: ""`.
- `ItemRepo(it api.Item, parentByID map[string]api.Item) string` (or a pure helper taking a lookup function `func(parentID string) string`)
  - Returns `it.Links["repo"]` if non-empty; otherwise, if `it.Parent != ""`, inherits the parent task's `Links["repo"]`.

### 1.2 CLI Help (`cmd/herd/main.go`)

- Every `command` entry gains a `group` and optional `detail` / flag-help hook:
  1. **Board & Views**: `tui`, `board`, `today`, `ls`, `show`, `search`, `graph`
  2. **Tasks & Workflow**: `add`, `edit`, `move`, `undo`, `drop`, `link`, `resume`, `timebox`, `send`
  3. **Capture & Notes**: `capture`, `inbox`, `promote`, `file`, `clear`
  4. **Review & Activity**: `nudge`, `digest`, `recap`, `loose`, `auto`, `repos`
  5. **Sync & Machines**: `mesh`, `drift`
  6. **Daemon & Setup**: `daemon`, `status`, `service`, `rescan`, `plugins`, `states`, `mcp`, `version`
- `herd`, `herd help`, `herd -h`, `herd --help`:
  - Prints intro line, `Usage: herd [--home dir] <command> [args]`, then each group with its header and command summaries aligned using the format string `"  %-9s %s"`, followed by a short footer:
    - `Items are referred to by their id or its last few characters.`
    - `Run 'herd help <command>' for flags and usage.`
- `herd help <command>` and `herd <command> -h` / `--help`:
  - Prints the command's summary, `Usage: herd <name> <args>`, and any command flags (when the command defines flags via a reusable flag-set builder or descriptive options block) to `stdout` and exits `0`.
  - Unknown command in `herd help <bogus>` prints an error to `stderr` and exits `2`.

### 1.3 CLI List & Board Formatting (`cmd/herd/cli.go`, `cmd/herd/board.go`)

- Helper `userHome()` resolves `os.UserHomeDir()` (empty string on error) for shortening paths with `display.ShortPath`.
- **`herd board`**:
  - `TODAY`: each indented line includes the shortened repo path when linked (`! ab12  Price tracker spike  ~/code/tracker`).
  - `TODO`, `DOING`, `DONE`: when any entry in a column has a repo link, entries are grouped under indented headings (`<name>  <short-path>` or `General` for unlinked entries). When no entry in the column has a repo link, entries print flat as before without a redundant `General` heading.
- **`herd today`**:
  - Appends shortened repo path when linked: `! ab12  Price tracker spike  (Needs you)  ~/code/tracker`.
- **`herd ls`, `herd search`, `herd inbox`**:
  - Multi-item listing uses `printGroupedRows`: when at least one item has a repo path, prints project headers (`<name>  <short-path>` / `General`) with rows beneath; each item line starts with `<short_id>` so existing callers parsing the first field keep working.
  - Single-item output from mutation commands (`add`, `edit`, `link`, `move`, `drop`, `undo`, `promote`, `file`, `capture`) stays single-line with `<short_id>` first and includes shortened repo path if linked.

---

## Part 2: TUI Tidy-Up & Reformat (`internal/tui`)

### 2.1 Configuration

- `tui.Options` adds `Home string`: if empty, `New` fills it from `os.UserHomeDir()`. Tests can set a fixed `Home` (e.g. `"/Users/dev"`) for deterministic golden output.

### 2.2 Board Screen

- **Columns grouped by project**:
  - `m.columns()` returns `[3][]api.BoardEntry` ordered by `display.GroupByProject` (most recently active project first, unlinked `General` last) so `j`/`k` cursor movement always walks visually top-to-bottom with zero jumps.
  - Each column renders project headers when at least one task in that column has a repo link:
    - Linked group header: `bold/normal <name>` + `" "` + `faint(display.FitPath(shortPath, remainingWidth))`.
    - Unlinked group header: `faint("General")`.
  - Each task line sits under its header (`" "` or `"›"` cursor prefix, glyph, truncated title, faint `auto` + age).
  - Column scrolling works on rendered visual lines (tracking the visual row index of the selected task and keeping its project header visible when scrolled).
- **Today strip**:
  - Shows each task's glyph, title, and faint shortened path when linked (fitting cleanly in terminal width).
- **Visual separator**:
  - A subtle faint horizontal rule (`─`) between the header/context block (`Today`, optional `This week`, `Across machines`, `Watching`) and the three board columns.

### 2.3 List Screens & Viewport Scrolling

Replace the non-scrolling `window(out, height)` with a cursor-aware `scrollWindow(lines []string, cursorLine, headerLine, height int) []string` that keeps the selected item (and its group header when adjacent) inside the viewport on every screen:

- **Plans (`2`)**: Grouped by project (`name  short-path`), rows show glyph, title, optional faint branch, author (`by …`), and age. `m.plans()` returns items in grouped display order so `sel` matches visual order.
- **Notes (`3`)**: Inbox first (free-floating notes, showing faint repo path if linked), followed by parent task sections whose header includes the parent task's shortened repo path (`▶ Gantry ops API skeleton  ~/code/gantry`).
- **Loose ends (`4`)**: Grouped by project (`name  short-path`), rows show branch, subject, event/leftover description, and age — eliminating right-truncated repeated paths. `m.looseOrder()` keeps `sel` aligned with grouped order.
- **Noticed (`5`)**: Grouped by project (`name  short-path`), rows show glyph, title, and branch. `m.auto()` returns items in grouped order.
- **Search (`/`)**: Grouped by project (`name  short-path`), rows show glyph/note mark, title, and short ID. `m.searchOrder()` aligns `sel` with display order.
- **Resume overlay (`r`)**: Displays `Project  <short-path>` when `r.Repo != ""` and shortens `Worktree` with `~`.

### 2.4 Grouped `?` Help Screen

- Fits completely inside **80×24** (18 body lines available) with zero clipping.
- Uses a **2-column grouped layout** when `m.width >= 76` (and a clean 1-column fallback when narrower):
  - Left column: **Navigate** + **Tasks & States**
  - Right column: **Review & Hand-off** + **Notes & Triage**
- Covers every active keybinding across Board, Plans, Notes, Loose ends, and Noticed.

---

## Part 3: Web UI UX & Full TUI Parity (`internal/web`)

Remains three embedded static files (`index.html`, `app.css`, `app.js`), zero build step, strict CSP (`default-src 'self'`), light/dark calm palette, responsive desktop + phone layout.

### 3.1 Header & Navigation

- Brand `herd` + top-level view tabs (persisted in `localStorage`):
  - `Board`, `Graph`, `Notes`, `Loose ends` (live count badge), `Noticed` (live count badge), `Recap`
- Live **Timebox pill** in the header whenever a timebox is active (running or paused): `⏱ 18:42 <title>` with quick **Pause/Resume** and **Cancel** buttons, counting down locally every second and syncing with `/v1/timeboxes` on events.
- **Global search input** (`/` focuses, `Esc` clears): queries `/v1/search?q=...` (debounced) and renders a clean project-grouped Search overlay/panel with clickable results.
- **Show parked** toggle (`?parked=1` passed to `/v1/board`, persisted in `localStorage`).
- **Space selector** + **Live connection indicator** (`●` with accessible title).

### 3.2 Project Path Formatting & Grouping in JS

Mirrors `internal/display`:

- `shortPath(raw)`: replaces leading `/Users/<user>/` or `/home/<user>/` with `~/`.
- `projectName(raw)`: last path segment (stripping trailing `/` and `.git`).
- `groupByProject(items, repoOf)`: preserves first-seen linked project order and puts unlinked items last under `General`.
- Every project group header renders `<span class="proj-name">gantry</span>` + `<span class="proj-path" title="/Users/cj/code/gantry">~/code/gantry</span>` in small muted monospace.

### 3.3 Board View & Focused Sidebar

- **Today strip**: Clickable pills showing glyph, title, and small monospace path when linked.
- **Board columns (`Todo`, `Doing`, `Done`)**:
  - Grouped by project with compact group headers (skipping `General` header if a column has only unlinked items).
  - Cards show glyph, title, `auto` badge (when applicable), branch pill (when linked and compact), age, and `‹` / `›` move buttons. Clicking the card opens the Detail Drawer.
- **Sidebar**:
  - **Quick Add / Capture** card at the top: mode toggle (`Task` / `Note`), input field, optional project selector populated from `/v1/repos` (automatically links `repo` on task creation), and submit button.
  - **Conflicts** (when non-empty), **Nudge** (when present; drop uses an inline input instead of `window.prompt`), **Across machines / Drift** (when non-empty).
  - **Plans** card: grouped by project with small paths + `Send to…` selector + clickable titles to open the Detail Drawer.
  - **This week** (churn card, when enabled).
  - **Watching repos** card: shows repo name + small monospace path for each repo.

### 3.4 Task Detail & Resume Slide-Over Drawer

- Opens when clicking any task card, Today item, Plan, Graph node, or Search task result; closes via close button, backdrop click, or `Esc`.
- Displays:
  - Title, state glyph + human label, short ID, spaces, tags.
  - **Project metadata block**: shortened path (full path tooltip), branch, worktree.
  - **Action bar**: Move left / Move right, Pin / Unpin to Today, Mark Needs you (`!`), Park, Undo going cold (when in `going_cold`), Drop (expands inline reason form), Timebox (`Start 25m` / `Pause` / `Resume` / `+10m` / `Cancel`), and `Send to…` (when `item.plan`).
  - **Breadcrumb & Body**.
  - **Pick up where you left off** section loaded via `GET /v1/items/{ref}/resume`: last commits, uncommitted file changes, and last note.
  - **Notes on this task** list + quick inline form to add a note under this task.

### 3.5 Dedicated Views (Full TUI Parity)

- **Graph**: Existing repo rows enhanced with the small monospace path rendered directly beneath each repo name, and clickable plan nodes opening the Detail Drawer.
- **Notes**:
  - Quick capture bar (`POST /v1/capture`).
  - **Inbox** section (free-floating notes) first, then notes grouped under their parent task (showing parent glyph, title, and small repo path).
  - Per-note actions: **Make task** (`POST /v1/items/{ref}/promote`), **File under…** (`POST /v1/items/{ref}/file` with open-task selector), **Clear** (`DELETE /v1/items/{ref}`).
- **Loose ends**:
  - Full list (no 8-item truncation) grouped by project with small monospace path headers.
  - Each row shows branch, subject, event/leftover label, age, **Link to task…** selector (`POST /v1/loose-ends/{id}/link`), and **Dismiss** (`POST /v1/loose-ends/{id}/dismiss`).
- **Noticed**:
  - Loaded from `GET /v1/auto`, grouped by project with small monospace path headers.
  - Each row shows glyph, title, branch, **Keep** (`POST /v1/items/{ref}/keep`), inline **Rename** (`PATCH /v1/items/{ref}`), and **Dismiss** (`POST /v1/items/{ref}/dismiss`).
- **Recap**:
  - Loaded from `GET /v1/recap?space=...&by=...&back=...`.
  - Controls for grouping (`project`, `day`, `tool`), week (`This week`, `Last week`, `2 weeks ago`, `3 weeks ago`), and **Copy Markdown** button.
  - Displays Wins, Let go on purpose, Went cold, and the grouped breakdown table (moved, done, lines, tokens) plus totals and loose-end count.

### 3.6 Keyboard Shortcuts (Web)

When focus is not in an input/textarea/select:

- `/` focuses search
- `1`–`6` switches views (Board, Graph, Notes, Loose ends, Noticed, Recap)
- `?` toggles a lightweight keyboard shortcuts modal
- `Esc` closes the detail drawer, shortcuts modal, or clears search

---

## Testing Strategy

1. **`internal/display`**: Pure unit tests covering `ShortPath`, `ProjectName`, `FitPath` (exact fit, segment break, long single segment, multibyte/Unicode safety), and `GroupByProject` (order preservation, `General` last, trailing slash normalisation, note parent inheritance).
2. **`cmd/herd`**: Unit tests for grouped `herd help`, `herd help <cmd>`, `herd <cmd> --help`, unknown command help, and project-grouped `herd board`, `herd today`, `herd ls`, `herd search`.
3. **`internal/tui`**: Unit tests for project-grouped column order & cursor stability, viewport scrolling on list screens, 80×24 `?` help rendering with no clipped rows, project paths on Today/Board/Plans/Notes/Loose ends/Noticed/Search/Resume, plus updated golden files via `task test:golden UPDATE=1`.
4. **`internal/web`**: Expand `internal/web/web_test.go` to verify every `/v1/*` endpoint used by `app.js` (including `/v1/search`, `/v1/capture`, `/promote`, `/file`, `/v1/auto`, `/keep`, `/dismiss`, `/link`, `/v1/timeboxes`, `/timebox`, `/resume`, `/v1/recap`), check HTML structure for all 6 views and drawer, and ensure `task check` (linter + unit tests) passes cleanly.
