// Herd's web UI. Plain modules, no build step. One snapshot request per
// refresh, a keyed redraw that keeps focus and scroll, and the TUI's
// keymap: every action has a key, and the keys help is generated from the
// same table that dispatches them.
import { h, patch } from "/dom.js";
import * as L from "/lib.js";

const { glyphs, stateLabels } = L;

// ─── Preferences ────────────────────────────────────────────────────────────

const views = ["board", "plans", "notes", "loose", "noticed", "recap", "settings"];
const viewLabels = {
  board: "Board", plans: "Plans", notes: "Notes", loose: "Loose ends", noticed: "Noticed", recap: "Recap", settings: "Settings",
};
const pref = {
  get: (k, d) => { try { return localStorage.getItem(`herd.${k}`) ?? d; } catch { return d; } },
  set: (k, v) => { try { localStorage.setItem(`herd.${k}`, String(v)); } catch { /* private mode */ } },
};
const startView = pref.get("view", "board");

// ─── State ──────────────────────────────────────────────────────────────────

const S = {
  view: views.includes(startView) ? startView : "board",
  space: pref.get("space", ""),
  parked: pref.get("parked", "0") === "1",
  graphBy: pref.get("graphBy", ""),
  recapBy: pref.get("recapBy", "project"),
  recapBack: Number(pref.get("recapBack", "0")) || 0,
  settingsTab: pref.get("settingsTab", "general"),
  snap: null,
  error: "",
  live: false,
  sel: {},           // view -> selected id
  pos: { col: 1, row: 0 },
  mobileCol: "doing",
  focusSel: false,   // move DOM focus to the selection after the next draw
  focusQuery: null,  // a selector to focus after the next draw
  sheet: null,       // {id, item, resume, editing, mode}
  overlay: null,     // {type: "chooser"|"prompt"|"help", ...}
  returnFocus: null,
  toasts: [],
  nudgeKeys: false,
  graph: null,
  recap: null,
  cfg: null,         // GET /v1/config reply
  draft: null,
  yaml: "",
  dirty: false,
  debug: null,
  logFilter: "",
  banner: null,
  keyInput: "",
  keyClear: false,
  dragId: null,
  restarting: false,
};

let D = emptyDerived();

function emptyDerived() {
  return {
    byId: new Map(), cols: [[], [], []], groups: [[], [], []], today: [], order: {},
    notes: [], loose: [], noticed: [], openTasks: [], counts: {}, spaces: [],
  };
}

// ─── API ────────────────────────────────────────────────────────────────────

async function api(method, path, body) {
  const res = await fetch(path, {
    method,
    headers: body === undefined ? {} : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!res.ok) {
    let msg = res.statusText || `HTTP ${res.status}`;
    try { msg = (await res.json()).error || msg; } catch { /* not JSON */ }
    throw new Error(msg);
  }
  return res.status === 204 ? null : res.json();
}

const itemPath = (it, rest = "") => `/v1/items/${encodeURIComponent(it.id)}${rest}`;

// ─── Drawing ────────────────────────────────────────────────────────────────

const root = document.getElementById("app");
const announcer = document.getElementById("announce");
let drawQueued = false;

function render() {
  if (drawQueued) return;
  drawQueued = true;
  requestAnimationFrame(draw);
}

function draw() {
  drawQueued = false;
  patch(root, App());
  root.removeAttribute("aria-busy");
  afterDraw();
}

function afterDraw() {
  if (S.focusQuery) {
    const el = document.querySelector(S.focusQuery);
    S.focusQuery = null;
    if (el) el.focus({ preventScroll: false });
    return;
  }
  if (S.focusSel && !S.overlay && !S.sheet) {
    S.focusSel = false;
    const el = document.querySelector(".is-sel [data-main]");
    if (el && document.activeElement !== el) el.focus({ preventScroll: true });
    if (el) el.scrollIntoView({ block: "nearest", inline: "nearest" });
  }
}

function announce(text) {
  announcer.textContent = "";
  // A fresh node each time, so screen readers read repeats too.
  requestAnimationFrame(() => { announcer.textContent = text; });
}

// ─── Snapshot and derived lists ─────────────────────────────────────────────

const now = () => Date.now();
const mods = () => (S.snap && S.snap.modules) || {};
const notesCfg = () => (S.snap && S.snap.notes) || { show: true, nest: true, free_floating: true, from_tools: true };
const repoOf = (it) => {
  if (!it) return "";
  if (it.links && it.links.repo) return it.links.repo;
  if (it.parent) {
    const p = D.byId.get(it.parent);
    if (p && p.links && p.links.repo) return p.links.repo;
  }
  return "";
};

function projectRec(path) {
  const p = L.normPath(path);
  return p && S.snap ? S.snap.projects.find((x) => L.normPath(x.path) === p) : null;
}
const isPinned = (path) => Boolean(projectRec(path) && projectRec(path).pinned);
const isHidden = (path) => Boolean(path && projectRec(path) && projectRec(path).hidden);
const inSpace = (it) => !S.space || (it.spaces || []).includes(S.space);

function derive() {
  const s = S.snap;
  const d = emptyDerived();
  if (!s) { D = d; return; }
  for (const it of s.items) d.byId.set(it.id, it);
  D = d; // repoOf reads D.byId
  const visible = (e) => !isHidden(repoOf(e));
  d.today = (s.board.today || []).filter(visible);
  L.columns.forEach((col, i) => {
    const groups = L.groupByProject((s.board[col] || []).filter(visible), repoOf, isPinned);
    d.groups[i] = groups;
    d.cols[i] = groups.flatMap((g) => g.items.map((e) => e.id));
    for (const g of groups) for (const e of g.items) d.byId.set(e.id, { ...d.byId.get(e.id), ...e });
  });
  d.order.board = d.cols.flat();
  d.openTasks = s.items.filter((it) => it.type === "task" && it.column !== "done" && !isHidden(repoOf(it)));

  // Notes: the inbox, then notes under their task.
  const nc = notesCfg();
  const notes = s.items.filter((it) => it.type === "note" && inSpace(it) && !isHidden(repoOf(it)) &&
    (nc.from_tools || !(it.author || "").startsWith("tool:")));
  const inbox = nc.free_floating ? notes.filter((n) => !n.parent) : [];
  const under = new Map();
  if (nc.nest) {
    for (const n of notes) {
      if (!n.parent) continue;
      if (!under.has(n.parent)) under.set(n.parent, []);
      under.get(n.parent).push(n);
    }
  }
  d.notes = [];
  if (inbox.length) d.notes.push({ key: "inbox", name: "Inbox", items: inbox });
  for (const [pid, list] of under) {
    const p = d.byId.get(pid);
    d.notes.push({ key: pid, parent: p, name: p ? p.title : "Unknown task", path: p ? repoOf(p) : "", items: list });
  }
  d.order.notes = d.notes.flatMap((g) => g.items.map((n) => n.id));

  const loose = (s.loose_ends || []).filter((le) => !isHidden(le.repo));
  d.loose = L.groupByProject(loose, (le) => le.repo, isPinned);
  d.order.loose = d.loose.flatMap((g) => g.items.map((le) => le.id));

  const auto = ((s.auto && s.auto.items) || []).filter((it) => inSpace(it) && !isHidden(repoOf(it)));
  d.noticed = L.groupByProject(auto, repoOf, isPinned);
  d.order.noticed = d.noticed.flatMap((g) => g.items.map((it) => it.id));
  for (const it of auto) if (!d.byId.has(it.id)) d.byId.set(it.id, it);

  d.counts = { loose: loose.length, noticed: auto.length };
  const names = new Set((s.spaces || []).map((x) => x.name));
  for (const it of s.items) for (const sp of it.spaces || []) names.add(sp);
  d.spaces = [...names].sort((a, b) => a.localeCompare(b));
  D = d;
  derivePlans();
}

function derivePlans() {
  const g = S.graph;
  if (!g) { D.order.plans = []; D.plans = []; return; }
  const nodes = new Map((g.plans || []).map((n) => [n.id, n]));
  const notesBy = new Map();
  for (const n of g.notes || []) {
    if (!notesBy.has(n.parent)) notesBy.set(n.parent, []);
    notesBy.get(n.parent).push(n);
  }
  D.plans = (g.repos || [])
    .filter((r) => !isHidden(r.path))
    .map((r, i) => [r, i])
    .sort(([a, i], [b, j]) => Number(isPinned(b.path)) - Number(isPinned(a.path)) || i - j)
    .map(([r]) => ({
      key: r.path || "none", name: r.path ? r.name : "General", path: r.path,
      items: r.plans.map((id) => nodes.get(id)).filter(Boolean).map((n) => ({ ...n, notesOn: notesBy.get(n.id) || [] })),
    }))
    .filter((grp) => grp.items.length);
  D.order.plans = D.plans.flatMap((grp) => grp.items.map((n) => n.id));
}

// ─── Loading ────────────────────────────────────────────────────────────────

let inflight = null;
let again = false;

async function refresh() {
  if (inflight) { again = true; return inflight; }
  inflight = (async () => {
    try {
      const q = new URLSearchParams({ space: S.space });
      if (S.parked) q.set("parked", "1");
      const extra = [];
      if (S.view === "plans") extra.push(loadGraph());
      if (S.view === "recap") extra.push(loadRecap());
      if (S.view === "settings" && S.settingsTab === "debug") extra.push(loadDebug());
      const snap = await api("GET", `/v1/snapshot?${q}`);
      await Promise.all(extra);
      S.snap = snap;
      S.error = "";
      if (S.space && !snapHasSpace(snap, S.space)) S.space = "";
      derive();
      reconcileSelection();
      if (S.sheet && !S.sheet.editing) {
        const fresh = D.byId.get(S.sheet.id);
        if (fresh) S.sheet.item = { ...S.sheet.item, ...fresh };
      }
    } catch (err) {
      S.error = err.message;
    }
    render();
  })().finally(() => {
    inflight = null;
    if (again) { again = false; refresh(); }
  });
  return inflight;
}

function snapHasSpace(snap, name) {
  return (snap.spaces || []).some((s) => s.name === name) || snap.items.some((it) => (it.spaces || []).includes(name));
}

async function loadGraph() {
  try {
    const q = new URLSearchParams({ space: S.space, by: S.graphBy });
    S.graph = await api("GET", `/v1/graph?${q}`);
  } catch (err) { S.graph = { repos: [], plans: [], notes: [] }; toast(err.message); }
  derivePlans();
}

async function loadRecap() {
  try {
    const q = new URLSearchParams({ space: S.space, by: S.recapBy, back: String(S.recapBack) });
    S.recap = await api("GET", `/v1/recap?${q}`);
  } catch (err) { toast(err.message); }
}

async function loadDebug() {
  try { S.debug = await api("GET", "/v1/debug"); } catch (err) { toast(err.message); }
}

async function loadConfig(reset) {
  try {
    S.cfg = await api("GET", "/v1/config");
    if (reset || !S.draft || !S.dirty) resetDraft();
  } catch (err) { toast(err.message); }
  render();
}

function resetDraft() {
  S.draft = S.cfg ? structuredClone(S.cfg.config) : null;
  S.yaml = (S.cfg && S.cfg.yaml) || "";
  S.dirty = false;
  S.keyInput = "";
  S.keyClear = false;
}

let soonTimer = null;
function soon() {
  if (soonTimer) return;
  soonTimer = setTimeout(() => { soonTimer = null; refresh(); }, 150);
}

// ─── Selection ──────────────────────────────────────────────────────────────

function reconcileSelection() {
  // The board keeps its selection by id, falling back to the same place.
  const id = S.sel.board;
  let found = false;
  D.cols.forEach((ids, c) => {
    const r = ids.indexOf(id);
    if (r >= 0) { S.pos = { col: c, row: r }; found = true; }
  });
  if (!found) {
    let { col, row } = S.pos;
    if (!D.cols[col] || !D.cols[col].length) {
      col = D.cols.findIndex((ids) => ids.length);
      if (col < 0) col = 1;
      row = 0;
    }
    row = Math.min(row, Math.max(0, (D.cols[col] || []).length - 1));
    S.pos = { col, row };
    S.sel.board = (D.cols[col] || [])[row] || null;
  }
  for (const v of ["plans", "notes", "loose", "noticed"]) {
    const order = D.order[v] || [];
    if (!order.includes(S.sel[v])) S.sel[v] = order[Math.min(S.selIndex?.[v] || 0, order.length - 1)] || null;
  }
}

function selectBoard(pos, focus = true) {
  S.pos = pos;
  S.sel.board = (D.cols[pos.col] || [])[pos.row] || null;
  S.mobileCol = L.columns[pos.col];
  S.focusSel = focus;
  render();
}

function selectIn(view, id, focus = true) {
  S.sel[view] = id;
  S.selIndex = S.selIndex || {};
  S.selIndex[view] = (D.order[view] || []).indexOf(id);
  S.focusSel = focus;
  render();
}

function moveSel(dir) {
  if (S.view === "board") {
    selectBoard(L.gridMove(D.cols, S.pos, dir));
    return;
  }
  const order = D.order[S.view] || [];
  if (!order.length) return;
  if (dir === "left" || dir === "right") return;
  const i = Math.max(0, order.indexOf(S.sel[S.view]));
  selectIn(S.view, order[L.listMove(order.length, i, dir)]);
}

/** target is the task the item keys act on: the open sheet's, or the selection's. */
function target() {
  if (S.sheet && S.sheet.item) return S.sheet.item;
  const id = S.view === "board" ? S.sel.board : S.view === "plans" ? S.sel.plans : null;
  return id ? D.byId.get(id) || null : null;
}

// ─── Toasts ─────────────────────────────────────────────────────────────────

let toastSeq = 0;
function toast(text, action) {
  const id = ++toastSeq;
  S.toasts = [...S.toasts.slice(-2), { id, text, action }];
  announce(text + (action ? `. ${action.label} available.` : ""));
  setTimeout(() => dismissToast(id), action ? 9000 : 4000);
  render();
}

function dismissToast(id) {
  const n = S.toasts.length;
  S.toasts = S.toasts.filter((t) => t.id !== id);
  if (S.toasts.length !== n) render();
}

async function act(label, fn, opts = {}) {
  try {
    const out = await fn();
    if (label) toast(typeof label === "function" ? label(out) : label, opts.undo);
    await refresh();
    return out ?? true;
  } catch (err) {
    toast(err.message);
    return false;
  }
}

// ─── Clipboard ──────────────────────────────────────────────────────────────

async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    // Plain-HTTP origins (a tailnet name) have no async clipboard.
    const ta = document.createElement("textarea");
    ta.value = text;
    ta.setAttribute("readonly", "");
    ta.className = "sr-only";
    document.body.append(ta);
    ta.select();
    const ok = document.execCommand("copy");
    ta.remove();
    if (!ok) throw new Error("The browser wouldn't copy; select the text instead.");
  }
}

