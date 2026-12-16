// Pure helpers for Herd's web UI: no DOM, no network, no clock of their
// own. Everything that takes the time takes "now" as an argument, so the
// tests in ../jstest can pin it. Path rules mirror internal/display.

export const glyphs = {
  captured: "+", planned: "○", moving: "▶", needs_you: "!",
  going_cold: "~", parked: "‖", done: "✓", dropped: "×",
};

export const stateLabels = {
  captured: "Captured", planned: "Planned", moving: "Moving", needs_you: "Needs you",
  going_cold: "Going cold", parked: "Parked", done: "Done", dropped: "Dropped",
};

export const columns = ["todo", "doing", "done"];
export const columnLabels = { todo: "Todo", doing: "Doing", done: "Done" };

const leftoverNames = {
  stale_worktree: "stale worktree",
  merged_worktree: "merged worktree",
  old_stash: "old stash",
  unpushed: "unpushed",
  orphaned_branch: "orphaned branch",
};

/** leftoverLabel names a loose end's kind, or counts its events. */
export function leftoverLabel(le) {
  if (le.kind && leftoverNames[le.kind]) return leftoverNames[le.kind];
  if (le.kind) return le.kind.replaceAll("_", " ");
  return plural(le.count || 0, "event");
}

/** shortPath folds a macOS or Linux home folder into ~. */
export function shortPath(raw) {
  const s = (raw || "").trim();
  if (!s) return "";
  return s.replace(/^\/(?:Users|home)\/[^/]+(?=\/|$)/, "~");
}

/** normPath trims whitespace and trailing separators. */
export function normPath(raw) {
  return (raw || "").trim().replace(/[/\\]+$/, "");
}

/** projectName is the last segment of a path or git URL, without .git. */
export function projectName(raw) {
  const s = normPath(raw).replace(/\.git$/, "");
  if (!s) return "";
  const i = Math.max(s.lastIndexOf("/"), s.lastIndexOf("\\"), s.lastIndexOf(":"));
  return i >= 0 && i + 1 < s.length ? s.slice(i + 1) : s;
}

/** shortAuthor turns "tool:claude-code" into "claude". */
export function shortAuthor(raw) {
  const s = (raw || "").trim();
  if (s === "tool:claude-code") return "claude";
  return s.startsWith("tool:") ? s.slice(5) : s;
}

/**
 * groupByProject groups items by repo in first-seen order, pinned projects
 * first and unlinked items last under "General".
 */
export function groupByProject(items, repoOf, isPinned = () => false) {
  const groups = [];
  const at = new Map();
  const general = [];
  for (const it of items || []) {
    const p = normPath(repoOf(it));
    if (!p) { general.push(it); continue; }
    let i = at.get(p);
    if (i === undefined) {
      i = groups.length;
      at.set(p, i);
      groups.push({ name: projectName(p), path: p, items: [], pinned: Boolean(isPinned(p)) });
    }
    groups[i].items.push(it);
  }
  const sorted = groups
    .map((g, i) => [g, i])
    .sort(([a, i], [b, j]) => Number(b.pinned) - Number(a.pinned) || i - j)
    .map(([g]) => g);
  if (general.length) sorted.push({ name: "General", path: "", items: general, pinned: false });
  return sorted;
}

function stamp(iso) {
  if (!iso || iso.startsWith("0001")) return NaN;
  return Date.parse(iso);
}

/** ago says how long ago iso was, in the TUI's short form. */
export function ago(iso, now) {
  const t = stamp(iso);
  if (Number.isNaN(t)) return "";
  const mins = Math.max(0, (now - t) / 60000);
  if (mins < 1) return "now";
  if (mins < 60) return `${Math.round(mins)}m`;
  if (mins < 48 * 60) return `${Math.round(mins / 60)}h`;
  return `${Math.round(mins / 1440)}d`;
}

/** agoText is ago as a phrase: "just now", "5m ago", or "" for no time. */
export function agoText(iso, now) {
  const a = ago(iso, now);
  return a === "now" ? "just now" : a ? `${a} ago` : "";
}