// ─── Item actions ───────────────────────────────────────────────────────────

function move(it, state, reason) {
  if (!it || !state) return;
  if (it.type !== "task") return;
  const label = `${it.title} → ${stateLabels[state] || state}`;
  S.sel.board = it.id;
  S.focusSel = !S.sheet;
  return act(label, () => api("POST", itemPath(it, "/move"), reason ? { state, reason } : { state }));
}

function shift(it, dir) {
  if (!it || it.type !== "task") return;
  const to = L.moveTarget(it.column, dir);
  if (!to) { toast(dir > 0 ? `${it.title} is already as far right as it goes` : `${it.title} is already in Todo`); return; }
  return move(it, to);
}

const pin = (it) => it && it.type === "task" && act(it.pinned ? `Unpinned ${it.title} from Today` : `Pinned ${it.title} to Today`,
  () => api("PATCH", itemPath(it), { pinned: !it.pinned }));

const undoHerd = (it) => it && act(`Put back: ${it.title}`, () => api("POST", itemPath(it, "/undo")));

function needsYou(it) {
  if (!it || it.type !== "task" || it.column === "done") return;
  return move(it, it.state === "needs_you" ? "moving" : "needs_you");
}

function dropItem(it) {
  if (!it || it.type !== "task" || it.column === "done") return;
  openPrompt({
    title: `Let ${it.title} go`,
    label: "Why? One line is plenty.",
    placeholder: "Not needed any more",
    submit: "Drop",
    run: (reason) => move(it, "dropped", reason || "let go"),
  });
}

function parkItem(it) {
  if (!it || it.type !== "task" || it.column === "done") return;
  if (it.state === "parked") { move(it, "captured"); return; }
  openPrompt({
    title: `Park ${it.title}`,
    label: "Bring it back on (optional)",
    inputType: "date",
    min: new Date(now() + 86400000).toISOString().slice(0, 10),
    submit: "Park",
    choices: [["In a week", 7], ["In a month", 30]],
    run: async (date) => {
      const ok = await move(it, "parked");
      if (ok && date) await act(`Back on ${L.longDate(`${date}T00:00:00Z`)}`, () => api("PATCH", itemPath(it), { park_until: date }));
    },
  });
}

function editItem(it) {
  if (!it) return;
  openSheet(it.id, { editing: true });
}

async function copyPlan(it) {
  if (!it) return;
  try {
    const ex = await api("GET", itemPath(it, "/export"));
    await copyText(ex.markdown);
    toast(`Copied ${it.title} as Markdown`);
  } catch (err) { toast(err.message); }
}

async function copyPath(it) {
  const p = it && (it.plan_source || it.file_path || (D.byId.get(it.id) || {}).file_path);
  if (!p) { toast("No file for this one"); return; }
  try { await copyText(p); toast(`Copied ${L.shortPath(p)}`); } catch (err) { toast(err.message); }
}

function boxOf(it) {
  return it && S.snap ? S.snap.timeboxes.find((b) => b.item && b.item.id === it.id) : null;
}

function timebox(it, action, dur) {
  if (!it || !mods().timebox) return;
  const box = boxOf(it);
  const a = action || (!box ? "start" : box.running ? "pause" : "resume");
  const body = { action: a };
  if (a === "start" || a === "extend") body.for = dur || (a === "start" ? "25m" : "10m");
  const label = { start: `Time box started: ${body.for}`, pause: "Time box paused", resume: "Time box running", extend: `Added ${body.for}`, cancel: "Time box stopped" }[a];
  return act(label, () => api("POST", itemPath(it, "/timebox"), body));
}

function addNote(it, title) {
  return act("Note added", () => api("POST", "/v1/items", { type: "note", title, parent: it.id, spaces: it.spaces }));
}

// Notes, loose ends and noticed items.
const promote = (n) => act(`Now a task: ${n.title}`, () => api("POST", itemPath(n, "/promote")));
const clearNote = (n) => act(`Cleared ${n.title}`, () => api("DELETE", itemPath(n)));
const keep = (it) => act(`Kept ${it.title}`, () => api("POST", itemPath(it, "/keep")));
const dismissAuto = (it) => act(`Dismissed ${it.title}; Herd won't record it again`, () => api("POST", itemPath(it, "/dismiss")));
const dismissLoose = (le) => act("Dismissed", () => api("POST", `/v1/loose-ends/${encodeURIComponent(le.id)}/dismiss`));

function fileNote(n) {
  pickTask(`File “${n.title}” under…`, (t) => act(`Filed under ${t.title}`, () => api("POST", itemPath(n, "/file"), { parent: t.id })));
}

function linkLoose(le) {
  pickTask(`Link ${le.branch || le.subject || "this"} to…`,
    (t) => act(`Linked to ${t.title}`, () => api("POST", `/v1/loose-ends/${encodeURIComponent(le.id)}/link`, { task: t.id })));
}

function looseToTask(le) {
  const title = (le.subject || le.branch || `${L.leftoverLabel(le)} in ${L.projectName(le.repo)}`).trim();
  return act(`New task: ${title}`, async () => {
    const links = {};
    if (le.repo) links.repo = le.repo;
    if (le.branch) links.branch = le.branch;
    const created = await api("POST", "/v1/items", {
      title, spaces: S.space ? [S.space] : undefined, links: Object.keys(links).length ? links : undefined,
    });
    await api("POST", `/v1/loose-ends/${encodeURIComponent(le.id)}/link`, { task: created.id });
  });
}

function renameItem(it) {
  openPrompt({
    title: "Rename", label: "Title", value: it.title, submit: "Rename",
    run: (title) => title && title !== it.title && act("Renamed", () => api("PATCH", itemPath(it), { title })),
  });
}

function answer(a, extra = {}) {
  const n = S.snap && S.snap.nudge && S.snap.nudge.nudge;
  if (!n) return;
  S.nudgeKeys = false;
  if (a === "drop") {
    openPrompt({
      title: `Let ${n.item.title} go`, label: "Why? One line is plenty.", submit: "Drop",
      run: (reason) => act("Let go", () => api("POST", itemPath(n.item, "/answer"), { answer: "drop", reason: reason || "let go" })),
    });
    return;
  }
  const body = { answer: a, ...extra };
  return act(`Answered: ${a}`, () => api("POST", itemPath(n.item, "/answer"), body));
}

const nudgeAnswers = [
  { key: "k", answer: "keep", label: "Keep going" },
  { key: "p", answer: "park", label: "Park" },
  { key: "d", answer: "drop", label: "Let go" },
  { key: "s", answer: "snooze", label: "Snooze a day", until: 1 },
  { key: "w", answer: "snooze", label: "Snooze a week", until: 7 },
  { key: "l", answer: "later", label: "Later" },
  { key: "t", answer: "stop", label: "Stop" },
];

function answerWith(a) {
  answer(a.answer, a.until ? { until: new Date(now() + a.until * 86400000).toISOString() } : {});
}

// ─── Adding ─────────────────────────────────────────────────────────────────

function addTask() {
  const sel = target();
  const projects = S.snap ? S.snap.projects.filter((p) => !p.hidden) : [];
  const preset = sel ? repoOf(sel) : "";
  openPrompt({
    title: "Add a task",
    label: "What are you going to do?",
    placeholder: "Wire up the health check",
    submit: "Add",
    select: projects.length ? {
      label: "Project",
      value: projects.some((p) => p.path === preset) ? preset : "",
      options: [["", "No project"], ...projects.map((p) => [p.path, `${p.pinned ? "★ " : ""}${p.name}  ${L.shortPath(p.path)}`])],
    } : null,
    run: (title, repo) => title && act(`Added ${title}`, async () => {
      const created = await api("POST", "/v1/items", {
        title, spaces: S.space ? [S.space] : undefined, links: repo ? { repo } : undefined,
      });
      S.sel.board = created.id;
      S.focusSel = true;
      return created;
    }),
  });
}

function captureNote() {
  const qc = mods().quick_capture;
  openPrompt({
    title: qc ? "Capture a half-thought" : "Add a note",
    label: "It lands in your inbox; file it later.",
    placeholder: "Try the new terminal font",
    submit: "Capture",
    run: (text) => text && act("Captured", () => (qc
      ? api("POST", "/v1/capture", { text })
      : api("POST", "/v1/items", { type: "note", title: text, spaces: S.space ? [S.space] : undefined }))),
  });
}

// ─── Views and settings switches ───────────────────────────────────────────

function viewEnabled(v) {
  const m = mods();
  if (v === "notes") return notesCfg().show;
  if (v === "noticed") return Boolean(m.auto_record) || (D.counts.noticed || 0) > 0;
  if (v === "loose") return Boolean(m.worktrees_and_stashes) || (D.counts.loose || 0) > 0;
  return true;
}

function showView(v) {
  if (!views.includes(v) || !viewEnabled(v)) return;
  S.view = v;
  pref.set("view", v);
  S.focusSel = true;
  if (v === "settings" && !S.cfg) loadConfig(true);
  if (v === "settings" && S.settingsTab === "debug") loadDebug().then(render);
  if (v === "plans") loadGraph().then(() => { reconcileSelection(); render(); });
  if (v === "recap") loadRecap().then(render);
  render();
}

function setSpace(name) {
  S.space = name;
  pref.set("space", name);
  toast(name ? `Space: ${name}` : "All spaces");
  refresh();
}

function nextSpace() {
  const all = ["", ...D.spaces];
  setSpace(all[(all.indexOf(S.space) + 1) % all.length]);
}

function toggleParked() {
  S.parked = !S.parked;
  pref.set("parked", S.parked ? "1" : "0");
  toast(S.parked ? "Showing parked tasks" : "Hiding parked tasks");
  refresh();
}

// ─── Overlays: chooser (palette and pickers), prompt, help ─────────────────

function openOverlay(o) {
  if (!S.overlay) S.returnFocus = document.activeElement;
  S.overlay = o;
  S.focusQuery = ".dialog [data-autofocus]";
  render();
}

function closeOverlay() {
  S.overlay = null;
  const back = S.returnFocus;
  S.returnFocus = null;
  render();
  requestAnimationFrame(() => {
    if (back && back.isConnected) back.focus({ preventScroll: true });
    else S.focusSel = true, render();
  });
}

function openPrompt(p) {
  openOverlay({ value: p.value || "", extra: p.select ? p.select.value : "", ...p, type: "prompt" });
}

function openHelp() {
  openOverlay({ type: "help" });
}

function openPalette(q = "") {
  openOverlay({ type: "chooser", title: "Command palette", placeholder: "Search tasks, notes and commands…", q, sel: 0, source: paletteSource, server: [], chips: true });
  if (q) searchServer(q);
}

function pickTask(title, onPick) {
  const tasks = D.openTasks;
  if (!tasks.length) { toast("No open tasks to pick"); return; }
  openOverlay({
    type: "chooser", title, placeholder: "Find a task…", q: "", sel: 0, server: [],
    source: (q) => [{ group: "Open tasks", entries: L.fuzzyFilter(tasks, q, taskText).slice(0, 60).map((t) => itemEntry(t, () => onPick(t))) }],
  });
}

const taskText = (it) => [it.title, L.projectName(repoOf(it)), it.links && it.links.branch, it.short_id, ...(it.tags || []).map((t) => `#${t}`)].filter(Boolean).join(" ");

function itemEntry(it, run) {
  const proj = L.projectName(repoOf(it));
  return {
    id: `item:${it.id}`,
    glyph: it.type === "note" ? "✎" : glyphs[it.state] || "·",
    state: it.type === "note" ? "note" : it.state,
    label: it.title,
    hint: [proj, it.links && it.links.branch].filter(Boolean).join(" · "),
    meta: it.short_id,
    run: run || (() => openItem(it)),
  };
}

function openItem(it) {
  if (it.type === "note") {
    showView("notes");
    if ((D.order.notes || []).includes(it.id)) selectIn("notes", it.id);
    return;
  }
  openSheet(it.id);
}

let serverTimer = null;
function searchServer(q) {
  clearTimeout(serverTimer);
  const o = S.overlay;
  if (!o || o.source !== paletteSource) return;
  const query = q.trim();
  if (query.length < 2) { o.server = []; render(); return; }
  serverTimer = setTimeout(async () => {
    try {
      const qs = new URLSearchParams({ q: query, limit: "40" });
      if (S.space) qs.set("space", S.space);
      const items = await api("GET", `/v1/search?${qs}`);
      if (S.overlay === o && o.q.trim() === query) { o.server = items || []; render(); }
    } catch { /* the local matches still stand */ }
  }, 140);
}

function paletteSource(q) {
  const filter = L.isFilterQuery(q);
  const query = q.startsWith(">") ? q.slice(1) : q;
  const groups = [];
  const cmds = commands().filter((c) => !c.when || c.when());
  const actions = L.fuzzyFilter(cmds, query, (c) => `${c.label} ${c.group}`).map((c) => ({
    id: `cmd:${c.id}`, glyph: "›", label: c.label, hint: c.group, keys: c.keys, run: c.run,
  }));
  if (!filter && !q.startsWith(">") && S.snap) {
    const items = S.snap.items.filter((it) => inSpace(it) && !isHidden(repoOf(it)));
    const local = query.trim() ? L.fuzzyFilter(items, query, taskText).slice(0, 30) : recent(items);
    if (local.length) groups.push({ group: query.trim() ? "Tasks and notes" : "Recently touched", entries: local.map((it) => itemEntry(it)) });
  }
  if (actions.length) groups.push({ group: "Commands", entries: actions.slice(0, query.trim() ? 12 : 40) });
  const shown = new Set(groups.flatMap((g) => g.entries.map((e) => e.id)));
  const server = (S.overlay && S.overlay.server || []).map((it) => itemEntry(D.byId.get(it.id) || it)).filter((e) => !shown.has(e.id));
  if (server.length) groups.push({ group: filter ? "Search" : "Also mentions it", entries: server });
  if (!query.trim() && groups.length === 1 && !S.snap) return [];
  return q.startsWith(">") ? groups.filter((g) => g.group === "Commands") : groups;
}

function recent(items) {
  return [...items]
    .filter((it) => it.type === "task" && it.column !== "done")
    .sort((a, b) => Date.parse(b.updated) - Date.parse(a.updated))
    .slice(0, 6);
}

// ─── The keymap: one table drives dispatch, the palette and the help ──────

function commands() {
  const t = () => target();
  const isTask = () => { const x = t(); return x && x.type === "task"; };
  const open = () => isTask() && t().column !== "done";
  const listIs = (v) => () => !S.sheet && S.view === v && cur(v);
  const m = mods();
  return [
    // Global
    { id: "palette", group: "Anywhere", keys: ["mod+k", "/"], label: "Command palette and search", run: () => openPalette() },
    { id: "help", group: "Anywhere", keys: ["?"], label: "Keyboard shortcuts", run: openHelp },
    { id: "add", group: "Anywhere", keys: ["a"], label: "Add a task", run: addTask },
    { id: "capture", group: "Anywhere", keys: ["c"], label: "Capture a note", run: captureNote },
    { id: "space", group: "Anywhere", keys: ["s"], label: "Next space", run: nextSpace },
    { id: "parked", group: "Anywhere", keys: ["P"], label: "Show or hide parked tasks", run: toggleParked },
    { id: "nudge", group: "Anywhere", keys: ["n"], label: "Answer the nudge", when: () => Boolean(S.snap && S.snap.nudge && S.snap.nudge.nudge), run: () => { S.nudgeKeys = true; S.focusQuery = ".nudge button"; render(); } },
    ...views.map((v, i) => ({
      id: `view-${v}`, group: "Go to", keys: [v === "settings" ? "," : String(i + 1)], label: viewLabels[v],
      when: () => viewEnabled(v), run: () => showView(v),
    })),
    // Moving around
    { id: "down", group: "Move around", keys: ["j", "ArrowDown"], label: "Next", palette: false, run: () => moveSel("down") },
    { id: "up", group: "Move around", keys: ["k", "ArrowUp"], label: "Previous", palette: false, run: () => moveSel("up") },
    { id: "left", group: "Move around", keys: ["h", "ArrowLeft"], label: "Column to the left", palette: false, when: () => S.view === "board", run: () => moveSel("left") },
    { id: "right", group: "Move around", keys: ["l", "ArrowRight"], label: "Column to the right", palette: false, when: () => S.view === "board", run: () => moveSel("right") },
    { id: "top", group: "Move around", keys: ["g", "Home"], label: "First", palette: false, run: () => moveSel("home") },
    { id: "bottom", group: "Move around", keys: ["G", "End"], label: "Last", palette: false, run: () => moveSel("end") },
    { id: "open", group: "Move around", keys: ["Enter", "o"], label: "Open", palette: false, when: () => !S.sheet && (S.view === "board" || S.view === "plans"), run: () => { const x = t(); if (x) openSheet(x.id); } },
    // The task under the cursor, or in the open sheet
    { id: "right-move", group: "Task", keys: [">", "shift+ArrowRight"], label: "Move right (start, finish)", when: open, run: () => shift(t(), 1) },
    { id: "left-move", group: "Task", keys: ["<", "shift+ArrowLeft"], label: "Move left (back to Todo, reopen)", when: isTask, run: () => shift(t(), -1) },
    { id: "needs", group: "Task", keys: ["!"], label: "Needs you", when: open, run: () => needsYou(t()) },
    { id: "pin", group: "Task", keys: ["t"], label: "Pin to Today or unpin", when: isTask, run: () => pin(t()) },
    { id: "park", group: "Task", keys: ["z"], label: "Park, with a return date", when: open, run: () => parkItem(t()) },
    { id: "drop", group: "Task", keys: ["D"], label: "Let it go (drop)", when: open, run: () => dropItem(t()) },
    { id: "undo", group: "Task", keys: ["u"], label: "Undo Herd's last move", when: isTask, run: () => undoHerd(t()) },
    { id: "box", group: "Task", keys: ["b"], label: "Time box: start 25m, pause or resume", when: () => open() && m.timebox, run: () => timebox(t()) },
    { id: "box-stop", group: "Task", keys: ["B"], label: "Stop the time box", when: () => Boolean(boxOf(t())), run: () => timebox(t(), "cancel") },
    { id: "resume", group: "Task", keys: ["r"], label: "Pick up where you left off", when: isTask, run: () => openSheet(t().id, { focus: "resume" }) },
    { id: "edit", group: "Task", keys: ["e"], label: "Edit", when: () => Boolean(t()) && !listIs("noticed")(), run: () => editItem(t()) },
    { id: "copy", group: "Task", keys: ["y"], label: "Copy as Markdown", when: () => Boolean(t()) && m.handoff, run: () => copyPlan(t()) },
    { id: "copy-path", group: "Task", keys: ["Y"], label: "Copy its file path", when: () => Boolean(t()), run: () => copyPath(t()) },
    // Lists
    { id: "note-promote", group: "Notes", keys: ["p"], label: "Make it a task", when: listIs("notes"), run: () => promote(cur("notes")) },
    { id: "note-file", group: "Notes", keys: ["f"], label: "File under a task", when: listIs("notes"), run: () => fileNote(cur("notes")) },
    { id: "note-clear", group: "Notes", keys: ["x"], label: "Clear", when: listIs("notes"), run: () => clearNote(cur("notes")) },
    { id: "loose-link", group: "Loose ends", keys: ["Enter"], label: "Link to a task", when: listIs("loose"), run: () => linkLoose(cur("loose")) },
    { id: "loose-task", group: "Loose ends", keys: ["p"], label: "Make it a task", when: listIs("loose"), run: () => looseToTask(cur("loose")) },
    { id: "loose-dismiss", group: "Loose ends", keys: ["x"], label: "Dismiss", when: listIs("loose"), run: () => dismissLoose(cur("loose")) },
    { id: "auto-keep", group: "Noticed", keys: ["Enter"], label: "Keep", when: listIs("noticed"), run: () => keep(cur("noticed")) },
    { id: "auto-rename", group: "Noticed", keys: ["e"], label: "Rename", when: listIs("noticed"), run: () => renameItem(cur("noticed")) },
    { id: "auto-dismiss", group: "Noticed", keys: ["x"], label: "Dismiss", when: listIs("noticed"), run: () => dismissAuto(cur("noticed")) },
    // Housekeeping, palette only
    { id: "rescan", group: "Herd", keys: [], label: "Rescan items and repos", run: () => act("Rescanned", () => api("POST", "/v1/rescan")) },
    { id: "restart", group: "Herd", keys: [], label: "Restart the daemon", run: restartDaemon },
    { id: "copy-recap", group: "Herd", keys: [], label: "Copy this week's recap as Markdown", run: copyRecap },
    ...D.spaces.map((sp) => ({ id: `space-${sp}`, group: "Spaces", keys: [], label: `Switch to ${sp}`, when: () => S.space !== sp, run: () => setSpace(sp) })),
    { id: "space-all", group: "Spaces", keys: [], label: "Show all spaces", when: () => Boolean(S.space), run: () => setSpace("") },
  ];
}

function cur(view) {
  const id = S.sel[view];
  if (!id) return null;
  if (view === "loose") return (S.snap.loose_ends || []).find((le) => le.id === id) || null;
  return D.byId.get(id) || null;
}

const typing = (el) => el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName));

document.addEventListener("keydown", (ev) => {
  const k = L.keyName(ev);
  if (S.restarting) return;
  if (k === "mod+k") { ev.preventDefault(); if (S.overlay && S.overlay.source === paletteSource) closeOverlay(); else openPalette(); return; }
  if (S.overlay) { overlayKey(ev, k); return; }
  if (k === "Escape") {
    if (S.nudgeKeys) { S.nudgeKeys = false; render(); return; }
    if (S.sheet && S.sheet.mode) { S.sheet.mode = null; render(); return; }
    if (S.sheet && S.sheet.editing && typing(ev.target)) { S.sheet.editing = false; render(); return; }
    if (S.sheet) { closeSheet(); return; }
    if (typing(ev.target)) { ev.target.blur(); return; }
    return;
  }
  if (S.sheet && k === "Tab") { trapTab(ev, document.querySelector(".sheet")); return; }
  if (typing(ev.target) || ev.isComposing) return;
  if (ev.altKey || (k.startsWith("mod+") && k !== "mod+k")) return;
  if (S.nudgeKeys) {
    const n = S.snap && S.snap.nudge && S.snap.nudge.nudge;
    const a = n && nudgeAnswers.find((x) => x.key === k && n.answers.includes(x.answer));
    if (a) { ev.preventDefault(); answerWith(a); return; }
  }
  // Buttons keep Enter and Space for themselves, except the list rows.
  const onButton = ev.target && ev.target.tagName === "BUTTON" && !ev.target.hasAttribute("data-main");
  if (onButton && (k === "Enter" || k === " ")) return;
  const cmd = commands().find((c) => c.keys.includes(k) && (!c.when || c.when()));
  if (!cmd) return;
  ev.preventDefault();
  cmd.run();
});

function overlayKey(ev, k) {
  const o = S.overlay;
  if (k === "Escape") { ev.preventDefault(); closeOverlay(); return; }
  if (k === "Tab" || k === "shift+Tab") { trapTab(ev, document.querySelector(".dialog")); return; }
  if (o.type !== "chooser") return;
  const flat = chooserEntries(o).flatMap((g) => g.entries);
  if (k === "ArrowDown" || (k === "n" && ev.ctrlKey)) { ev.preventDefault(); o.sel = Math.min(o.sel + 1, flat.length - 1); render(); return; }
  if (k === "ArrowUp" || (k === "p" && ev.ctrlKey)) { ev.preventDefault(); o.sel = Math.max(o.sel - 1, 0); render(); return; }
  if (k === "PageDown") { ev.preventDefault(); o.sel = Math.min(o.sel + 8, flat.length - 1); render(); return; }
  if (k === "PageUp") { ev.preventDefault(); o.sel = Math.max(o.sel - 8, 0); render(); return; }
  if (k === "Enter") {
    ev.preventDefault();
    const e = flat[o.sel];
    if (e) { closeOverlay(); e.run(); }
  }
}

function trapTab(ev, box) {
  if (!box) return;
  const focusable = [...box.querySelectorAll("a[href],button:not([disabled]),input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex='0']")]
    .filter((el) => el.offsetParent !== null);
  if (!focusable.length) return;
  const first = focusable[0];
  const last = focusable[focusable.length - 1];
  if (ev.shiftKey && (document.activeElement === first || !box.contains(document.activeElement))) { ev.preventDefault(); last.focus(); }
  else if (!ev.shiftKey && (document.activeElement === last || !box.contains(document.activeElement))) { ev.preventDefault(); first.focus(); }
}

let chooserCache = { o: null, q: null, server: null, out: [] };
function chooserEntries(o) {
  if (chooserCache.o === o && chooserCache.q === o.q && chooserCache.server === o.server && chooserCache.snap === S.snap) return chooserCache.out;
  const out = o.source(o.q).filter((g) => g.entries.length);
  chooserCache = { o, q: o.q, server: o.server, snap: S.snap, out };
  return out;
}

// ─── The detail sheet ───────────────────────────────────────────────────────

async function openSheet(id, opts = {}) {
  const known = D.byId.get(id);
  if (!S.sheet) S.returnFocus = document.activeElement;
  S.sheet = { id, item: known || null, resume: null, editing: Boolean(opts.editing), mode: null, focus: opts.focus || null };
  S.focusQuery = opts.editing ? ".sheet [name=title]" : ".sheet [data-autofocus]";
  render();
  try {
    const [it, res] = await Promise.all([
      api("GET", `/v1/items/${encodeURIComponent(id)}`),
      mods().session_resume && (!known || known.type === "task")
        ? api("GET", `/v1/items/${encodeURIComponent(id)}/resume`).catch(() => null)
        : Promise.resolve(null),
    ]);
    if (!S.sheet || S.sheet.id !== id) return;
    S.sheet.item = it;
    S.sheet.resume = res;
    if (opts.focus === "resume") S.focusQuery = "#sheet-resume";
    render();
  } catch (err) {
    toast(err.message);
    if (!known) closeSheet();
  }
}

function closeSheet() {
  S.sheet = null;
  const back = S.returnFocus;
  S.returnFocus = null;
  S.focusSel = !back || !back.isConnected;
  render();
  if (back && back.isConnected) requestAnimationFrame(() => back.focus({ preventScroll: true }));
}

// ─── Live updates ───────────────────────────────────────────────────────────