/** ageTier buckets an age for calm tinting; never an alarm. */
export function ageTier(iso, now, skip = false) {
  const t = stamp(iso);
  if (skip || Number.isNaN(t)) return "";
  const hours = Math.max(0, (now - t) / 3600000);
  if (hours < 6) return "fresh";
  if (hours < 48) return "recent";
  if (hours < 7 * 24) return "aging";
  if (hours < 21 * 24) return "stale";
  return "old";
}

/** longDate writes a date the British way: 14 Dec 2026. */
export function longDate(iso) {
  const t = stamp(iso);
  if (Number.isNaN(t)) return "";
  return new Date(t).toLocaleDateString("en-GB", { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" });
}

/** countdown writes seconds left as m:ss or h:mm:ss. */
export function countdown(secs) {
  if (secs <= 0) return "time's up";
  const s = Math.round(secs);
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const pad = (n) => String(n).padStart(2, "0");
  return h > 0 ? `${h}:${pad(m)}:${pad(s % 60)}` : `${m}:${pad(s % 60)}`;
}

/** tokens writes a token count the short way, as the TUI does. */
export function tokens(n) {
  if (n >= 10_000_000) return `${Math.floor(n / 1_000_000)}M`;
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1).replace(/\.0$/, "")}M`;
  if (n >= 1_000) return `${Math.floor(n / 1_000)}k`;
  return String(n);
}

/** plural writes "1 thing" or "3 things". */
export function plural(n, word) {
  return `${n} ${word}${n === 1 ? "" : "s"}`;
}

const boundary = /[\s/_\-.:#]/;

/**
 * fuzzyScore scores text against a query typed in order (a subsequence),
 * or returns null when it doesn't match. Higher is better: consecutive
 * runs, matches at word starts and early matches all count.
 */
export function fuzzyScore(query, text) {
  const q = (query || "").toLowerCase().trim();
  if (!q) return 0;
  const t = (text || "").toLowerCase();
  const direct = t.indexOf(q);
  let score = 0;
  let ti = 0;
  let run = 0;
  let first = -1;
  for (const ch of q) {
    if (ch === " ") { run = 0; continue; }
    const at = t.indexOf(ch, ti);
    if (at < 0) return null;
    if (first < 0) first = at;
    run = at === ti && ti > 0 ? run + 1 : 1;
    score += run * 2;
    if (at === 0 || boundary.test(t[at - 1])) score += 6;
    ti = at + 1;
  }
  if (direct >= 0) score += 20 + (direct === 0 || boundary.test(t[direct - 1]) ? 10 : 0);
  return score - first * 0.25 - t.length * 0.02;
}

/** fuzzyFilter keeps the items matching query, best first. */
export function fuzzyFilter(items, query, textOf) {
  if (!(query || "").trim()) return [...items];
  return items
    .map((it, i) => ({ it, i, s: fuzzyScore(query, textOf(it)) }))
    .filter((x) => x.s !== null)
    .sort((a, b) => b.s - a.s || a.i - b.i)
    .map((x) => x.it);
}

const printable = (k) => k.length === 1;

/**
 * keyName names a key press the way the keymap does: "j", "?", ">",
 * "mod+k" (Cmd or Ctrl), "shift+ArrowRight", "Escape". Shift is folded
 * into printable characters, which already carry it.
 */
export function keyName(ev) {
  const parts = [];
  if (ev.metaKey || ev.ctrlKey) parts.push("mod");
  if (ev.altKey) parts.push("alt");
  if (ev.shiftKey && !printable(ev.key)) parts.push("shift");
  parts.push(ev.key);
  return parts.join("+");
}

const rightOf = { todo: "moving", doing: "done" };
const leftOf = { doing: "going_cold", done: "captured" };

/** moveTarget is the state a task moves to one column right (1) or left (-1). */
export function moveTarget(column, dir) {
  return (dir > 0 ? rightOf : leftOf)[column] || "";
}

const columnOfState = {
  captured: "todo", planned: "todo", going_cold: "todo", parked: "todo",
  moving: "doing", needs_you: "doing", done: "done", dropped: "done",
};

/** columnOf is the board column a state sits in. */
export function columnOf(state) {
  return columnOfState[state] || "";
}

/**
 * dropTarget is the state a drag from one column to another means: the
 * keyboard's move right or left, if that lands in the column dropped on.
 */
export function dropTarget(from, to) {
  for (const dir of [1, -1]) {
    const t = moveTarget(from, dir);
    if (t && columnOf(t) === to) return t;
  }
  return "";
}

/**
 * gridMove moves a {col,row} cursor over columns of ids. Left and right
 * skip empty columns and keep the row as close as they can.
 */
export function gridMove(cols, pos, dir) {
  const len = (c) => (cols[c] || []).length;
  let { col, row } = pos;
  const clampRow = (c, r) => Math.max(0, Math.min(r, len(c) - 1));
  switch (dir) {
    case "down": return { col, row: len(col) ? Math.min(row + 1, len(col) - 1) : row };
    case "up": return { col, row: Math.max(0, row - 1) };
    case "home": return { col, row: 0 };
    case "end": return { col, row: Math.max(0, len(col) - 1) };
    case "left":
    case "right": {
      const step = dir === "right" ? 1 : -1;
      for (let c = col + step; c >= 0 && c < cols.length; c += step) {
        if (len(c)) return { col: c, row: clampRow(c, row) };
      }
      return { col, row };
    }
    default: return { col, row };
  }
}

/** listMove moves an index within a list of n entries. */
export function listMove(n, i, dir) {
  if (n <= 0) return 0;
  switch (dir) {
    case "down": return Math.min(i + 1, n - 1);
    case "up": return Math.max(i - 1, 0);
    case "home": return 0;
    case "end": return n - 1;
    case "pagedown": return Math.min(i + 10, n - 1);
    case "pageup": return Math.max(i - 10, 0);
    default: return Math.max(0, Math.min(i, n - 1));
  }
}

/** recapToMarkdown writes the Friday recap for pasting into a standup. */
export function recapToMarkdown(r) {
  const lines = [`# Week of ${longDate(r.from)}`, ""];
  const list = (title, xs) => { if (xs && xs.length) lines.push(`## ${title}`, ...xs.map((x) => `- ${x}`), ""); };
  list("Wins", r.wins);
  list("Let go on purpose", r.let_go);
  list("Went cold", r.went_cold);
  const cells = (row) => `${row.moved} | ${row.done} | +${row.added} −${row.removed} | ${row.tokens ? tokens(row.tokens) : "—"} |`;
  if (r.rows && r.rows.length) {
    lines.push(`## By ${r.by || "project"}`, "", "| Name | Moved | Done | Lines | Tokens |", "| --- | ---: | ---: | ---: | ---: |");
    for (const row of r.rows) lines.push(`| ${row.name} | ${cells(row)}`);
    if (r.total) lines.push(`| **${r.total.name || "Total"}** | ${cells(r.total)}`);
    lines.push("");
  }
  return lines.join("\n");
}

/** toggleToken adds a search filter to a query, or takes a whole one out. */
export function toggleToken(query, tok) {
  const parts = (query || "").trim().split(/\s+/).filter(Boolean);
  if (!tok.endsWith(":") && parts.some((p) => p.toLowerCase() === tok)) {
    return parts.filter((p) => p.toLowerCase() !== tok).join(" ");
  }
  return [...parts, tok].join(" ");
}

/** isFilterQuery says whether a query uses the server's search syntax. */
export function isFilterQuery(q) {
  return /(^|\s)(is|type|state|branch|repo|project|space|tag|author|by):|(^|\s)#\S/.test(q || "");
}

/** searchChips are the filters offered as one-click chips. */
export const searchChips = [
  "is:open", "is:plan", "is:pinned", "is:auto", "type:note", "state:doing", "state:cold", "branch:", "repo:",
];