function follow() {
  const es = new EventSource("/v1/events");
  es.onopen = () => { if (!S.live) { S.live = true; render(); refresh(); } };
  es.onerror = () => { if (S.live) { S.live = false; render(); } };
  es.onmessage = soon;
  const plain = ["item.changed", "item.removed", "item.touched", "item.auto_recorded", "nudge.changed",
    "loose_end.added", "loose_end.removed", "timebox.changed", "repo.added", "repo.removed"];
  for (const kind of plain) es.addEventListener(kind, soon);
  es.addEventListener("config.changed", () => { soon(); if (S.view === "settings" && !S.dirty) loadConfig(true); });
  const withItem = (fn) => (m) => { soon(); try { const ev = JSON.parse(m.data); if (ev.item) fn(ev); } catch { /* ignore */ } };
  es.addEventListener("item.started", withItem((ev) => toast(
    `Started ${ev.item.title}${ev.branch ? ` — ${ev.cause || "work"} on ${ev.branch}` : ""}`,
    { label: "Undo", run: () => undoHerd(ev.item) })));
  es.addEventListener("item.swept", withItem((ev) => toast(
    `${ev.item.title} went quiet, so it's back in Todo`, { label: "Undo", run: () => undoHerd(ev.item) })));
  es.addEventListener("item.finished", withItem((ev) => toast(
    `Done: ${ev.item.title}${ev.branch ? ` — ${ev.branch} is merged` : ""}`, { label: "Undo", run: () => undoHerd(ev.item) })));
  es.addEventListener("item.returned", withItem((ev) => toast(`${ev.item.title} is back from parking`)));
  es.addEventListener("digest.ready", (m) => {
    try {
      const d = JSON.parse(m.data).digest;
      const lines = [d.win, d.waiting, d.cold].filter(Boolean);
      if (lines.length) toast(lines.join(" · "));
    } catch { /* ignore */ }
  });
}

// Time boxes count down here, between snapshots.
setInterval(() => { if (S.snap && S.snap.timeboxes.some((b) => b.running)) render(); }, 1000);
setInterval(render, 60000); // ages ("5m") stay true while nothing changes

// ─── Restart ────────────────────────────────────────────────────────────────

const spinnerFrames = [
  "╭────────────────╮\n│  h  e  r  d    │\n│  ━  ━  ━  ━    │\n╰────────────────╯",
  " ╭──────────────╮ \n │  h e r d    ╱│ \n │  ━ ━ ━ ━   ╱ │ \n ╰──────────────╯ ",
  "   ╭──────────╮   \n   │ h e r d ││   \n   │ ─ ─ ─ ─ ││   \n   ╰──────────╯   ",
  "     ╭──────╮     \n     │ herd││     \n     │ ────││     \n     ╰──────╯     ",
  "       ╭──╮       \n       │hd│       \n       │──│       \n       ╰──╯       ",
  "        ╭╮        \n        ││        \n        ││        \n        ╰╯        ",
  "       ╭──╮       \n       │dh│       \n       │··│       \n       ╰──╯       ",
  "     ╭──────╮     \n     ││dreh │     \n     ││···· │     \n     ╰──────╯     ",
  "   ╭──────────╮   \n   ││ d r e h │   \n   ││ · · · · │   \n   ╰──────────╯   ",
  "╭────────────────╮\n│    d  r  e  h  │\n│    ·  ·  ·  ·  │\n╰────────────────╯",
];
let spinIdx = 0;
let spinTimer = null;

async function restartDaemon() {
  S.restarting = true;
  const reduced = matchMedia("(prefers-reduced-motion: reduce)").matches;
  if (!reduced) spinTimer = setInterval(() => { spinIdx = (spinIdx + 1) % spinnerFrames.length; render(); }, 90);
  render();
  const done = (msg) => { clearInterval(spinTimer); S.restarting = false; toast(msg); render(); };
  try { await api("POST", "/v1/restart"); } catch (err) { done(err.message); return; }
  const deadline = now() + 20000;
  await new Promise((r) => setTimeout(r, 400));
  while (now() < deadline) {
    try {
      S.debug = await api("GET", "/v1/debug");
      await loadConfig(true);
      await refresh();
      done("Herd restarted");
      return;
    } catch { await new Promise((r) => setTimeout(r, 300)); }
  }
  done("Herd is taking a while to come back. Refresh in a moment.");
}

async function copyRecap() {
  if (!S.recap) await loadRecap();
  if (!S.recap) return;
  try { await copyText(L.recapToMarkdown(S.recap)); toast("Copied the recap as Markdown"); } catch (err) { toast(err.message); }
}

// ═══ Components ═════════════════════════════════════════════════════════════

const Kbd = (k) => h("kbd", { key: k }, k.replace("mod+", isMac() ? "⌘" : "Ctrl+").replace("shift+", "⇧").replace("Arrow", "").replace("Escape", "Esc"));
const isMac = () => /Mac|iP(hone|ad)/.test(navigator.platform || navigator.userAgent);
const Glyph = (state, label) => h("span", { class: ["glyph", `s-${state}`], "aria-hidden": label ? null : "true", title: label || null }, glyphs[state] || (state === "note" ? "✎" : "·"));
const Age = (iso, skip) => {
  const a = L.ago(iso, now());
  return a ? h("time", { class: "age", datetime: iso, title: L.longDate(iso), "data-age": L.ageTier(iso, now(), skip) || null }, a) : null;
};
const Branch = (b) => (b ? h("span", { class: "chip branch", title: b }, b) : null);
const Path = (p) => {
  const sp = L.shortPath(p);
  // The marks keep a path's slashes in place in the right-to-left box that
  // makes it truncate from the start.
  return sp && sp !== L.projectName(p) ? h("span", { class: "path", title: p }, `\u200e${sp}\u200e`) : null;
};
const Btn = (label, onclick, props = {}) => h("button", { type: "button", onclick, ...props }, label);

function App() {
  if (!S.snap) {
    return h("div", { class: "boot", key: "boot" }, S.error ? [h("p", {}, "Herd's daemon isn't answering."), h("p", { class: "muted" }, S.error), Btn("Try again", refresh)] : "herd");
  }
  const dialogOpen = Boolean(S.overlay || S.sheet || S.restarting);
  return [
    h("div", { key: "shell", class: "shell", inert: dialogOpen ? "" : null, "aria-hidden": dialogOpen ? "true" : null },
      TopBar(),
      h("main", { id: "main", class: ["main", `v-${S.view}`], tabindex: "-1", key: `main-${S.view}` }, View())),
    S.sheet ? Sheet() : null,
    S.overlay ? Overlay() : null,
    S.restarting ? h("div", { key: "restart", class: "restart", role: "alertdialog", "aria-label": "Restarting Herd" },
      h("pre", { "aria-hidden": "true" }, spinnerFrames[spinIdx]), h("p", {}, "Restarting herd…")) : null,
    Toasts(),
  ];
}

function TopBar() {
  const count = (v) => (v === "loose" ? D.counts.loose : v === "noticed" ? D.counts.noticed : 0);
  return h("header", { class: "top" },
    h("div", { class: "brand" },
      h("span", { class: "word" }, "herd"),
      h("span", { class: ["live", S.live && "on"], role: "img", "aria-label": S.live ? "Live" : "Reconnecting", title: S.live ? "Live updates on" : "Reconnecting…" })),
    h("nav", { class: "tabs", "aria-label": "Views" },
      views.filter((v) => v !== "settings" && viewEnabled(v)).map((v) => h("button", {
        key: v, type: "button", class: "tab", "aria-current": S.view === v ? "page" : null,
        "aria-keyshortcuts": String(views.indexOf(v) + 1), onclick: () => showView(v),
      }, viewLabels[v], count(v) ? h("span", { class: "count" }, String(count(v))) : null))),
    h("div", { class: "top-right" },
      TimeboxPill(),
      h("button", { type: "button", class: "search", onclick: () => openPalette(), "aria-keyshortcuts": "Meta+K Control+K /" },
        h("span", { class: "search-icon", "aria-hidden": "true" }, "⌕"),
        h("span", { class: "search-text" }, "Search or run a command"), Kbd("mod+k")),
      SpacePicker(),
      h("button", { type: "button", class: ["icon", S.view === "settings" && "on"], title: "Settings (,)", "aria-label": "Settings", "aria-current": S.view === "settings" ? "page" : null, onclick: () => showView("settings") }, "⚙"),
      h("button", { type: "button", class: "icon", title: "Keyboard shortcuts (?)", "aria-label": "Keyboard shortcuts", onclick: openHelp }, "?")));
}

function SpacePicker() {
  if (!D.spaces.length) return null;
  return h("label", { class: "space" },
    h("span", { class: "sr-only" }, "Space"),
    h("select", { value: S.space, onchange: (e) => setSpace(e.target.value), title: "Space (s cycles)" },
      h("option", { value: "" }, "All spaces"),
      D.spaces.map((s) => h("option", { key: s, value: s, selected: s === S.space }, s))));
}

function TimeboxPill() {
  if (!mods().timebox || !S.snap.timeboxes.length) return null;
  const b = S.snap.timeboxes.find((x) => x.running) || S.snap.timeboxes[0];
  const secs = b.running && b.ends_at ? (Date.parse(b.ends_at) - now()) / 1000 : b.remaining_seconds;
  const pct = b.budget_seconds ? Math.max(0, Math.min(1, 1 - secs / b.budget_seconds)) : 0;
  return h("div", { class: ["timebox", b.running ? "running" : "paused", secs <= 0 && "up"], role: "timer", "aria-label": `Time box for ${b.item.title}` },
    h("span", { class: "tb-ring", style: { "--p": pct.toFixed(3) }, "aria-hidden": "true" }),
    h("button", { type: "button", class: "tb-title", onclick: () => openSheet(b.item.id), title: b.item.title }, b.item.title),
    h("span", { class: "tb-time" }, L.countdown(secs)),
    Btn(b.running ? "Pause" : "Resume", () => timebox(b.item, b.running ? "pause" : "resume"), { class: "ghost xs" }),
    Btn("Stop", () => timebox(b.item, "cancel"), { class: "ghost xs" }));
}

function View() {
  switch (S.view) {
    case "plans": return PlansView();
    case "notes": return NotesView();
    case "loose": return LooseView();
    case "noticed": return NoticedView();
    case "recap": return RecapView();
    case "settings": return SettingsView();
    default: return BoardView();
  }
}

// ─── Board ──────────────────────────────────────────────────────────────────

function BoardView() {
  const empty = D.cols.every((c) => !c.length);
  const rail = Rail();
  return h("div", { class: ["board-wrap", rail.length && "has-rail"] },
    Today(),
    empty ? EmptyBoard() : Board(),
    rail.length ? h("aside", { class: "rail", "aria-label": "Needs a look" }, rail) : null);
}

function Today() {
  if (!D.today.length) return null;
  return h("section", { class: "today", "aria-label": "Today" },
    h("h2", { class: "label" }, "Today"),
    h("ol", {}, D.today.map((e) => h("li", { key: e.id },
      h("button", { type: "button", class: ["today-item", `s-${e.state}`], onclick: () => openSheet(e.id) },
        Glyph(e.state), h("span", { class: "t" }, e.title),
        repoOf(e) ? h("span", { class: "proj" }, L.projectName(repoOf(e))) : null)))));
}

function EmptyBoard() {
  return h("section", { class: "empty" },
    h("p", { class: "empty-title" }, S.space ? `Nothing in ${S.space} yet.` : "A clear board."),
    h("p", { class: "muted" }, "Press ", Kbd("a"), " to add a task, ", Kbd("c"), " to capture a thought, or ", Kbd("mod+k"), " to find anything."));
}

function Board() {
  return h("div", { class: "board", "data-mobile": S.mobileCol },
    h("div", { class: "col-tabs", role: "tablist", "aria-label": "Columns" },
      L.columns.map((col, i) => h("button", {
        key: col, type: "button", role: "tab", "aria-selected": S.mobileCol === col ? "true" : "false",
        onclick: () => { S.mobileCol = col; if (D.cols[i].length) selectBoard({ col: i, row: 0 }, false); else render(); },
      }, L.columnLabels[col], h("span", { class: "count" }, String(D.cols[i].length))))),
    L.columns.map((col, i) => Column(col, i)));
}

function Column(col, i) {
  const groups = D.groups[i];
  const n = D.cols[i].length;
  const grouped = groups.some((g) => g.path);
  const dragFrom = S.dragId && D.byId.get(S.dragId);
  const canDrop = dragFrom && L.dropTarget(dragFrom.column, col);
  return h("section", {
    key: col, class: ["col", `c-${col}`, canDrop && "can-drop", S.mobileCol === col && "mobile-on"], "aria-labelledby": `col-${col}`,
    ondragover: (e) => { if (canDrop) { e.preventDefault(); e.dataTransfer.dropEffect = "move"; } },
    ondrop: (e) => { e.preventDefault(); const it = D.byId.get(S.dragId); S.dragId = null; if (it && canDrop) move(it, canDrop); else render(); },
  },
    h("h2", { id: `col-${col}`, class: "col-head" }, L.columnLabels[col], h("span", { class: "count" }, n ? String(n) : "")),
    n ? h("div", { class: "col-body" }, groups.map((g) => h("div", { key: g.path || "general", class: "group" },
      grouped ? GroupHead(g) : null,
      h("ul", { class: "cards", "aria-label": grouped ? `${L.columnLabels[col]}, ${g.name}` : L.columnLabels[col] },
        g.items.map((e) => Card(D.byId.get(e.id) || e, col)))))) : h("p", { class: "col-empty" }, col === "doing" ? "Nothing in progress." : col === "done" ? "Nothing finished this week yet." : "Nothing waiting."));
}

function GroupHead(g, actions) {
  return h("div", { class: "group-head" },
    g.path ? PinStar(g.path) : null,
    h("span", { class: "gname" }, g.name),
    g.path ? Path(g.path) : null,
    actions ? h("span", { class: "gactions" }, actions) : null);
}

function PinStar(path) {
  const pinned = isPinned(path);
  return h("button", {
    type: "button", class: ["star", pinned && "on"], tabindex: "-1",
    title: pinned ? "Unpin project" : "Pin project to the top", "aria-label": `${pinned ? "Unpin" : "Pin"} ${L.projectName(path)}`, "aria-pressed": String(pinned),
    onclick: (e) => { e.stopPropagation(); act(pinned ? `Unpinned ${L.projectName(path)}` : `Pinned ${L.projectName(path)}`, () => api("POST", "/v1/projects/pin", { path, pinned: !pinned })); },
  }, pinned ? "★" : "☆");
}

function Card(e, col) {
  const sel = S.sel.board === e.id;
  const stamp = e.last_activity || e.updated;
  const box = boxOf(e);
  const label = [e.title, stateLabels[e.state], L.projectName(repoOf(e)), e.links && e.links.branch && `branch ${e.links.branch}`, L.agoText(stamp, now())].filter(Boolean).join(", ");
  return h("li", {
    key: e.id, class: ["card", `s-${e.state}`, sel && "is-sel", e.origin === "auto" && "auto", S.dragId === e.id && "dragging"],
    draggable: "true",
    ondragstart: (ev) => { S.dragId = e.id; ev.dataTransfer.effectAllowed = "move"; ev.dataTransfer.setData("text/plain", e.short_id); render(); },
    ondragend: () => { S.dragId = null; render(); },
  },
    h("button", {
      type: "button", class: "card-main", "data-main": "", tabindex: sel ? "0" : "-1", "aria-label": label,
      onclick: () => { selectBoard(posOf(e.id), false); openSheet(e.id); },
      onfocus: () => { if (!sel) { S.sel.board = e.id; S.pos = posOf(e.id); render(); } },
    },
      Glyph(e.state),
      h("span", { class: "card-title" }, e.title),
      h("span", { class: "card-meta" },
        e.pinned ? h("span", { class: "chip pin", title: "Pinned to Today" }, "today") : null,
        e.origin === "auto" ? h("span", { class: "chip auto" }, "auto") : null,
        box ? h("span", { class: "chip box" }, "⏱") : null,
        Branch(e.links && e.links.branch),
        Age(stamp, col === "done")),
      e.breadcrumb && col !== "done" ? h("span", { class: "crumb" }, e.breadcrumb) : null),
    h("span", { class: "card-moves" },
      L.moveTarget(col, -1) ? Btn("‹", () => shift(e, -1), { class: "ghost xs", tabindex: sel ? "0" : "-1", "aria-label": `Move ${e.title} left`, title: "Move left (<)" }) : null,
      L.moveTarget(col, 1) ? Btn("›", () => shift(e, 1), { class: "ghost xs", tabindex: sel ? "0" : "-1", "aria-label": `Move ${e.title} right`, title: "Move right (>)" }) : null));
}

function posOf(id) {
  for (let c = 0; c < D.cols.length; c++) {
    const r = D.cols[c].indexOf(id);
    if (r >= 0) return { col: c, row: r };
  }
  return S.pos;
}

function Rail() {
  const out = [];
  const n = S.snap.nudge && S.snap.nudge.nudge;
  if (n) out.push(NudgeCard(n));
  if (S.snap.conflicts.length) out.push(Conflicts());
  if (S.snap.drift.length) out.push(Drift());
  const c = S.snap.churn;
  if (c && mods().churn && (c.added || c.removed || c.tokens)) out.push(Churn(c));
  return out;
}

function NudgeCard(n) {
  const answers = nudgeAnswers.filter((a) => n.answers.includes(a.answer));
  return h("section", { key: "nudge", class: ["panel", "nudge", `k-${n.kind}`, S.nudgeKeys && "keys"], "aria-label": "Nudge" },
    h("p", { class: "q" }, h("button", { type: "button", class: "link", onclick: () => openSheet(n.item.id) }, n.question)),
    h("div", { class: "answers" }, answers.map((a) => h("button", { key: a.key + a.answer, type: "button", class: "ghost sm", onclick: () => answerWith(a) },
      S.nudgeKeys ? Kbd(a.key) : null, a.label))),
    S.nudgeKeys ? null : h("p", { class: "hint" }, Kbd("n"), " to answer from the keyboard"));
}

function Conflicts() {
  const cs = S.snap.conflicts;
  return h("section", { key: "conflicts", class: "panel" },
    h("h2", { class: "label" }, cs.length === 1 ? "Edited on two machines" : `${cs.length} edited on two machines`),
    cs.map((c) => h("details", { key: c.id || c.short_id, class: "conflict" },
      h("summary", {}, c.title),
      h("p", { class: "muted" }, "Kept, the later edit:"), h("pre", {}, c.body),
      h("p", { class: "muted" }, `Set aside, from ${c.from}:`), h("pre", {}, c.other),
      h("div", { class: "row" },
        Btn("Keep the later", () => act("Settled", () => api("POST", `/v1/items/${encodeURIComponent(c.id)}/resolve`, { body: c.body })), { class: "sm" }),
        Btn("Use the other", () => act("Settled", () => api("POST", `/v1/items/${encodeURIComponent(c.id)}/resolve`, { body: c.other })), { class: "sm" }),
        Btn("Merge…", () => openPrompt({
          title: `Merge ${c.title}`, label: "Merged text", multiline: true, value: `${c.body.trimEnd()}\n\n${c.other.trimEnd()}\n`, submit: "Save the merge",
          run: (body) => act("Settled", () => api("POST", `/v1/items/${encodeURIComponent(c.id)}/resolve`, { body })),
        }), { class: "sm" })))));
}

function Drift() {
  return h("section", { key: "drift", class: "panel" },
    h("h2", { class: "label" }, "Across machines"),
    h("ul", { class: "plain" }, S.snap.drift.map((w) => h("li", { key: w.name },
      h("strong", {}, w.name), " ", h("span", {}, w.summary),
      h("div", { class: "muted small" }, w.copies.map((c) => `${c.machine}: ${L.shortPath(c.path)}${c.unpushed ? ` (${c.unpushed} unpushed)` : ""}`).join(" · "))))));
}

function Churn(w) {
  const top = Math.max(1, ...w.days.map((d) => d.added + d.removed));
  const names = ["M", "T", "W", "T", "F", "S", "S"];
  return h("section", { key: "churn", class: "panel churn" },
    h("h2", { class: "label" }, "This week"),
    h("div", { class: "bars", role: "img", "aria-label": `Lines per day: ${w.days.map((d, i) => `${names[i]} +${d.added} −${d.removed}`).join(", ")}` },
      w.days.map((d, i) => h("div", { key: String(i), class: "day", title: `+${d.added} −${d.removed}` },
        h("div", { class: "bar" },
          h("span", { class: "add", style: { height: `${(100 * d.added) / top}%` } }),
          h("span", { class: "del", style: { height: `${(100 * d.removed) / top}%` } })),
        h("span", { class: "dl" }, names[i])))),
    h("p", { class: "small" }, `+${w.added} −${w.removed} lines`, w.tokens ? ` · ${L.tokens(w.tokens)} tokens` : ""),
    (w.tools || []).length ? h("ul", { class: "plain small" }, w.tools.map((t) => h("li", { key: t.name },
      h("span", {}, t.name), " ", h("span", { class: "muted" }, [t.added || t.removed ? `+${t.added} −${t.removed}` : "", t.tokens ? `${L.tokens(t.tokens)} tokens` : ""].filter(Boolean).join(" · "))))) : null,
    h("p", { class: "muted small" }, "Lines per tool are approximate: Git doesn't record who typed a line."));
}

// ─── Lists (plans, notes, loose ends, noticed) ──────────────────────────────

function PageHead(title, sub, ...right) {
  return h("div", { class: "page-head" },
    h("div", {}, h("h1", {}, title), sub ? h("p", { class: "muted" }, sub) : null),
    right.length ? h("div", { class: "row" }, right) : null);
}

/** Row is a selectable list entry: a focusable main button plus actions. */
function Row(view, id, { main, actions, cls, onopen }) {
  const sel = S.sel[view] === id;
  return h("li", { key: id, class: ["row-item", sel && "is-sel", cls] },
    h("button", {
      type: "button", class: "row-main", "data-main": "", tabindex: sel ? "0" : "-1",
      onclick: () => { selectIn(view, id, false); if (onopen) onopen(); },
      onfocus: () => { if (!sel) { S.sel[view] = id; render(); } },
    }, main),
    actions ? h("span", { class: "row-actions" }, actions.filter(Boolean).map((a) => ({ ...a, props: { ...a.props, tabindex: sel ? "0" : "-1" } }))) : null);
}

function Empty(text) {
  return h("div", { class: "empty" }, h("p", { class: "muted" }, text));
}

function PlansView() {
  const by = h("label", { class: "inline" }, "Made by ",
    h("select", { value: S.graphBy, onchange: (e) => { S.graphBy = e.target.value; pref.set("graphBy", S.graphBy); loadGraph().then(() => { reconcileSelection(); render(); }); } },
      h("option", { value: "", selected: S.graphBy === "" }, "people and tools"),
      h("option", { value: "people", selected: S.graphBy === "people" }, "people"),
      h("option", { value: "tools", selected: S.graphBy === "tools" }, "tools")));
  const head = PageHead("Plans", "Every open task by repo, with who made it and who else worked on it.", by);
  if (!S.graph) return [head, Empty("Loading…")];
  if (!D.plans.length) return [head, Empty("No open plans here.")];
  return [head, h("div", { class: "groups" }, D.plans.map((g) => h("section", { key: g.key, class: "group-card" },
    GroupHead(g),
    h("ul", { class: "rows" }, g.items.map((n) => {
      const it = D.byId.get(n.id);
      const folded = [
        n.commits && L.plural(n.commits, "commit"), n.sessions && L.plural(n.sessions, "session"),
        n.handoffs && `sent ${n.handoffs}×`, n.tokens && `${L.tokens(n.tokens)} tokens`,
      ].filter(Boolean).join(" · ");
      const who = L.shortAuthor(n.created_by);
      return Row("plans", n.id, {
        onopen: () => openSheet(n.id),
        main: [Glyph(n.state, stateLabels[n.state]), h("span", { class: "title" }, n.title),
          h("span", { class: ["chip", n.created_by === "you" ? "person" : "tool"] }, who),
          n.worked_on && n.worked_on.length ? h("span", { class: "muted small" }, `also ${n.worked_on.map(L.shortAuthor).join(", ")}`) : null,
          folded ? h("span", { class: "muted small" }, folded) : null,
          n.notesOn.length ? h("span", { class: "muted small" }, L.plural(n.notesOn.length, "note")) : null,
          it ? Age(it.updated) : null],
        actions: n.plan && mods().handoff ? [Btn("Copy", () => copyPlan(n), { class: "ghost xs", title: "Copy as Markdown (y)" })] : null,
      });
    }))))), Legend([["Enter", "open"], ["y", "copy"], [">", "move right"]])];
}

function NotesView() {
  const nc = notesCfg();
  const qc = mods().quick_capture;
  const head = PageHead("Notes", qc ? "Half-thoughts land in the inbox. Make them tasks, file them, or clear them." : "Notes on your tasks.",
    Btn(qc ? "Capture" : "Add note", captureNote, { class: "primary sm", title: "c" }));
  if (!nc.show) return [head, Empty("Notes are switched off in Settings.")];
  if (!D.notes.length) return [head, Empty(qc ? "No notes yet. Press c to capture one." : "No notes yet.")];
  return [head, h("div", { class: "groups" }, D.notes.map((g) => h("section", { key: g.key, class: "group-card" },
    h("div", { class: "group-head" },
      g.parent ? Glyph(g.parent.state) : null,
      g.parent ? h("button", { type: "button", class: "link gname", tabindex: "-1", onclick: () => openSheet(g.parent.id) }, g.name) : h("span", { class: "gname" }, `${g.name} `, h("span", { class: "count" }, String(g.items.length))),
      g.path ? Path(g.path) : null),
    h("ul", { class: "rows" }, g.items.map((n) => Row("notes", n.id, {
      main: [h("span", { class: "title" }, n.title), !n.parent && n.links && n.links.repo ? Path(n.links.repo) : null,
        n.author && n.author !== "you" ? h("span", { class: "chip tool" }, L.shortAuthor(n.author)) : null, Age(n.updated)],
      actions: qc ? [
        Btn("Task", () => promote(n), { class: "ghost xs", title: "Make it a task (p)" }),
        D.openTasks.length ? Btn("File", () => fileNote(n), { class: "ghost xs", title: "File under a task (f)" }) : null,
        Btn("Clear", () => clearNote(n), { class: "ghost xs", title: "Clear (x)" }),
      ] : null,
    })))))), qc ? Legend([["p", "make task"], ["f", "file"], ["x", "clear"]]) : null];
}

function LooseView() {
  const head = PageHead("Loose ends", "Work Herd couldn't link to a task, and work left lying around. Herd never touches it.");
  if (!D.loose.length) return [head, Empty("No loose ends. Everything is accounted for.")];
  return [head, h("div", { class: "groups" }, D.loose.map((g) => h("section", { key: g.path || "general", class: "group-card" },
    GroupHead(g, [ConfirmBtn(`Dismiss all ${g.items.length}`, `Dismiss ${g.items.length}?`, () => act(`Dismissed ${L.plural(g.items.length, "loose end")} in ${g.name}`,
      () => (g.path ? api("POST", "/v1/loose-ends/dismiss-repo", { repo: g.path }) : Promise.all(g.items.map((le) => api("POST", `/v1/loose-ends/${encodeURIComponent(le.id)}/dismiss`))))))]),
    h("ul", { class: "rows" }, g.items.map((le) => Row("loose", le.id, {
      onopen: null,
      main: [Branch(le.branch), h("span", { class: "title" }, le.subject || "(no subject)"), h("span", { class: "chip" }, L.leftoverLabel(le)),
        le.worktree ? Path(le.worktree) : null, Age(le.at)],
      actions: [
        Btn("Task", () => looseToTask(le), { class: "ghost xs", title: "Make it a task (p)" }),
        D.openTasks.length ? Btn("Link", () => linkLoose(le), { class: "ghost xs", title: "Link to a task (Enter)" }) : null,
        Btn("Dismiss", () => dismissLoose(le), { class: "ghost xs", title: "Dismiss (x)" }),
      ],
    })))))), Legend([["Enter", "link"], ["p", "make task"], ["x", "dismiss"]])];
}

function NoticedView() {
  const n = D.counts.noticed;
  const head = PageHead(n ? `Herd noticed ${L.plural(n, "thing")}` : "Noticed", "Work you didn't write down. Keep what's real; dismiss the rest and Herd won't record it again.");
  if (!n) return [head, Empty(mods().auto_record ? "Nothing new." : "Auto-recording is off. Switch it on in Settings.")];
  return [head, h("div", { class: "groups" }, D.noticed.map((g) => h("section", { key: g.path || "general", class: "group-card" },
    GroupHead(g, g.items.length > 1 ? [
      Btn(`Keep all ${g.items.length}`, () => act(`Kept ${L.plural(g.items.length, "task")}`, () => Promise.all(g.items.map((it) => api("POST", itemPath(it, "/keep"))))), { class: "ghost xs" }),
      ConfirmBtn(`Dismiss all ${g.items.length}`, `Dismiss ${g.items.length}?`, () => act(`Dismissed ${L.plural(g.items.length, "task")}`, () => Promise.all(g.items.map((it) => api("POST", itemPath(it, "/dismiss")))))),
    ] : null),
    h("ul", { class: "rows" }, g.items.map((it) => Row("noticed", it.id, {
      main: [Glyph(it.state, stateLabels[it.state]), h("span", { class: "title" }, it.title), Branch(it.links && it.links.branch),
        it.author && it.author !== "you" ? h("span", { class: "chip tool" }, L.shortAuthor(it.author)) : null, Age(it.updated)],
      actions: [
        Btn("Keep", () => keep(it), { class: "ghost xs", title: "Keep (Enter)" }),
        Btn("Rename", () => renameItem(it), { class: "ghost xs", title: "Rename (e)" }),
        Btn("Dismiss", () => dismissAuto(it), { class: "ghost xs", title: "Dismiss (x)" }),
      ],
    })))))), Legend([["Enter", "keep"], ["e", "rename"], ["x", "dismiss"]])];
}

function Legend(pairs) {
  return h("p", { class: "legend", "aria-hidden": "true" }, pairs.map(([k, what]) => h("span", { key: k }, Kbd(k), " ", what)), h("span", { key: "more" }, Kbd("?"), " all keys"));
}

const armed = new Map();
function ConfirmBtn(label, confirm, run) {
  const key = label;
  const on = armed.has(key);
  return h("button", {
    key, type: "button", class: ["ghost", "xs", on && "armed"],
    onclick: () => {
      if (on) { clearTimeout(armed.get(key)); armed.delete(key); run(); render(); return; }
      armed.set(key, setTimeout(() => { armed.delete(key); render(); }, 4000));
      render();
    },
  }, on ? confirm : label);
}

// ─── Recap ──────────────────────────────────────────────────────────────────

function RecapView() {
  const r = S.recap;
  const sel = (value, options, onchange) => h("select", { value, onchange }, options.map(([v, l]) => h("option", { key: v, value: v, selected: String(value) === v }, l)));
  const controls = [
    h("label", { class: "inline" }, "By ", sel(S.recapBy, [["project", "project"], ["day", "day"], ["tool", "tool"]],
      (e) => { S.recapBy = e.target.value; pref.set("recapBy", S.recapBy); loadRecap().then(render); })),
    h("label", { class: "inline" }, "Week ", sel(String(S.recapBack), [["0", "this week"], ["1", "last week"], ["2", "2 weeks ago"], ["3", "3 weeks ago"]],
      (e) => { S.recapBack = Number(e.target.value); pref.set("recapBack", e.target.value); loadRecap().then(render); })),
    Btn("Copy Markdown", copyRecap, { class: "sm", disabled: !r }),
  ];
  const head = PageHead("Recap", r && r.from ? `Week of ${L.longDate(r.from)}` : "A calm look back at the week.", ...controls);
  if (!r) return [head, Empty("Loading…")];
  const lists = [["Wins", r.wins], ["Let go on purpose", r.let_go], ["Went cold", r.went_cold]].filter(([, xs]) => xs && xs.length);
  const rows = r.rows || [];
  const cell = (x) => [h("td", { class: "num" }, String(x.moved)), h("td", { class: "num" }, String(x.done)),
    h("td", { class: "num" }, x.added || x.removed ? `+${x.added} −${x.removed}` : "—"), h("td", { class: "num" }, x.tokens ? L.tokens(x.tokens) : "—")];
  const foot = [r.loose_ends ? `${L.plural(r.loose_ends, "loose end")} noticed this week.` : "", r.across_machines && r.across_machines.length ? `Across machines: ${r.across_machines.join("; ")}` : ""].filter(Boolean);
  if (!lists.length && !rows.length && !foot.length) return [head, Empty("A quiet week. Nothing recorded yet.")];
  return [head,
    lists.length ? h("div", { class: "recap-lists" }, lists.map(([title, xs]) => h("section", { key: title, class: "group-card pad" },
      h("h2", { class: "label" }, `${title} · ${xs.length}`), h("ul", { class: "plain" }, xs.map((x, i) => h("li", { key: String(i) }, x)))))) : null,
    rows.length ? h("section", { class: "group-card pad" },
      h("table", { class: "table" },
        h("thead", {}, h("tr", {}, h("th", {}, r.by || "project"), ["Moved", "Done", "Lines", "Tokens"].map((t) => h("th", { key: t, class: "num" }, t)))),
        h("tbody", {}, rows.map((x) => h("tr", { key: x.name }, h("td", {}, x.name), cell(x))),
          r.total ? h("tr", { class: "total" }, h("td", {}, r.total.name || "Total"), cell(r.total)) : null))) : null,
    foot.length ? h("p", { class: "muted" }, foot.join(" · ")) : null];
}

// ─── Detail sheet ───────────────────────────────────────────────────────────

function Sheet() {
  const sh = S.sheet;
  const it = sh.item;
  const res = sh.resume;
  const close = Btn("×", closeSheet, { class: "icon", "aria-label": "Close", title: "Close (Esc)" });
  if (!it) {
    return [h("div", { key: "scrim", class: "scrim", onclick: closeSheet }),
      h("aside", { key: "sheet", class: "sheet", role: "dialog", "aria-modal": "true", "aria-label": "Loading" }, h("div", { class: "sheet-head" }, h("p", { class: "muted" }, "Loading…"), close))];
  }
  const isTask = it.type === "task";
  const repo = (it.links && it.links.repo) || (res && res.repo) || "";
  const branch = (it.links && it.links.branch) || (res && res.branch) || "";
  const wt = (it.links && it.links.worktree) || (res && res.worktree) || "";
  // A repo's main checkout is its own worktree; only show a separate one.
  const worktree = wt && wt.replace(/^\/private(?=\/)/, "").replace(/\/+$/, "") !== repo.replace(/\/+$/, "") ? wt : "";
  const file = it.plan_source || it.file_path || "";
  const open = isTask && it.column !== "done";
  const box = boxOf(it);
  const a = (label, key, run, props = {}) => h("button", { key: label, type: "button", class: ["sm", props.primary ? "primary" : "ghost"], onclick: run, "aria-keyshortcuts": key || null, title: key ? `${label} (${key})` : label }, label, key ? Kbd(key) : null);
  const kids = S.snap.items.filter((n) => n.type === "note" && n.parent === it.id);

  return [
    h("div", { key: "scrim", class: "scrim", onclick: closeSheet }),
    h("aside", { key: "sheet", class: "sheet", role: "dialog", "aria-modal": "true", "aria-labelledby": "sheet-title" },
      h("div", { class: "sheet-head" },
        h("div", { class: "sheet-title" },
          Glyph(it.type === "note" ? "note" : it.state, stateLabels[it.state]),
          h("div", {},
            h("h2", { id: "sheet-title", tabindex: "-1", "data-autofocus": "" }, it.title),
            h("p", { class: "muted small" }, [isTask ? stateLabels[it.state] : "Note", it.short_id, it.origin === "auto" ? "recorded by Herd" : "",
              it.author && it.author !== "you" ? `by ${L.shortAuthor(it.author)}` : "", it.updated ? `updated ${L.agoText(it.updated, now())}` : "",
              (it.spaces || []).join(", "), (it.tags || []).map((t) => `#${t}`).join(" ")].filter(Boolean).join(" · ")))),
        close),
      h("div", { class: "sheet-body" },
        sh.editing ? EditForm(it) : null,
        !sh.editing && isTask ? h("div", { class: "actions", role: "toolbar", "aria-label": "Actions" },
          L.moveTarget(it.column, 1) ? a(`→ ${stateLabels[L.moveTarget(it.column, 1)]}`, ">", () => shift(it, 1), { primary: true }) : null,
          L.moveTarget(it.column, -1) ? a(`← ${stateLabels[L.moveTarget(it.column, -1)]}`, "<", () => shift(it, -1)) : null,
          open ? a(it.state === "needs_you" ? "Not waiting" : "Needs you", "!", () => needsYou(it)) : null,
          a(it.pinned ? "Unpin Today" : "Pin to Today", "t", () => pin(it)),
          open ? a(it.state === "parked" ? "Unpark" : "Park", "z", () => parkItem(it)) : null,
          open ? a("Let go", "D", () => dropItem(it)) : null,
          a("Edit", "e", () => { sh.editing = true; S.focusQuery = ".sheet [name=title]"; render(); }),
          it.origin === "auto" ? a("Keep", "", () => keep(it)) : null,
          it.origin === "auto" ? a("Dismiss", "", () => dismissAuto(it).then(closeSheet)) : null,
          mods().handoff ? a("Copy", "y", () => copyPlan(it)) : null,
          a("Undo Herd's move", "u", () => undoHerd(it))) : null,
        !sh.editing && !isTask ? h("div", { class: "actions" },
          a("Edit", "e", () => { sh.editing = true; render(); }),
          mods().quick_capture ? a("Make task", "", () => promote(it).then(closeSheet)) : null) : null,
        open && mods().timebox ? h("section", { class: "block" },
          h("h3", { class: "label" }, "Time box"),
          h("div", { class: "row" }, !box
            ? [a("Start 25m", "b", () => timebox(it, "start", "25m")), a("50m", "", () => timebox(it, "start", "50m")), a("90m", "", () => timebox(it, "start", "90m"))]
            : [h("span", { class: "tb-time big" }, L.countdown(box.running && box.ends_at ? (Date.parse(box.ends_at) - now()) / 1000 : box.remaining_seconds)),
              a(box.running ? "Pause" : "Resume", "b", () => timebox(it)), a("+10m", "", () => timebox(it, "extend", "10m")), a("Stop", "B", () => timebox(it, "cancel"))])) : null,
        repo || branch || worktree || file ? h("dl", { class: "kv" },
          repo ? [h("dt", {}, "Project"), h("dd", { title: repo }, L.shortPath(repo))] : null,
          branch ? [h("dt", {}, "Branch"), h("dd", {}, h("span", { class: "chip branch" }, branch))] : null,
          worktree ? [h("dt", {}, "Worktree"), h("dd", { title: worktree }, L.shortPath(worktree))] : null,
          file ? [h("dt", {}, it.plan_source ? "Plan file" : "File"), h("dd", { title: file }, h("button", { type: "button", class: "link mono", onclick: () => copyPath(it), title: "Copy the path (Y)" }, L.shortPath(file)))] : null) : null,
        !sh.editing && (it.breadcrumb || (res && res.breadcrumb)) ? h("section", { class: "block" },
          h("h3", { class: "label" }, "Where you got to"), h("p", { class: "crumb-big" }, it.breadcrumb || res.breadcrumb)) : null,
        res && ((res.commits && res.commits.length) || (res.changes && res.changes.length) || res.repo_error || res.last_note) ? h("section", { class: "block", id: "sheet-resume", tabindex: "-1" },
          h("h3", { class: "label" }, "Pick up where you left off"),
          res.commits && res.commits.length ? h("ul", { class: "mono-list" }, res.commits.map((c) => h("li", { key: c.hash }, h("span", { class: "hash" }, (c.hash || "").slice(0, 7)), " ", c.subject, c.time ? h("span", { class: "muted" }, ` · ${L.agoText(c.time, now())}`) : null))) : null,
          res.changes && res.changes.length ? h("ul", { class: "mono-list" }, res.changes.map((c) => h("li", { key: c.path }, h("span", { class: "code" }, c.code), " ", c.path))) : null,
          res.last_note ? h("p", { class: "small" }, h("span", { class: "muted" }, "Last note: "), res.last_note.title) : null,
          res.repo_error ? h("p", { class: "muted small" }, `Couldn't read the repo: ${res.repo_error}`) : null) : null,
        !sh.editing && it.body && it.body.trim() ? h("section", { class: "block" }, h("h3", { class: "label" }, it.plan ? "Plan" : "Body"), h("pre", { class: "body" }, it.body.trim())) : null,
        it.drop_reason ? h("section", { class: "block" }, h("h3", { class: "label" }, "Why it was let go"), h("p", {}, it.drop_reason)) : null,
        it.park_until ? h("p", { class: "muted small" }, `Parked until ${L.longDate(`${it.park_until}T00:00:00Z`)}`) : null,
        isTask && notesCfg().show ? h("section", { class: "block" },
          h("h3", { class: "label" }, `Notes · ${kids.length}`),
          kids.length ? h("ul", { class: "plain notes" }, kids.map((n) => h("li", { key: n.id }, n.title, " ", h("span", { class: "muted small" }, [L.shortAuthor(n.author) !== "you" ? L.shortAuthor(n.author) : "", L.agoText(n.updated, now())].filter(Boolean).join(" · "))))) : null,
          h("form", { class: "inline-form", onsubmit: (e) => { e.preventDefault(); const f = e.target.elements.note; const v = f.value.trim(); if (v) addNote(it, v).then(() => { f.value = ""; }); } },
            h("input", { name: "note", autocomplete: "off", placeholder: "Add a note…", "aria-label": `Add a note to ${it.title}` }),
            h("button", { type: "submit", class: "sm" }, "Add"))) : null)),
  ];
}

function EditForm(it) {
  const branch = (it.links && it.links.branch) || "";
  return h("form", {
    class: "edit", key: `edit-${it.id}`,
    onsubmit: (e) => {
      e.preventDefault();
      const f = e.target.elements;
      const patchBody = {
        title: f.title.value.trim(),
        breadcrumb: f.breadcrumb ? f.breadcrumb.value.trim() : undefined,
        body: f.body.value,
        tags: f.tags.value.split(",").map((s) => s.trim().replace(/^#/, "")).filter(Boolean),
      };
      if (f.branch && f.branch.value.trim() !== branch) patchBody.links = { branch: f.branch.value.trim() };
      if (!patchBody.title) return;
      act("Saved", () => api("PATCH", itemPath(it), patchBody)).then((ok) => {
        if (ok && S.sheet) { S.sheet.editing = false; openSheet(it.id); }
      });
    },
    onkeydown: (e) => { if (L.keyName(e) === "mod+Enter") { e.preventDefault(); e.currentTarget.requestSubmit(); } },
  },
    h("label", {}, "Title", h("input", { name: "title", value: it.title, required: true, autocomplete: "off" })),
    it.type === "task" ? h("label", {}, "Where you got to", h("input", { name: "breadcrumb", value: it.breadcrumb || "", placeholder: "Next step is…", autocomplete: "off" })) : null,
    it.type === "task" ? h("label", {}, "Branch", h("input", { name: "branch", value: branch, placeholder: "feat/branch-name", autocomplete: "off", class: "mono" })) : null,
    h("label", {}, "Tags", h("input", { name: "tags", value: (it.tags || []).join(", "), placeholder: "comma, separated", autocomplete: "off" })),
    h("label", {}, "Body", h("textarea", { name: "body", value: it.body || "", rows: "10", class: "mono" })),
    h("div", { class: "row" },
      h("button", { type: "submit", class: "primary sm" }, "Save ", Kbd("mod+Enter")),
      Btn("Cancel", () => { S.sheet.editing = false; render(); }, { class: "ghost sm" })));
}

// ─── Overlays ───────────────────────────────────────────────────────────────

function Overlay() {
  const o = S.overlay;
  const body = o.type === "chooser" ? Chooser(o) : o.type === "prompt" ? Prompt(o) : Help();
  return [
    h("div", { key: "ov-scrim", class: "scrim center", onclick: closeOverlay }),
    h("div", { key: `ov-${o.type}`, class: ["dialog", `d-${o.type}`], role: "dialog", "aria-modal": "true", "aria-label": o.title || "Keyboard shortcuts" }, body),
  ];
}

function Chooser(o) {
  const groups = chooserEntries(o);
  const flat = groups.flatMap((g) => g.entries);
  if (o.sel >= flat.length) o.sel = Math.max(0, flat.length - 1);
  let i = -1;
  const active = flat[o.sel];
  return [
    h("div", { class: "chooser-input" },
      h("span", { class: "search-icon", "aria-hidden": "true" }, "⌕"),
      h("input", {
        "data-autofocus": "", value: o.q, placeholder: o.placeholder, autocomplete: "off", spellcheck: "false",
        role: "combobox", "aria-expanded": "true", "aria-controls": "chooser-list", "aria-activedescendant": active ? `opt-${o.sel}` : null, "aria-label": o.title,
        oninput: (e) => { o.q = e.target.value; o.sel = 0; if (o.source === paletteSource) searchServer(o.q); render(); },
      }),
      h("kbd", {}, "Esc")),
    o.chips && !o.q ? h("div", { class: "chips" }, L.searchChips.map((c) => h("button", {
      key: c, type: "button", class: "chip-btn", tabindex: "-1",
      onclick: () => { o.q = L.toggleToken(o.q, c); o.sel = 0; searchServer(o.q); S.focusQuery = ".chooser-input input"; render(); },
    }, c))) : null,
    h("div", { class: "chooser-list", id: "chooser-list", role: "listbox", "aria-label": o.title },
      flat.length ? groups.map((g) => h("div", { key: g.group, role: "group", "aria-label": g.group },
        h("p", { class: "label", "aria-hidden": "true" }, g.group),
        g.entries.map((e) => {
          i += 1;
          const idx = i;
          return h("div", {
            key: e.id, id: `opt-${idx}`, role: "option", "aria-selected": idx === o.sel ? "true" : "false",
            class: ["opt", idx === o.sel && "on"],
            ref: idx === o.sel ? (el) => el.scrollIntoView({ block: "nearest" }) : null,
            onmousemove: () => { if (o.sel !== idx) { o.sel = idx; render(); } },
            onclick: () => { closeOverlay(); e.run(); },
          },
            h("span", { class: ["glyph", e.state && `s-${e.state}`], "aria-hidden": "true" }, e.glyph),
            h("span", { class: "opt-label" }, e.label),
            e.hint ? h("span", { class: "opt-hint" }, e.hint) : null,
            e.keys && e.keys.length ? h("span", { class: "opt-keys" }, Kbd(e.keys[0])) : e.meta ? h("span", { class: "opt-meta" }, e.meta) : null);
        }))) : h("p", { class: "muted pad" }, o.q ? "Nothing matches." : "Start typing.")),
    h("div", { class: "chooser-foot", "aria-hidden": "true" }, Kbd("↑"), Kbd("↓"), " move ", Kbd("Enter"), " open ", o.source === paletteSource ? [Kbd(">"), " commands only"] : null),
  ];
}

function Prompt(o) {
  const submit = (e) => {
    e.preventDefault();
    const v = (o.value || "").trim();
    if (!v && !o.inputType) return;
    closeOverlay();
    o.run(v, o.extra);
  };
  const field = o.multiline
    ? h("textarea", { "data-autofocus": "", value: o.value, rows: "10", oninput: (e) => { o.value = e.target.value; }, "aria-label": o.label })
    : h("input", {
      "data-autofocus": "", type: o.inputType || "text", min: o.min || null, value: o.value, placeholder: o.placeholder || "", autocomplete: "off",
      required: !o.inputType, "aria-label": o.label, oninput: (e) => { o.value = e.target.value; },
    });
  // Enter submits from any field; a date input otherwise keeps it.
  const enter = (e) => {
    const k = L.keyName(e);
    if ((k === "Enter" && e.target.tagName === "INPUT") || k === "mod+Enter") { e.preventDefault(); e.currentTarget.requestSubmit(); }
  };
  return h("form", { class: "prompt", onsubmit: submit, onkeydown: enter, key: o.title },
    h("h2", {}, o.title),
    h("label", { class: "muted small" }, o.label),
    field,
    o.choices ? h("div", { class: "row" }, o.choices.map(([label, days]) => Btn(label, () => {
      o.value = new Date(now() + days * 86400000).toISOString().slice(0, 10);
      S.focusQuery = ".d-prompt [data-autofocus]"; // so Enter submits
      render();
    }, { class: "ghost xs", key: label }))) : null,
    o.select ? h("label", { class: "inline" }, o.select.label, " ",
      h("select", { value: o.extra, onchange: (e) => { o.extra = e.target.value; } },
        o.select.options.map(([v, l]) => h("option", { key: v || "none", value: v, selected: o.extra === v }, l)))) : null,
    h("div", { class: "row end" },
      Btn("Cancel", closeOverlay, { class: "ghost sm" }),
      h("button", { type: "submit", class: "primary sm" }, o.submit || "OK", " ", Kbd("Enter"))));
}

function Help() {
  const groups = new Map();
  for (const c of commands()) {
    if (!c.keys.length) continue;
    if (!groups.has(c.group)) groups.set(c.group, []);
    groups.get(c.group).push(c);
  }
  groups.set("Dialogs", [
    { id: "d1", keys: ["Escape"], label: "Close, go back" },
    { id: "d2", keys: ["mod+Enter"], label: "Save an edit" },
    { id: "d3", keys: ["Tab"], label: "Next control (focus stays in the dialog)" },
  ]);
  return [
    h("div", { class: "help-head" }, h("h2", {}, "Keyboard"), Btn("×", closeOverlay, { class: "icon", "aria-label": "Close", "data-autofocus": "" })),
    h("div", { class: "help-grid" }, [...groups].map(([g, cs]) => h("section", { key: g },
      h("h3", { class: "label" }, g),
      h("dl", {}, cs.map((c) => [h("dt", { key: `${c.id}-k` }, c.keys.slice(0, 2).map(Kbd)), h("dd", { key: `${c.id}-d` }, c.label)]))))),
    h("p", { class: "muted small" }, "The same keys work in the TUI (herd tui). Task keys act on the selected card, or on the open task."),
  ];
}

function Toasts() {
  return h("div", { key: "toasts", class: "toasts" }, S.toasts.map((t) => h("div", { key: String(t.id), class: "toast" },
    h("span", {}, t.text),
    t.action ? Btn(t.action.label, () => { dismissToast(t.id); t.action.run(); }, { class: "ghost xs" }) : null,
    Btn("×", () => dismissToast(t.id), { class: "ghost xs", "aria-label": "Dismiss" }))));
}

// ─── Settings ───────────────────────────────────────────────────────────────

const moduleMeta = [
  ["quick_capture", "Quick capture", "Capture notes, then promote, file or clear them."],
  ["timebox", "Time-boxing", "Focus timers on tasks with a gentle time's-up question."],
  ["session_resume", "Session resume", "Recent commits and uncommitted files on each task."],
  ["auto_record", "Auto-recording", "Notice unrecorded work and offer Keep or Dismiss."],
  ["handoff", "Copy plans", "Copy plans as Markdown, or their file paths."],
  ["churn", "Code churn", "Lines added and removed this week, on the board."],
  ["token_spend", "Token spend", "AI tool token counts in churn and the recap."],
  ["mcp", "MCP server", "Let tools report plans and notes through herd mcp."],
  ["discovery", "Repo discovery", "Find Git repos under your scan paths.", true],
  ["worktrees_and_stashes", "Loose ends", "Stale worktrees, old stashes and unpushed commits.", true],
  ["file_save", "File saves", "Settled saves count as activity on linked tasks.", true],
  ["local_llm", "Local LLM titles", "A local model tidies auto-recorded titles.", true],
  ["divergence", "Repo divergence", "Repos that differ across your mesh machines."],
  ["duplicate_repos", "Duplicate repos", "The same repo on more than one machine."],
];

function SettingsView() {
  const tabs = [["general", "General"], ["projects", "Projects & spaces"], ["debug", "Logs & debug"], ["yaml", "Raw YAML"]];
  const editable = Boolean(S.cfg && S.cfg.editable);
  const saveBar = (S.settingsTab === "general" || S.settingsTab === "yaml") && S.cfg ? [
    Btn("Revert", () => { resetDraft(); S.banner = null; render(); }, { class: "ghost sm", disabled: !editable || !S.dirty }),
    Btn("Save", () => saveSettings(false), { class: "sm", disabled: !editable || !S.dirty }),
    Btn("Save & restart", () => saveSettings(true), { class: "primary sm", disabled: !editable }),
  ] : [];
  return [
    PageHead("Settings", S.cfg ? `${L.shortPath(S.cfg.path)}${editable ? "" : " (read-only)"}` : "Machine configuration", ...saveBar),
    h("nav", { class: "subtabs", "aria-label": "Settings sections" }, tabs.map(([k, l]) => h("button", {
      key: k, type: "button", "aria-current": S.settingsTab === k ? "page" : null,
      onclick: () => { S.settingsTab = k; pref.set("settingsTab", k); if (k === "debug") loadDebug().then(render); render(); },
    }, l))),
    S.banner ? h("p", { class: ["banner", S.banner.kind], role: "status" }, S.banner.text) : null,
    !S.cfg ? Empty("Loading configuration…")
      : S.settingsTab === "projects" ? SettingsProjects(editable)
        : S.settingsTab === "debug" ? SettingsDebug()
          : S.settingsTab === "yaml" ? h("textarea", { class: "yaml mono", value: S.yaml, spellcheck: "false", "aria-label": "config.yaml", readonly: editable ? null : "", oninput: (e) => { S.yaml = e.target.value; S.dirty = true; render(); } })
            : SettingsGeneral(),
  ];
}

function Toggle(label, desc, value, set, restart) {
  return h("label", { class: "toggle", key: label },
    h("input", { type: "checkbox", role: "switch", checked: Boolean(value), onchange: (e) => { set(e.target.checked); S.dirty = true; render(); } }),
    h("span", { class: "switch", "aria-hidden": "true" }),
    h("span", { class: "tt" }, h("span", { class: "tl" }, label, restart ? h("span", { class: "chip" }, "restart") : null), desc ? h("span", { class: "td" }, desc) : null));
}

function Field(label, value, set, opts = {}) {
  const props = { value: value ?? "", placeholder: opts.placeholder || "", autocomplete: "off", oninput: (e) => { set(opts.number ? Number(e.target.value) : e.target.value); S.dirty = true; } };
  return h("label", { class: "field", key: label }, h("span", {}, label),
    opts.multiline ? h("textarea", { ...props, rows: "3", class: "mono" }) : h("input", { ...props, type: opts.number ? "number" : opts.type || "text", min: opts.number ? "0" : null, class: opts.mono ? "mono" : null }));
}

const lines = (s) => (s || "").split(/\r?\n/).map((x) => x.trim()).filter(Boolean);

function SettingsGeneral() {
  const d = S.draft;
  if (!d) return Empty("Loading…");
  const card = (title, ...kids) => h("section", { class: "group-card pad", key: title }, h("h2", { class: "label" }, title), kids);
  const keySet = Boolean(d.llm.api_key_set) && !S.keyClear;
  return h("div", { class: "settings" },
    card("Modules", h("p", { class: "muted small" }, "Switching a module off hides its views and buttons straight away. Ones marked restart apply after Save & restart."),
      h("div", { class: "grid" }, moduleMeta.map(([k, l, desc, restart]) => Toggle(l, desc, d.modules[k], (v) => { d.modules[k] = v; }, restart)))),
    card("Board and notes",
      h("div", { class: "grid" },
        Field("Doing timeout", d.board.doing_timeout, (v) => { d.board.doing_timeout = v; }, { placeholder: "3d" }),
        Field("Cold nudge after", d.board.cold_nudge_after, (v) => { d.board.cold_nudge_after = v; }, { placeholder: "14d" })),
      h("div", { class: "grid" },
        Toggle("Show notes", "The Notes view and notes on tasks.", d.notes.show, (v) => { d.notes.show = v; }),
        Toggle("Nest under tasks", "Group notes beneath their task.", d.notes.nest, (v) => { d.notes.nest = v; }),
        Toggle("Inbox", "Show unfiled notes.", d.notes.free_floating, (v) => { d.notes.free_floating = v; }),
        Toggle("Notes from tools", "Show notes AI tools wrote.", d.notes.from_tools, (v) => { d.notes.from_tools = v; }))),
    card("Nudges",
      h("div", { class: "grid" },
        Field("Daily digest at", d.nudges.digest_time, (v) => { d.nudges.digest_time = v; }, { placeholder: "09:00" }),
        Field("Quiet hours", d.nudges.quiet_hours, (v) => { d.nudges.quiet_hours = v; }, { placeholder: "18:00-08:30" }))),
    card("Repos",
      h("div", { class: "grid" },
        Field("Scan paths, one per line", (d.scan.paths || []).join("\n"), (v) => { d.scan.paths = lines(v); }, { multiline: true, placeholder: "~/code" }),
        Field("Always watch, one per line", (d.git.repos || []).join("\n"), (v) => { d.git.repos = lines(v); }, { multiline: true, placeholder: "~/code/herd" }),
        Field("Scan depth", d.scan.depth, (v) => { d.scan.depth = v; }, { number: true }),
        Field("Rescan every", d.scan.interval, (v) => { d.scan.interval = v; }, { placeholder: "10m" }),
        Field("Stale worktree after", d.git.loose_ends.worktree_after, (v) => { d.git.loose_ends.worktree_after = v; }, { placeholder: "14d" }),
        Field("Old stash after", d.git.loose_ends.stash_after, (v) => { d.git.loose_ends.stash_after = v; }, { placeholder: "30d" }),
        Field("Unpushed after", d.git.loose_ends.unpushed_after, (v) => { d.git.loose_ends.unpushed_after = v; }, { placeholder: "2d" }),
        Toggle("Background fetch", "Off by default: Herd never fetches unless you say so.", d.git.fetch, (v) => { d.git.fetch = v; }, true))),
    card("AI tools and Git hosts", h("p", { class: "muted small" }, "Herd reads plan text, sessions and token counts. Never transcripts."),
      h("div", { class: "grid" },
        ...[["claude_code", "Claude Code", "~/.claude"], ["codex", "Codex", "~/.codex"], ["cursor", "Cursor", "~/.cursor"]].flatMap(([k, l, ph]) => [
          Toggle(l, "Plans, sessions and tokens.", d.sources[k].enabled, (v) => { d.sources[k].enabled = v; }, true),
          Field(`${l} folder`, d.sources[k].dir, (v) => { d.sources[k].dir = v; }, { placeholder: ph, mono: true })]),
        Toggle("GitHub reviews", "Pull requests waiting on you, read-only.", d.sources.github.enabled, (v) => { d.sources.github.enabled = v; }, true),
        Field("GitHub token variable", d.sources.github.token_env, (v) => { d.sources.github.token_env = v; }, { placeholder: "GITHUB_TOKEN", mono: true }),
        Toggle("GitLab reviews", "Merge requests waiting on you, read-only.", d.sources.gitlab.enabled, (v) => { d.sources.gitlab.enabled = v; }, true),
        Field("GitLab URL", d.sources.gitlab.url, (v) => { d.sources.gitlab.url = v; }, { placeholder: "https://gitlab.example.com", mono: true }))),
    card("Web UI and local LLM",
      h("div", { class: "grid" },
        Toggle("Web UI", "Serve this page from the daemon.", d.web.enabled, (v) => { d.web.enabled = v; }, true),
        Field("Web address", d.web.addr, (v) => { d.web.addr = v; }, { placeholder: "127.0.0.1:7070", mono: true }),
        Field("LLM URL", d.llm.url, (v) => { d.llm.url = v; }, { placeholder: "http://127.0.0.1:11434", mono: true }),
        Field("LLM model", d.llm.model, (v) => { d.llm.model = v; }, { placeholder: "llama3.2", mono: true }),
        Field("API key variable", d.llm.api_key_env, (v) => { d.llm.api_key_env = v; }, { placeholder: "HERD_LLM_API_KEY", mono: true }),
        h("label", { class: "field", key: "key" },
          h("span", {}, "API key ", h("span", { class: ["chip", keySet && "ok"] }, S.keyClear ? "clears on save" : keySet ? (d.llm.api_key_source === "file" ? "saved, 0600" : `from ${d.llm.api_key_source}`) : "not set")),
          h("span", { class: "row" },
            h("input", { type: "password", autocomplete: "new-password", value: S.keyInput, placeholder: keySet ? "Replace the key…" : "Saved with 0600 permissions, never in config.yaml", oninput: (e) => { S.keyInput = e.target.value; if (S.keyInput) S.keyClear = false; S.dirty = true; } }),
            d.llm.api_key_source === "file" && !S.keyClear ? Btn("Clear", () => { S.keyInput = ""; S.keyClear = true; S.dirty = true; render(); }, { class: "ghost xs" }) : null)))));
}

async function saveSettings(andRestart) {
  if (!S.cfg || !S.cfg.editable) return;
  S.banner = null;
  let payload;
  if (S.settingsTab === "yaml") payload = { yaml: S.yaml };
  else {
    const c = structuredClone(S.draft);
    delete c.llm.api_key_set;
    delete c.llm.api_key_source;
    if (S.keyInput.trim()) c.llm.api_key = S.keyInput.trim();
    if (S.keyClear) c.llm.clear_api_key = true;
    payload = { config: c };
  }
  try {
    const res = await api("PUT", "/v1/config", payload);
    S.cfg = res;
    resetDraft();
    if (andRestart) {
      await restartDaemon();
      S.banner = { kind: "ok", text: `Saved to ${L.shortPath(res.path)} and restarted.` };
    } else {
      S.banner = res.restart_required
        ? { kind: "warn", text: "Saved. Some changes apply after Save & restart." }
        : { kind: "ok", text: "Saved and applied." };
      toast("Settings saved");
    }
    await refresh();
  } catch (err) {
    S.banner = { kind: "warn", text: `Couldn't save: ${err.message}` };
    render();
  }
}

function SettingsProjects(editable) {
  const projects = S.snap.projects;
  const active = projects.filter((p) => !p.hidden);
  const hidden = projects.filter((p) => p.hidden);
  const spaces = S.snap.spaces || [];
  const form = (name, placeholder, submit, run) => h("form", {
    class: "inline-form",
    onsubmit: (e) => { e.preventDefault(); const f = e.target.elements[name]; const v = f.value.trim(); if (v) run(v).then((ok) => { if (ok) f.value = ""; }); },
  }, h("input", { name, placeholder, autocomplete: "off", disabled: !editable, "aria-label": placeholder }), h("button", { type: "submit", class: "sm", disabled: !editable }, submit));
  const projRow = (p) => h("li", { key: p.path, class: "row-item static" },
    h("span", { class: "row-main" },
      h("span", { class: "title" }, p.name), Path(p.path) || h("span", { class: "path" }, `\u200e${p.path}\u200e`),
      p.pinned ? h("span", { class: "chip" }, "pinned") : null,
      p.explicit ? h("span", { class: "chip" }, "watched") : p.discovered ? h("span", { class: "chip" }, "discovered") : null,
      p.task_count ? h("span", { class: "chip" }, L.plural(p.task_count, "item")) : null),
    h("span", { class: "row-actions show" },
      !p.hidden ? h("select", {
        value: p.space || "", disabled: !editable, "aria-label": `Space for ${p.name}`,
        onchange: (e) => act(e.target.value ? `${p.name} is in ${e.target.value}` : `${p.name} has no space`, () => api("POST", "/v1/projects/space", { path: p.path, space: e.target.value })),
      }, h("option", { value: "" }, "No space"), D.spaces.map((s) => h("option", { key: s, value: s, selected: p.space === s }, s))) : null,
      !p.hidden ? Btn(p.pinned ? "Unpin" : "Pin", () => act(p.pinned ? `Unpinned ${p.name}` : `Pinned ${p.name}`, () => api("POST", "/v1/projects/pin", { path: p.path, pinned: !p.pinned })), { class: "ghost xs", disabled: !editable }) : null,
      !p.explicit ? Btn("Watch", () => act(`Watching ${p.name}`, () => api("POST", "/v1/projects/watch", { path: p.path })), { class: "ghost xs", disabled: !editable }) : null,
      p.hidden
        ? Btn("Unhide", () => act(`Unhid ${p.name}`, () => api("POST", "/v1/projects/unhide", { path: p.path })), { class: "ghost xs", disabled: !editable })
        : ConfirmBtn(`Hide ${p.name}`, "Hide it?", () => act(`Hid ${p.name}`, () => api("POST", "/v1/projects/unwatch", { path: p.path })))));
  const spaceRow = (s) => h("li", { key: s.name, class: "row-item static" },
    h("span", { class: "row-main" }, h("span", { class: "title" }, s.name), h("span", { class: "chip" }, L.plural(s.items, "item")),
      s.projects ? h("span", { class: "chip" }, L.plural(s.projects, "project")) : null, s.registered ? null : h("span", { class: "muted small" }, "only on items")),
    h("span", { class: "row-actions show" },
      Btn("Rename", () => openPrompt({ title: `Rename ${s.name}`, label: `Everything tagged ${s.name} is retagged.`, value: s.name, submit: "Rename",
        run: (to) => to && to !== s.name && act(`Renamed to ${to}`, () => api("POST", "/v1/spaces/rename", { from: s.name, to })) }), { class: "ghost xs", disabled: !editable }),
      ConfirmBtn(`Delete ${s.name}`, s.items ? `Untag ${L.plural(s.items, "item")}?` : "Delete it?", () => act(`Deleted ${s.name}`, () => api("POST", "/v1/spaces/delete", { name: s.name })))));
  return h("div", { class: "settings" },
    h("section", { class: "group-card pad" }, h("h2", { class: "label" }, "Watch a repo"),
      h("p", { class: "muted small" }, "Herd only reads repos. It never edits, commits, fetches or deletes."),
      form("path", "~/code/my-project", "Watch", (p) => act(`Watching ${L.projectName(p)}`, () => api("POST", "/v1/projects/watch", { path: p })))),
    h("section", { class: "group-card pad" }, h("h2", { class: "label" }, `Spaces · ${spaces.length}`),
      h("p", { class: "muted small" }, "Areas of work and life. Put a project in a space and its tasks follow."),
      form("space", "New space name", "Add", (name) => act(`Added ${name}`, () => api("POST", "/v1/spaces", { name }))),
      spaces.length ? h("ul", { class: "rows" }, spaces.map(spaceRow)) : null),
    h("section", { class: "group-card pad" }, h("h2", { class: "label" }, `Projects · ${active.length}`),
      active.length ? h("ul", { class: "rows" }, active.map(projRow)) : h("p", { class: "muted" }, "No projects yet. Watch one above, or add scan paths in General.")),
    hidden.length ? h("section", { class: "group-card pad" }, h("h2", { class: "label" }, `Hidden · ${hidden.length}`), h("ul", { class: "rows" }, hidden.map(projRow))) : null);
}

function SettingsDebug() {
  const d = S.debug;
  if (!d) return Empty("Loading…");
  const q = S.logFilter.trim().toLowerCase();
  const logs = (d.logs || []).filter((l) => !q || (l.message || "").toLowerCase().includes(q)).reverse();
  const time = (iso) => { const t = Date.parse(iso); return Number.isNaN(t) ? "" : new Date(t).toLocaleTimeString("en-GB", { hour12: false }); };
  const stat = (k, v, title) => h("div", { class: "stat", key: k }, h("span", { class: "muted small" }, k), h("span", { class: "mono", title: title || null }, v));
  return h("div", { class: "settings" },
    h("section", { class: "group-card pad" }, h("h2", { class: "label" }, "Daemon"),
      h("div", { class: "stats" },
        stat("Version", d.version || "dev"), stat("PID", String(d.pid || "—")), stat("Up", d.started ? L.ago(d.started, now()) : "—"),
        stat("Home", L.shortPath(d.home) || "—", d.home), stat("Web", d.web || "—"),
        stat("Tracking", `${d.items} items · ${d.repos} repos · ${d.loose_ends} loose`)),
      h("div", { class: "row" },
        Btn("Restart daemon", restartDaemon, { class: "primary sm", disabled: !d.can_restart }),
        Btn("Rescan", () => act("Rescanned", () => api("POST", "/v1/rescan")), { class: "sm" }),
        Btn("Refresh", () => loadDebug().then(render), { class: "ghost sm" }))),
    h("section", { class: "group-card pad" },
      h("div", { class: "row spread" }, h("h2", { class: "label" }, `Logs · ${logs.length}`),
        h("input", { type: "search", value: S.logFilter, placeholder: "Filter…", "aria-label": "Filter logs", oninput: (e) => { S.logFilter = e.target.value; render(); } }),
        Btn("Copy", () => copyText(logs.slice().reverse().map((l) => `${time(l.at)} ${l.message}`).join("\n")).then(() => toast("Copied the logs"), (e) => toast(e.message)), { class: "ghost sm" })),
      logs.length ? h("div", { class: "logs mono", role: "log", tabindex: "0" }, logs.map((l, i) => h("div", { key: String(i) }, h("span", { class: "muted" }, time(l.at)), " ", l.message)))
        : h("p", { class: "muted" }, q ? "No lines match." : "No log lines yet.")));
}

// ─── Phone: swipe between columns ───────────────────────────────────────────

let touchX = null;
root.addEventListener("touchstart", (e) => { if (e.target.closest && e.target.closest(".board")) touchX = e.touches[0].clientX; }, { passive: true });
root.addEventListener("touchend", (e) => {
  if (touchX === null) return;
  const dx = e.changedTouches[0].clientX - touchX;
  touchX = null;
  if (Math.abs(dx) < 60) return;
  const i = L.columns.indexOf(S.mobileCol) + (dx < 0 ? 1 : -1);
  if (i >= 0 && i < L.columns.length) { S.mobileCol = L.columns[i]; render(); }
});

// ─── Start ──────────────────────────────────────────────────────────────────

refresh().then(() => { S.focusSel = true; render(); if (S.view === "settings") loadConfig(true); if (S.view === "plans") loadGraph().then(render); if (S.view === "recap") loadRecap().then(render); });
follow();
