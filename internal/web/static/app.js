// Herd's web UI. Plain JavaScript, no build step: it reads the same JSON
// API as the TUI and redraws when the daemon's live feed reports a change.
"use strict";

const glyphs = {
  captured: "+", planned: "○", moving: "▶", needs_you: "!",
  going_cold: "~", parked: "‖", done: "✓", dropped: "×",
};
const stateLabels = {
  captured: "Captured", planned: "Planned", moving: "Moving", needs_you: "Needs you",
  going_cold: "Going cold", parked: "Parked", done: "Done", dropped: "Dropped",
};
const leftoverLabels = {
  stale_worktree: "stale worktree",
  old_stash: "old stash",
  unpushed: "unpushed",
  orphaned_branch: "orphaned branch",
};
const right = { todo: "moving", doing: "done" };
const left = { doing: "going_cold", done: "captured" };
const validViews = ["board", "graph", "notes", "loose", "noticed", "recap", "settings"];
const searchFilterChips = [
  "is:open", "is:plan", "is:pinned", "is:auto",
  "type:note", "state:doing", "state:cold", "branch:", "repo:",
];

const $ = (sel) => document.querySelector(sel);
const state = {
  space: localStorage.getItem("herd.space") || "",
  parked: localStorage.getItem("herd.parked") === "1",
  col: "doing",
  view: validViews.includes(localStorage.getItem("herd.view")) ? localStorage.getItem("herd.view") : "board",
  by: localStorage.getItem("herd.by") || "",
  recapBy: localStorage.getItem("herd.recapBy") || "project",
  recapBack: Number(localStorage.getItem("herd.recapBack") || "0"),
  addKind: "task",
  items: [],
  repos: [],
  targets: [],
  boxes: [],
  looseCount: 0,
  lastRecap: null,
  drawerRef: null,
  drawerEditing: false,
  cfgResp: null,
  config: null,
  settingsMode: "form",
  settingsDirty: false,
  settingsDraft: null,
  settingsYamlDraft: "",
};

function cfgModules() {
  return (state.config && state.config.modules) || {
    auto_record: true, discovery: true, file_save: true, worktrees_and_stashes: true,
    timebox: true, quick_capture: true, session_resume: true, churn: true,
    token_spend: true, local_llm: false, handoff: true, mcp: true,
    divergence: true, duplicate_repos: true,
  };
}

function cfgNotes() {
  return (state.config && state.config.notes) || {
    show: true, nest: true, free_floating: true, from_tools: true,
  };
}

function cfgMeshOn() {
  return !!(state.config && state.config.mesh && state.config.mesh.enabled);
}

async function api(method, path, body) {
  const res = await fetch(path, {
    method,
    headers: body !== undefined ? { "Content-Type": "application/json" } : {},
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  if (!res.ok) {
    let msg = res.statusText;
    try { msg = (await res.json()).error || msg; } catch { /* not JSON */ }
    throw new Error(msg);
  }
  return res.status === 204 ? null : res.json();
}

function el(tag, props = {}, ...children) {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(props)) {
    if (v === null || v === undefined || v === false) continue;
    if (k === "class") n.className = v;
    else if (k === "text") n.textContent = v;
    else if (k === "value") n.value = v;
    else if (k === "checked") n.checked = Boolean(v);
    else if (k.startsWith("on")) n.addEventListener(k.slice(2), v);
    else n.setAttribute(k, v === true ? "" : String(v));
  }
  for (const c of children) {
    if (c !== null && c !== undefined && c !== false) n.append(c);
  }
  return n;
}

// Mirror internal/display so project names and paths stay consistent across
// CLI, TUI, and Web UI.
function shortPath(raw) {
  const s = (raw || "").trim();
  if (!s) return "";
  return s.replace(/^\/(?:Users|home)\/[^/]+(?=\/|$)/, "~");
}

function projectName(raw) {
  const s = (raw || "").trim().replace(/[/\\]+$/, "").replace(/\.git$/, "");
  if (!s) return "";
  const idx = Math.max(s.lastIndexOf("/"), s.lastIndexOf("\\"), s.lastIndexOf(":"));
  return idx >= 0 && idx + 1 < s.length ? s.slice(idx + 1) : s;
}

function groupByProject(items, repoOf) {
  const groups = [];
  const byPath = new Map();
  const general = [];
  for (const it of items || []) {
    const p = (repoOf(it) || "").trim().replace(/[/\\]+$/, "");
    if (!p) {
      general.push(it);
      continue;
    }
    let idx = byPath.get(p);
    if (idx === undefined) {
      idx = groups.length;
      byPath.set(p, idx);
      groups.push({ name: projectName(p), path: p, items: [] });
    }
    groups[idx].items.push(it);
  }
  if (general.length) groups.push({ name: "General", path: "", items: general });
  return groups;
}

function projHead(g, actions) {
  const sp = shortPath(g.path);
  const showPath = sp && sp !== g.name;
  return el("div", { class: `proj-head${g.path ? "" : " general"}` },
    el("div", { class: "proj-head-main" },
      el("span", { class: "proj-name", text: g.name }),
      showPath ? el("span", { class: "proj-path", title: g.path, text: sp }) : null),
    actions ? el("div", { class: "proj-actions" }, ...(Array.isArray(actions) ? actions : [actions])) : null);
}

function itemRepo(it) {
  if (it.links && it.links.repo) return it.links.repo;
  if (it.parent) {
    const p = state.items.find((x) => x.id === it.parent);
    if (p && p.links && p.links.repo) return p.links.repo;
  }
  return "";
}

function ago(iso) {
  if (!iso || iso.startsWith("0001")) return "";
  const mins = Math.max(0, (Date.now() - Date.parse(iso)) / 60000);
  if (mins < 1) return "now";
  if (mins < 60) return `${Math.round(mins)}m`;
  if (mins < 48 * 60) return `${Math.round(mins / 60)}h`;
  return `${Math.round(mins / 1440)}d`;
}

// Calm age tier for visual scanning across views (never red).
function ageTier(iso, skip) {
  if (skip || !iso || iso.startsWith("0001")) return "";
  const hours = Math.max(0, (Date.now() - Date.parse(iso)) / 3600000);
  if (hours < 6) return "fresh";
  if (hours < 48) return "recent";
  if (hours < 7 * 24) return "aging";
  if (hours < 21 * 24) return "stale";
  return "old";
}

function ageTitle(iso) {
  if (!iso || iso.startsWith("0001")) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return `${ago(iso)} ago · ${d.toLocaleDateString("en-GB", { day: "numeric", month: "short", year: "numeric" })}`;
}

function countdown(secs) {
  if (secs <= 0) return "time's up";
  const s = Math.round(secs);
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const r = s % 60;
  const pad = (n) => String(n).padStart(2, "0");
  return h > 0 ? `${h}:${pad(m)}:${pad(r)}` : `${m}:${pad(r)}`;
}

// Token counts the short way, as the TUI and recap write them.
function tokens(n) {
  if (n >= 10_000_000) return `${Math.floor(n / 1_000_000)}M`;
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1).replace(/\.0$/, "")}M`;
  if (n >= 1_000) return `${Math.floor(n / 1_000)}k`;
  return String(n);
}

// Two-click inline confirmation button (never uses window.confirm).
function confirmBtn(label, confirmLabel, onConfirm, className = "subtle") {
  let armed = false;
  let timer = null;
  const btn = el("button", {
    type: "button",
    class: className,
    text: label,
    onclick: (ev) => {
      ev.stopPropagation();
      if (!armed) {
        armed = true;
        btn.textContent = confirmLabel;
        btn.classList.add("confirm-armed");
        clearTimeout(timer);
        timer = setTimeout(() => {
          armed = false;
          btn.textContent = label;
          btn.classList.remove("confirm-armed");
        }, 4000);
        return;
      }
      clearTimeout(timer);
      armed = false;
      btn.textContent = label;
      btn.classList.remove("confirm-armed");
      onConfirm();
    },
  });
  return btn;
}

let toastTimer;
function toast(text, action) {
  const t = $("#toast");
  t.replaceChildren(el("span", { text }));
  if (action) t.append(el("button", { type: "button", text: action.label, onclick: () => { t.hidden = true; action.run(); } }));
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { t.hidden = true; }, action ? 10000 : 4000);
}

async function act(label, fn, opts = {}) {
  if (opts.el) opts.el.classList.add("leaving");
  try {
    await fn();
    if (opts.closeDrawer) closeDrawer();
    if (label) toast(label);
    await load();
    return true;
  } catch (err) {
    if (opts.el) opts.el.classList.remove("leaving");
    toast(err.message);
    return false;
  }
}

function openTasks() {
  return state.items.filter((it) => it.type === "task" && it.column !== "done");
}

function sendSelect(it) {
  if (!cfgModules().handoff) return null;
  const usable = state.targets.filter((t) => t !== "editor");
  if (!usable.length) return null;
  const pick = el("select", {
    "aria-label": `Send ${it.title} to a tool`,
    onclick: (ev) => ev.stopPropagation(),
  }, el("option", { value: "", text: "Send to…" }), ...usable.map((t) => el("option", { value: t, text: t })));
  pick.addEventListener("change", () => {
    const target = pick.value;
    pick.value = "";
    if (target) sendPlan(it, target).catch((err) => toast(err.message));
  });
  return pick;
}

async function sendPlan(it, target) {
  if (target === "clipboard") {
    const ex = await api("GET", `/v1/items/${it.short_id}/export`);
    await navigator.clipboard.writeText(ex.markdown);
    toast(`Copied ${it.title} to the clipboard`);
    return;
  }
  const r = await api("POST", `/v1/items/${it.short_id}/send`, { target });
  toast(`Sent: ${r.result}`);
}

// Config-driven visibility: hide buttons, tabs, and sections for disabled features.
function applyConfig(resp) {
  if (resp && resp.config) {
    state.cfgResp = resp;
    state.config = resp.config;
  }
  const mods = cfgModules();
  const notes = cfgNotes();

  // Quick capture controls
  const qc = !!mods.quick_capture;
  $("#add-kind-seg").hidden = !qc;
  $("#add-label").textContent = qc ? "Quick capture" : "Add task";
  if (!qc && state.addKind === "note") {
    state.addKind = "task";
    $("#add-title").placeholder = "What are you going to do?";
    $("#add-repo-wrap").hidden = false;
  }
  $("#note-capture").hidden = !qc;

  // Nav tabs gated by config
  const navNotes = document.querySelector('.views button[data-view="notes"]');
  if (navNotes) navNotes.hidden = !notes.show;

  const navNoticed = document.querySelector('.views button[data-view="noticed"]');
  if (navNoticed) navNoticed.hidden = !mods.auto_record;

  const navLoose = document.querySelector('.views button[data-view="loose"]');
  if (navLoose) navLoose.hidden = !mods.worktrees_and_stashes && state.looseCount === 0;

  // Header & sidebar sections gated by config
  if (!mods.timebox) $("#timebox-bar").hidden = true;
  if (!mods.churn) $("#churn").hidden = true;
  if (!mods.divergence && !mods.duplicate_repos) $("#drift").hidden = true;
  if (!cfgMeshOn()) $("#conflicts").hidden = true;

  // If current view was hidden by config, gently return to board.
  const activeBtn = document.querySelector(`.views button[data-view="${state.view}"]`);
  if (activeBtn && activeBtn.hidden && state.view !== "settings") {
    showView("board");
  }
}

// Board
function card(e, col) {
  const actions = el("span", { class: "actions" });
  if (left[col]) {
    actions.append(el("button", {
      type: "button", title: "Move left", "aria-label": `Move ${e.title} left`, text: "‹",
      onclick: (ev) => {
        ev.stopPropagation();
        act(`${e.title} → ${left[col].replace("_", " ")}`, () => api("POST", `/v1/items/${e.short_id}/move`, { state: left[col] }));
      },
    }));
  }
  if (right[col]) {
    actions.append(el("button", {
      type: "button", title: "Move right", "aria-label": `Move ${e.title} right`, text: "›",
      onclick: (ev) => {
        ev.stopPropagation();
        act(`${e.title} → ${right[col]}`, () => api("POST", `/v1/items/${e.short_id}/move`, { state: right[col] }));
      },
    }));
  }
  const branch = e.links && e.links.branch;
  const stamp = e.last_activity || e.updated;
  const tier = ageTier(stamp, col === "done");
  const li = el("li", {
    class: `item ${e.state}`,
    "data-age": tier || null,
    title: [stateLabels[e.state] || e.state, e.short_id, shortPath(e.links && e.links.repo), ageTitle(stamp)].filter(Boolean).join(" · "),
    onclick: () => openDrawer(e.short_id),
  },
    el("span", { class: "glyph", "aria-hidden": "true", text: glyphs[e.state] || "·" }),
    el("span", { class: "title", text: e.title }),
    e.origin === "auto" ? el("span", { class: "badge", text: "auto" }) : null,
    branch ? el("span", { class: "branch-chip", title: branch, text: branch }) : null,
    ago(stamp) ? el("span", { class: "age-pill", title: ageTitle(stamp), text: ago(stamp) }) : null,
    actions);
  return li;
}

function drawBoard(b) {
  const today = $("#today");
  today.replaceChildren(...(b.today || []).map((e) => {
    const sp = shortPath(e.links && e.links.repo);
    return el("li", { class: e.state },
      el("button", { type: "button", class: "today-pill", onclick: () => openDrawer(e.short_id) },
        el("span", { class: "glyph", "aria-hidden": "true", text: glyphs[e.state] || "·" }),
        el("span", { text: e.title }),
        sp ? el("span", { class: "proj-path", title: e.links.repo, text: sp }) : null));
  }));
  if (!today.children.length) today.append(el("li", { class: "quiet", text: "Nothing pinned or waiting on you." }));

  for (const col of ["todo", "doing", "done"]) {
    const section = document.querySelector(`.col[data-col="${col}"]`);
    const entries = b[col] || [];
    section.querySelector(".count").textContent = entries.length;
    const body = section.querySelector(".col-body");
    if (!entries.length) {
      body.replaceChildren(el("p", { class: "quiet sub", text: "Nothing here." }));
      continue;
    }
    const groups = groupByProject(entries, (e) => (e.links && e.links.repo) || "");
    const grouped = groups.some((g) => g.path);
    if (!grouped) {
      body.replaceChildren(el("ul", {}, ...entries.map((e) => card(e, col))));
      continue;
    }
    body.replaceChildren(...groups.map((g) => el("div", { class: "proj-group" },
      projHead(g),
      el("ul", {}, ...g.items.map((e) => card(e, col))))));
  }
}

// Timebox header pill
function drawTimeboxes(boxes) {
  state.boxes = boxes || [];
  const bar = $("#timebox-bar");
  if (!cfgModules().timebox) { bar.hidden = true; return; }
  const active = state.boxes.find((b) => b.running) || state.boxes[0];
  if (!active) { bar.hidden = true; return; }
  const secs = active.running && active.ends_at
    ? (Date.parse(active.ends_at) - Date.now()) / 1000
    : active.remaining_seconds;
  const toggleAction = active.running ? "pause" : "resume";
  const toggleLabel = active.running ? "Pause" : "Resume";
  bar.replaceChildren(
    el("span", { class: "tb-clock", text: `⏱ ${countdown(secs)}` }),
    el("span", { class: "tb-title", text: active.item.title, title: active.item.title, onclick: () => openDrawer(active.item.short_id) }),
    el("button", {
      type: "button", text: toggleLabel,
      onclick: () => act(`Time box: ${toggleAction}`, () => api("POST", `/v1/items/${active.item.short_id}/timebox`, { action: toggleAction })),
    }),
    el("button", {
      type: "button", text: "Stop",
      onclick: () => act("Time box cancelled", () => api("POST", `/v1/items/${active.item.short_id}/timebox`, { action: "cancel" })),
    }));
  bar.hidden = false;
}

setInterval(() => {
  if (cfgModules().timebox && state.boxes.some((b) => b.running)) drawTimeboxes(state.boxes);
}, 1000);

// Nudge (inline drop reason instead of window.prompt)
function drawNudge(reply) {
  const box = $("#nudge");
  const n = reply && reply.nudge;
  if (!n) { box.hidden = true; return; }
  const labels = { keep: "Keep", park: "Park", drop: "Drop", snooze: "Snooze a day", later: "Later", stop: "Stop" };
  const dropWrap = el("div", { hidden: true });
  const buttons = n.answers.map((a) => el("button", {
    type: "button", text: labels[a] || a,
    onclick: () => {
      if (a === "drop") {
        const input = el("input", { placeholder: `Why drop ${n.item.title}?`, autocomplete: "off", required: true });
        const form = el("form", {
          class: "drop-form",
          onsubmit: (ev) => {
            ev.preventDefault();
            const reason = input.value.trim();
            if (!reason) return;
            act("Dropped", () => api("POST", `/v1/items/${n.item.short_id}/answer`, { answer: "drop", reason }));
          },
        }, input, el("button", { type: "submit", text: "Drop" }));
        dropWrap.replaceChildren(form);
        dropWrap.hidden = false;
        input.focus();
        return;
      }
      const body = { answer: a };
      if (a === "snooze") body.until = new Date(Date.now() + 86400000).toISOString();
      act("Answered", () => api("POST", `/v1/items/${n.item.short_id}/answer`, body));
    },
  }));
  box.replaceChildren(el("p", { text: n.question }), el("div", { class: "row" }, ...buttons), dropWrap);
  box.hidden = false;
}

// Conflicts
function drawConflicts(cs) {
  const box = $("#conflicts");
  if (!cs || !cs.length) { box.hidden = true; return; }
  const resolve = (c, body) => act("Settled", () => api("POST", `/v1/items/${c.short_id}/resolve`, { body }));
  box.replaceChildren(el("h2", { text: cs.length === 1 ? "Edited on two machines" : `${cs.length} items edited on two machines` }),
    ...cs.map((c) => {
      const merge = el("button", { type: "button", text: "Merge…" });
      const div = el("div", { class: "conflict" },
        el("p", { class: "title", text: c.title }),
        el("p", { class: "quiet", text: "Kept, the later edit:" }), el("pre", { text: c.body }),
        el("p", { class: "quiet", text: `Set aside, from ${c.from}:` }), el("pre", { text: c.other }),
        el("div", { class: "row" },
          el("button", { type: "button", text: "Keep the later", onclick: () => resolve(c, c.body) }),
          el("button", { type: "button", text: "Use the other", onclick: () => resolve(c, c.other) }),
          merge));
      merge.onclick = () => {
        const text = el("textarea", { "aria-label": `Merged text for ${c.title}` });
        text.value = `${c.body.trimEnd()}\n\n${c.other.trimEnd()}\n`;
        merge.replaceWith(el("button", { type: "button", text: "Save the merge", onclick: () => resolve(c, text.value) }));
        div.append(text);
        text.focus();
      };
      return div;
    }));
  box.hidden = false;
}

// Drift
function drawDrift(ws) {
  const box = $("#drift");
  if (!ws || !ws.length) { box.hidden = true; return; }
  $("#drift-list").replaceChildren(...ws.map((w) => el("li", { class: w.state },
    el("span", { class: "title", text: w.name }), " ",
    el("span", { text: w.summary }),
    el("div", { class: "copies", text: w.copies.map((c) => `${c.machine}: ${shortPath(c.path)}${c.unpushed ? ` (${c.unpushed} unpushed)` : ""}`).join(" · ") }))));
  box.hidden = false;
}

// Repos watched + project picker in Quick Add
function drawRepos(rs) {
  state.repos = rs || [];
  const select = $("#add-repo");
  const keep = select.value;
  const sorted = [...state.repos].sort((a, b) => Date.parse(b.first_seen) - Date.parse(a.first_seen) || a.path.localeCompare(b.path));
  select.replaceChildren(
    el("option", { value: "", text: "No project" }),
    ...sorted.map((r) => el("option", { value: r.path, text: `${projectName(r.path)} — ${shortPath(r.path)}` })));
  select.value = keep;

  const box = $("#repos-card");
  if (!sorted.length) { box.hidden = true; return; }
  const shown = sorted.slice(0, 8);
  $("#repos-count").textContent = sorted.length;
  $("#repos").replaceChildren(...shown.map((r) => el("li", { title: r.path },
    el("div", { class: "repo-top" },
      el("span", { class: "title", text: projectName(r.path) }),
      el("span", { class: "age", text: r.baseline ? "first scan" : ago(r.first_seen) })),
    el("span", { class: "proj-path", text: shortPath(r.path) }))));
  const more = sorted.length - shown.length;
  $("#repos-note").textContent = (more > 0 ? `and ${more} more. ` : "") + "Herd only reads these; it never changes a repo.";
  box.hidden = false;
}

// Sidebar Plans grouped by project
function drawPlans(items) {
  const plans = items
    .filter((it) => it.type === "task" && it.plan && it.column !== "done" && (!state.space || (it.spaces || []).includes(state.space)))
    .sort((a, b) => Date.parse(b.updated) - Date.parse(a.updated));
  $("#plans-count").textContent = plans.length || "";
  const container = $("#plans");
  if (!plans.length) {
    container.replaceChildren(el("p", { class: "quiet sub", text: "No plans yet." }));
    return;
  }
  const groups = groupByProject(plans.slice(0, 12), (it) => (it.links && it.links.repo) || "");
  const grouped = groups.some((g) => g.path);
  const renderRow = (it) => el("div", { class: "plan-row" },
    el("span", { class: `glyph ${it.state}`, "aria-hidden": "true", text: glyphs[it.state] || "·" }),
    el("span", { class: "plan-title", text: it.title, onclick: () => openDrawer(it.short_id) }),
    el("span", { class: "age quiet", text: `by ${it.author || "you"}` }),
    sendSelect(it));
  if (!grouped) {
    container.replaceChildren(...plans.slice(0, 12).map(renderRow));
    return;
  }
  container.replaceChildren(...groups.map((g) => el("div", { class: "proj-group" },
    projHead(g), ...g.items.map(renderRow))));
}

// Churn
function drawChurn(w) {
  const cardEl = $("#churn");
  cardEl.hidden = !w || !cfgModules().churn;
  if (cardEl.hidden) return;
  const top = Math.max(1, ...w.days.map((d) => d.added + d.removed));
  const names = ["M", "T", "W", "T", "F", "S", "S"];
  $("#churn-days").setAttribute("aria-label", `Lines per day: ${w.days.map((d, i) => `${names[i]} +${d.added} −${d.removed}`).join(", ")}`);
  $("#churn-days").replaceChildren(...w.days.map((d, i) => el("div", { class: "day", title: `+${d.added} −${d.removed}` },
    el("div", { class: "bar" },
      el("span", { class: "added", style: `height:${(100 * d.added) / top}%` }),
      el("span", { class: "removed", style: `height:${(100 * d.removed) / top}%` })),
    el("span", { class: "label", text: names[i] }))));
  let text = `+${w.added} −${w.removed} lines`;
  if (w.tokens) text += ` · ${tokens(w.tokens)} tokens`;
  $("#churn-lines").textContent = text;
  $("#churn-tools").replaceChildren(...(w.tools || []).map((t) => el("li", {},
    el("span", { class: "title", text: t.name }),
    el("span", { class: "age quiet", text: [t.added || t.removed ? `+${t.added} −${t.removed}` : "", t.tokens ? `${tokens(t.tokens)} tokens` : ""].filter(Boolean).join(" · ") }))));
}

// Graph view
function drawGraph(g) {
  const plans = new Map(g.plans.map((n) => [n.id, n]));
  const notes = new Map();
  for (const n of g.notes) {
    if (!notes.has(n.parent)) notes.set(n.parent, []);
    notes.get(n.parent).push(n);
  }
  const byID = new Map(state.items.map((it) => [it.id, it]));
  const rows = $("#graph-rows");
  rows.replaceChildren(...g.repos.map((r) => {
    const ids = r.plans.filter((id) => plans.has(id));
    const nodes = ids.map((id) => {
      const n = plans.get(id);
      const rawItem = byID.get(n.id);
      const tier = rawItem ? ageTier(rawItem.updated, n.state === "done") : "";
      const folded = [
        n.commits && `${n.commits} commit${n.commits === 1 ? "" : "s"}`,
        n.sessions && `${n.sessions} session${n.sessions === 1 ? "" : "s"}`,
        n.handoffs && `sent ${n.handoffs}×`,
        n.tokens && `${tokens(n.tokens)} tokens`,
      ].filter(Boolean).join(" · ");
      return el("li", {
        class: `node ${n.state}`,
        id: `node-${n.id}`,
        "data-age": tier || null,
        onclick: () => openDrawer(n.short_id),
      },
        el("div", { class: "line" },
          el("span", { class: "glyph", "aria-hidden": "true", text: glyphs[n.state] || "·" }),
          el("span", { class: "title", text: n.title }),
          rawItem ? el("span", { class: "age-pill", title: ageTitle(rawItem.updated), text: ago(rawItem.updated) }) : null),
        el("div", { class: "who" },
          el("span", { class: `by ${n.created_by === "you" ? "person" : "tool"}`, text: `Created by ${n.created_by}` }),
          n.worked_on && n.worked_on.length ? el("span", { text: ` · also ${n.worked_on.join(", ")}` }) : null),
        folded ? el("div", { class: "age", text: folded }) : null,
        n.plan ? sendSelect(n) : null);
    });
    const side = ids.flatMap((id) => (notes.get(id) || []).map((nt) => el("li", { title: `on ${plans.get(id).title}` },
      el("span", { class: "title", text: nt.title }), el("span", { class: "age quiet", text: nt.by }))));
    const sp = shortPath(r.path);
    return el("section", { class: "graph-row" },
      el("div", { class: "repo-col" },
        el("h3", { class: "repo", text: r.name }),
        sp && sp !== r.name ? el("span", { class: "proj-path", title: r.path, text: sp }) : null),
      el("ul", { class: "nodes" }, ...nodes),
      el("ul", { class: "notes" }, ...(side.length ? side : [el("li", { class: "quiet", text: "No notes." })])));
  }));
  if (!g.repos.length) rows.append(el("p", { class: "quiet", text: "No open plans here." }));
}

// Notes view
function drawNotes(items) {
  const container = $("#notes-body");
  const ncfg = cfgNotes();
  const qc = !!cfgModules().quick_capture;
  if (!ncfg.show) {
    container.replaceChildren(el("p", { class: "quiet", text: "Notes are switched off in Settings." }));
    return;
  }
  const notes = items.filter((it) => {
    if (it.type !== "note") return false;
    if (state.space && !(it.spaces || []).includes(state.space)) return false;
    if (!ncfg.from_tools && (it.author || "").startsWith("tool:")) return false;
    return true;
  });
  if (!notes.length) {
    container.replaceChildren(el("p", { class: "quiet", text: qc ? "No notes yet. Capture one above." : "No notes yet." }));
    return;
  }
  const free = ncfg.free_floating ? notes.filter((n) => !n.parent) : [];
  const byParent = new Map();
  if (ncfg.nest) {
    for (const n of notes) {
      if (!n.parent) continue;
      if (!byParent.has(n.parent)) byParent.set(n.parent, []);
      byParent.get(n.parent).push(n);
    }
  }
  const tasks = openTasks();
  const noteRow = (n) => {
    const tier = ageTier(n.updated);
    const fileSelect = qc && tasks.length ? el("select", { "aria-label": `File ${n.title} under a task` },
      el("option", { value: "", text: "File under…" }),
      ...tasks.map((t) => el("option", { value: t.short_id, text: `${t.title}${t.links && t.links.repo ? ` (${projectName(t.links.repo)})` : ""}` }))) : null;
    if (fileSelect) {
      fileSelect.addEventListener("change", () => {
        const parent = fileSelect.value;
        fileSelect.value = "";
        if (parent) act("Filed note", () => api("POST", `/v1/items/${n.short_id}/file`, { parent }));
      });
    }
    const sp = !n.parent ? shortPath(n.links && n.links.repo) : "";
    const row = el("li", { class: "row-item", "data-age": tier || null },
      el("div", { class: "main" },
        el("span", { class: "title", text: n.title }),
        sp ? el("span", { class: "proj-path", title: n.links.repo, text: sp }) : null,
        el("span", { class: "age-pill", title: ageTitle(n.updated), text: ago(n.updated) })),
      qc ? el("div", { class: "row-actions" },
        el("button", { type: "button", text: "Make task", onclick: () => act(`Now a task: ${n.title}`, () => api("POST", `/v1/items/${n.short_id}/promote`), { el: row }) }),
        fileSelect,
        el("button", { type: "button", text: "Clear", onclick: () => act(`Cleared ${n.title}`, () => api("DELETE", `/v1/items/${n.short_id}`), { el: row }) })) : null);
    return row;
  };

  const sections = [];
  if (free.length) {
    sections.push(el("section", { class: "group-card" },
      el("div", { class: "proj-head" }, el("div", { class: "proj-head-main" }, el("span", { class: "proj-name", text: `Inbox (${free.length})` }))),
      el("ul", {}, ...free.map(noteRow))));
  }
  for (const [parentID, list] of byParent.entries()) {
    const p = items.find((x) => x.id === parentID);
    const sp = p && p.links && p.links.repo ? shortPath(p.links.repo) : "";
    sections.push(el("section", { class: "group-card" },
      el("div", { class: "proj-head" },
        el("div", { class: "proj-head-main" },
          p ? el("span", { class: `glyph ${p.state}`, "aria-hidden": "true", text: glyphs[p.state] || "·" }) : null,
          el("span", {
            class: "proj-name",
            text: p ? p.title : parentID,
            onclick: p ? () => openDrawer(p.short_id) : null,
          }),
          sp ? el("span", { class: "proj-path", title: p.links.repo, text: sp }) : null)),
      el("ul", {}, ...list.map(noteRow))));
  }
  if (!sections.length) {
    container.replaceChildren(el("p", { class: "quiet", text: "No notes to show with current note display settings." }));
    return;
  }
  container.replaceChildren(...sections);
}

// Loose ends view (full list, grouped by project, with per-group Remove all + New task)
function drawLoose(les) {
  state.looseCount = les.length;
  const badge = $("#nav-loose-count");
  badge.textContent = les.length;
  badge.hidden = !les.length;

  const navLoose = document.querySelector('.views button[data-view="loose"]');
  if (navLoose) navLoose.hidden = !cfgModules().worktrees_and_stashes && les.length === 0;

  const container = $("#loose-body");
  if (!les.length) {
    container.replaceChildren(el("p", { class: "quiet", text: "No loose ends. Work Herd can't link to a task shows up here." }));
    return;
  }
  const tasks = openTasks();
  const groups = groupByProject(les, (le) => le.repo || "");
  container.replaceChildren(...groups.map((g) => {
    const cardEl = el("section", { class: "group-card" });
    const removeAllBtn = confirmBtn(
      `Remove all (${g.items.length})`,
      `Confirm remove ${g.items.length}?`,
      () => {
        const fn = g.path
          ? () => api("POST", "/v1/loose-ends/dismiss-repo", { repo: g.path })
          : () => Promise.all(g.items.map((le) => api("POST", `/v1/loose-ends/${le.id}/dismiss`)));
        act(`Removed ${g.items.length} loose end${g.items.length === 1 ? "" : "s"} in ${g.name}`, fn, { el: cardEl });
      },
    );
    cardEl.append(
      projHead(g, removeAllBtn),
      el("ul", {}, ...g.items.map((le) => {
        const what = leftoverLabels[le.kind] || (le.count === 1 ? "1 event" : `${le.count} events`);
        const tier = ageTier(le.at);
        const row = el("li", { class: "row-item", "data-age": tier || null });
        const linkSelect = tasks.length ? el("select", { "aria-label": `Link ${le.subject || le.branch} to a task` },
          el("option", { value: "", text: "Link to task…" }),
          ...tasks.map((t) => el("option", { value: t.short_id, text: t.title }))) : null;
        if (linkSelect) {
          linkSelect.addEventListener("change", () => {
            const task = linkSelect.value;
            linkSelect.value = "";
            if (task) act("Linked loose end", () => api("POST", `/v1/loose-ends/${le.id}/link`, { task }), { el: row });
          });
        }
        const promoteBtn = el("button", {
          type: "button",
          title: "Create a new task and link this loose end to it",
          text: "+ Task",
          onclick: () => act("Created task from loose end", async () => {
            const title = (le.subject || le.branch || `${what} in ${g.name}`).trim();
            const links = {};
            if (le.repo) links.repo = le.repo;
            if (le.branch) links.branch = le.branch;
            const created = await api("POST", "/v1/items", {
              title,
              spaces: state.space ? [state.space] : undefined,
              links: Object.keys(links).length ? links : undefined,
            });
            await api("POST", `/v1/loose-ends/${le.id}/link`, { task: created.short_id });
          }, { el: row }),
        });
        row.append(
          el("div", { class: "main" },
            le.branch ? el("span", { class: "branch-chip", title: le.branch, text: le.branch }) : null,
            el("span", { class: "title", text: le.subject || "(no subject)" }),
            el("span", { class: "badge", text: what }),
            ago(le.at) ? el("span", { class: "age-pill", title: ageTitle(le.at), text: ago(le.at) }) : null),
          el("div", { class: "row-actions" },
            promoteBtn,
            linkSelect,
            el("button", {
              type: "button", text: "Dismiss",
              onclick: () => act("Dismissed", () => api("POST", `/v1/loose-ends/${le.id}/dismiss`), { el: row }),
            })));
        return row;
      })));
    return cardEl;
  }));
}

// Noticed (auto-recorded) view with per-group Keep all / Dismiss all
function drawNoticed(cardData) {
  const items = ((cardData && cardData.items) || []).filter((it) => !state.space || (it.spaces || []).includes(state.space));
  const badge = $("#nav-noticed-count");
  badge.textContent = items.length;
  badge.hidden = !items.length;

  $("#noticed-heading").textContent = items.length ? (items.length === 1 ? "Herd noticed 1 thing" : `Herd noticed ${items.length} things`) : "Noticed";
  const container = $("#noticed-body");
  if (!items.length) {
    container.replaceChildren(el("p", { class: "quiet", text: "Nothing new. Auto-recorded work appears here for a quick keep or dismiss." }));
    return;
  }
  const groups = groupByProject(items, (it) => (it.links && it.links.repo) || "");
  container.replaceChildren(...groups.map((g) => {
    const cardEl = el("section", { class: "group-card" });
    const groupActions = g.items.length > 1 ? [
      el("button", {
        type: "button", class: "subtle", text: `Keep all (${g.items.length})`,
        onclick: () => act(
          `Kept ${g.items.length} tasks in ${g.name}`,
          () => Promise.all(g.items.map((it) => api("POST", `/v1/items/${it.short_id}/keep`))),
          { el: cardEl },
        ),
      }),
      confirmBtn(
        `Dismiss all (${g.items.length})`,
        `Confirm dismiss ${g.items.length}?`,
        () => act(
          `Dismissed ${g.items.length} tasks in ${g.name}`,
          () => Promise.all(g.items.map((it) => api("POST", `/v1/items/${it.short_id}/dismiss`))),
          { el: cardEl },
        ),
      ),
    ] : null;
    cardEl.append(
      projHead(g, groupActions),
      el("ul", {}, ...g.items.map((it) => {
        const tier = ageTier(it.updated);
        const row = el("li", { class: `row-item ${it.state}`, "data-age": tier || null });
        const titleEl = el("span", { class: "title", text: it.title });
        const renameBtn = el("button", {
          type: "button", text: "Rename",
          onclick: () => {
            const input = el("input", { class: "rename-input", value: it.title, autocomplete: "off" });
            const save = () => {
              const title = input.value.trim();
              if (!title || title === it.title) { load(); return; }
              act("Renamed", () => api("PATCH", `/v1/items/${it.short_id}`, { title }));
            };
            input.addEventListener("keydown", (ev) => {
              if (ev.key === "Enter") { ev.preventDefault(); save(); }
              if (ev.key === "Escape") load();
            });
            titleEl.replaceWith(input);
            renameBtn.replaceWith(el("button", { type: "button", class: "primary", text: "Save", onclick: save }));
            input.focus();
            input.select();
          },
        });
        row.append(
          el("div", { class: "main" },
            el("span", { class: "glyph", "aria-hidden": "true", text: glyphs[it.state] || "·" }),
            titleEl,
            it.links && it.links.branch ? el("span", { class: "branch-chip", title: it.links.branch, text: it.links.branch }) : null,
            ago(it.updated) ? el("span", { class: "age-pill", title: ageTitle(it.updated), text: ago(it.updated) }) : null),
          el("div", { class: "row-actions" },
            el("button", {
              type: "button", class: "primary", text: "Keep",
              onclick: () => act(`Kept ${it.title}`, () => api("POST", `/v1/items/${it.short_id}/keep`), { el: row }),
            }),
            renameBtn,
            el("button", {
              type: "button", text: "Dismiss",
              onclick: () => act(`Dismissed ${it.title}`, () => api("POST", `/v1/items/${it.short_id}/dismiss`), { el: row }),
            })));
        return row;
      })));
    return cardEl;
  }));
}

// Recap view
function recapToMarkdown(r) {
  const from = r.from ? new Date(r.from).toLocaleDateString("en-GB", { day: "numeric", month: "short", year: "numeric" }) : "";
  const lines = [`# Week of ${from}`, ""];
  if (r.wins && r.wins.length) {
    lines.push("## Wins", ...r.wins.map((w) => `- ${w}`), "");
  }
  if (r.let_go && r.let_go.length) {
    lines.push("## Let go on purpose", ...r.let_go.map((w) => `- ${w}`), "");
  }
  if (r.went_cold && r.went_cold.length) {
    lines.push("## Went cold", ...r.went_cold.map((w) => `- ${w}`), "");
  }
  if (r.rows && r.rows.length) {
    lines.push(`## By ${r.by || "project"}`, "", "| Name | Moved | Done | Lines | Tokens |", "| --- | ---: | ---: | ---: | ---: |");
    for (const row of r.rows) {
      lines.push(`| ${row.name} | ${row.moved} | ${row.done} | +${row.added} −${row.removed} | ${row.tokens ? tokens(row.tokens) : "—"} |`);
    }
    if (r.total) {
      lines.push(`| **${r.total.name || "Total"}** | ${r.total.moved} | ${r.total.done} | +${r.total.added} −${r.total.removed} | ${r.total.tokens ? tokens(r.total.tokens) : "—"} |`);
    }
    lines.push("");
  }
  return lines.join("\n");
}

function drawRecap(r) {
  state.lastRecap = r;
  const container = $("#recap-body");
  if (!r) {
    container.replaceChildren(el("p", { class: "quiet", text: "No recap data yet." }));
    return;
  }
  if (r.from) {
    const label = new Date(r.from).toLocaleDateString("en-GB", { day: "numeric", month: "short", year: "numeric" });
    $("#recap-sub").textContent = `Week of ${label}`;
  }
  const summaryCard = (title, items, emptyText) => el("section", { class: "card" },
    el("h2", { text: `${title} (${(items || []).length})` }),
    items && items.length
      ? el("ul", {}, ...items.map((x) => el("li", { text: x })))
      : el("p", { class: "quiet sub", text: emptyText }));

  const summary = el("div", { class: "recap-summary" },
    summaryCard("Wins", r.wins, "No tasks marked done this week."),
    summaryCard("Let go on purpose", r.let_go, "Nothing parked or dropped."),
    summaryCard("Went cold", r.went_cold, "Nothing timed out."));

  const rows = r.rows || [];
  const tableCard = el("section", { class: "card" },
    el("h2", { text: `By ${r.by || "project"}` }),
    rows.length
      ? el("table", { class: "recap-table" },
          el("thead", {}, el("tr", {},
            el("th", { text: "Group" }),
            el("th", { class: "num", text: "Moved" }),
            el("th", { class: "num", text: "Done" }),
            el("th", { class: "num", text: "Lines" }),
            el("th", { class: "num", text: "Tokens" }))),
          el("tbody", {},
            ...rows.map((row) => el("tr", {},
              el("td", { text: row.name }),
              el("td", { class: "num", text: String(row.moved) }),
              el("td", { class: "num", text: String(row.done) }),
              el("td", { class: "num", text: row.added || row.removed ? `+${row.added} −${row.removed}` : "—" }),
              el("td", { class: "num", text: row.tokens ? tokens(row.tokens) : "—" }))),
            r.total ? el("tr", { class: "total" },
              el("td", { text: r.total.name || "Total" }),
              el("td", { class: "num", text: String(r.total.moved) }),
              el("td", { class: "num", text: String(r.total.done) }),
              el("td", { class: "num", text: r.total.added || r.total.removed ? `+${r.total.added} −${r.total.removed}` : "—" }),
              el("td", { class: "num", text: r.total.tokens ? tokens(r.total.tokens) : "—" })) : null))
      : el("p", { class: "quiet sub", text: "No recorded activity for this week." }));

  const footerBits = [];
  if (r.loose_ends) footerBits.push(`${r.loose_ends} loose end${r.loose_ends === 1 ? "" : "s"} noticed this week.`);
  if (r.across_machines && r.across_machines.length) footerBits.push(`Across machines: ${r.across_machines.join("; ")}`);

  container.replaceChildren(
    summary,
    tableCard,
    footerBits.length ? el("p", { class: "quiet sub", text: footerBits.join(" · ") }) : null);
}

// Search panel & smart filter chips
let searchTimer;
function closeSearch() {
  $("#search").value = "";
  $("#search-panel").hidden = true;
}

function drawSearchChips(currentQuery) {
  const tokensSet = new Set((currentQuery || "").toLowerCase().split(/\s+/).filter(Boolean));
  $("#search-chips").replaceChildren(...searchFilterChips.map((chip) => {
    const active = chip.endsWith(":")
      ? [...tokensSet].some((t) => t.startsWith(chip))
      : tokensSet.has(chip);
    return el("button", {
      type: "button",
      class: `search-chip${active ? " active" : ""}`,
      text: chip,
      onclick: () => {
        const input = $("#search");
        const parts = input.value.trim().split(/\s+/).filter(Boolean);
        if (!chip.endsWith(":") && parts.some((p) => p.toLowerCase() === chip)) {
          input.value = parts.filter((p) => p.toLowerCase() !== chip).join(" ");
        } else {
          input.value = (parts.length ? `${parts.join(" ")} ` : "") + chip;
        }
        input.focus();
        runSearch(input.value);
      },
    });
  }));
}

async function runSearch(query) {
  const q = query.trim();
  drawSearchChips(q);
  if (!q) { $("#search-panel").hidden = true; return; }
  const params = new URLSearchParams({ q, limit: "50" });
  if (state.space) params.set("space", state.space);
  try {
    const items = await api("GET", `/v1/search?${params}`);
    $("#search-title").textContent = `Search: ${q} (${items.length})`;
    const container = $("#search-results");
    if (!items.length) {
      container.replaceChildren(el("p", { class: "quiet sub", text: "No matching tasks or notes. Try branch:, repo:, is:plan, or a partial word." }));
    } else {
      const groups = groupByProject(items, itemRepo);
      container.replaceChildren(...groups.map((g) => el("div", { class: "proj-group" },
        projHead(g),
        el("ul", {}, ...g.items.map((it) => {
          const branch = it.links && it.links.branch;
          const tier = ageTier(it.updated, it.state === "done");
          return el("li", {
            class: `row-item clickable ${it.state || ""}`,
            "data-age": tier || null,
            onclick: () => {
              if (it.type === "note") { closeSearch(); showView("notes"); load(); }
              else { closeSearch(); openDrawer(it.short_id); }
            },
          },
            el("div", { class: "main" },
              el("span", { class: "glyph", "aria-hidden": "true", text: it.type === "note" ? "✎" : (glyphs[it.state] || "·") }),
              el("span", { class: "title", text: it.title }),
              branch ? el("span", { class: "branch-chip", title: branch, text: branch }) : null,
              ...(it.tags || []).slice(0, 3).map((tg) => el("span", { class: "badge", text: `#${tg}` }))),
            el("div", { class: "row-actions" },
              ago(it.updated) ? el("span", { class: "age-pill", title: ageTitle(it.updated), text: ago(it.updated) }) : null,
              el("span", { class: "age", text: it.short_id })));
        })))));
    }
    $("#search-panel").hidden = false;
  } catch (err) {
    toast(err.message);
  }
}

// Settings view (#view-settings)
const moduleMeta = [
  { key: "quick_capture", label: "Quick capture", desc: "Capture notes, promote to tasks, file under tasks, or clear." },
  { key: "timebox", label: "Time-boxing", desc: "Run focus timers on tasks with gentle time's-up nudges." },
  { key: "session_resume", label: "Session resume", desc: "Show recent commits and uncommitted files in task details." },
  { key: "auto_record", label: "Auto-recording", desc: "Notice unrecorded work and offer a quick Keep or Dismiss." },
  { key: "handoff", label: "Send to tool", desc: "Export or hand off plans to clipboard, file, or plugins." },
  { key: "churn", label: "Code churn", desc: "Weekly lines added and removed chart on the board." },
  { key: "token_spend", label: "Token spend", desc: "Include AI tool token counts in churn and Friday recap." },
  { key: "mcp", label: "MCP server", desc: "Accept plans and notes from connected tools over MCP." },
  { key: "discovery", label: "Repo discovery", desc: "Scan folders to discover Git repositories automatically.", restart: true },
  { key: "worktrees_and_stashes", label: "Loose ends scanner", desc: "Flag stale worktrees, old stashes, and unpushed commits.", restart: true },
  { key: "file_save", label: "File-save detection", desc: "Count settled file saves as activity on linked tasks.", restart: true },
  { key: "local_llm", label: "Local LLM titles", desc: "Use a local model to tidy auto-recorded task titles.", restart: true },
  { key: "divergence", label: "Repo divergence", desc: "Warn when repos diverge across mesh machines." },
  { key: "duplicate_repos", label: "Duplicate repos", desc: "Warn when the same repository appears twice on one machine." },
];

function cloneConfig(c) {
  return JSON.parse(JSON.stringify(c));
}

function showSettingsBanner(kind, text) {
  const b = $("#settings-banner");
  if (!text) { b.hidden = true; return; }
  b.className = `settings-banner ${kind}`;
  b.textContent = text;
  b.hidden = false;
}

function linesToList(text) {
  return (text || "").split(/\r?\n/).map((s) => s.trim()).filter(Boolean);
}

function listToLines(arr) {
  return (arr || []).join("\n");
}

function fieldInput(label, value, onChange, opts = {}) {
  const input = opts.multiline
    ? el("textarea", { value: value || "", placeholder: opts.placeholder || "", oninput: (e) => onChange(e.target.value) })
    : el("input", {
        type: opts.type || "text",
        value: value ?? "",
        placeholder: opts.placeholder || "",
        min: opts.min,
        oninput: (e) => onChange(opts.type === "number" ? Number(e.target.value) : e.target.value),
      });
  return el("div", { class: "settings-field" }, el("label", { text: label }), input);
}

function toggleCard(title, desc, checked, onChange, restart) {
  const box = el("input", { type: "checkbox", checked: !!checked, onchange: (e) => onChange(e.target.checked) });
  return el("label", { class: "settings-toggle" },
    box,
    el("span", { class: "st-text" },
      el("span", { class: "st-title" },
        title,
        restart ? el("span", { class: "st-tag", text: "restart" }) : null),
      desc ? el("span", { class: "st-desc", text: desc }) : null));
}

function drawSettings(forceReset = false) {
  const resp = state.cfgResp;
  const container = $("#settings-body");
  if (!resp || !resp.config) {
    container.replaceChildren(el("p", { class: "quiet", text: "Loading configuration…" }));
    return;
  }
  const editable = !!resp.editable;
  $("#settings-path").textContent = resp.path ? `${shortPath(resp.path)}${editable ? "" : " (read-only)"}` : "Machine configuration";
  $("#settings-save").disabled = !editable;
  $("#settings-revert").disabled = !editable;

  if (forceReset || !state.settingsDraft) {
    state.settingsDraft = cloneConfig(resp.config);
    state.settingsYamlDraft = resp.yaml || "";
    state.settingsDirty = false;
  }

  for (const b of document.querySelectorAll("#settings-mode-seg button")) {
    b.setAttribute("aria-pressed", String(b.dataset.mode === state.settingsMode));
  }

  if (state.settingsMode === "yaml") {
    const area = el("textarea", {
      class: "settings-yaml",
      "aria-label": "Raw config.yaml",
      value: state.settingsYamlDraft,
      spellcheck: "false",
      oninput: (e) => { state.settingsYamlDraft = e.target.value; state.settingsDirty = true; },
    });
    container.replaceChildren(area);
    return;
  }

  const d = state.settingsDraft;
  const markDirty = () => { state.settingsDirty = true; };

  // 1. Modules
  const modCard = el("section", { class: "settings-card" },
    el("h3", { text: "Modules" }),
    el("p", { class: "quiet sub", text: "Disabled modules hide their buttons and tabs immediately. Items tagged restart need a daemon restart to start or stop background watchers." }),
    el("div", { class: "settings-grid" }, ...moduleMeta.map((m) => toggleCard(
      m.label, m.desc, d.modules[m.key],
      (val) => { d.modules[m.key] = val; markDirty(); },
      m.restart,
    ))));

  // 2. Board & Notes
  const boardNotesCard = el("section", { class: "settings-card" },
    el("h3", { text: "Board & Notes" }),
    el("div", { class: "settings-grid" },
      fieldInput("Doing timeout (e.g. 72h, 3d)", d.board.doing_timeout, (v) => { d.board.doing_timeout = v; markDirty(); }, { placeholder: "72h" }),
      fieldInput("Cold nudge after (e.g. 14d)", d.board.cold_nudge_after, (v) => { d.board.cold_nudge_after = v; markDirty(); }, { placeholder: "14d" })),
    el("div", { class: "settings-grid" },
      toggleCard("Show notes", "Show the Notes tab and notes on tasks.", d.notes.show, (v) => { d.notes.show = v; markDirty(); }),
      toggleCard("Nest under tasks", "Group task notes beneath their parent task.", d.notes.nest, (v) => { d.notes.nest = v; markDirty(); }),
      toggleCard("Free-floating inbox", "Show unfiled notes in the Inbox section.", d.notes.free_floating, (v) => { d.notes.free_floating = v; markDirty(); }),
      toggleCard("Notes from tools", "Show notes written by connected AI tools.", d.notes.from_tools, (v) => { d.notes.from_tools = v; markDirty(); })));

  // 3. Nudges
  const nudgesCard = el("section", { class: "settings-card" },
    el("h3", { text: "Nudges & quiet hours" }),
    el("div", { class: "settings-grid" },
      fieldInput("Daily digest time (24h, e.g. 09:00)", d.nudges.digest_time, (v) => { d.nudges.digest_time = v; markDirty(); }, { placeholder: "09:00" }),
      fieldInput("Quiet hours (e.g. 18:00-08:30)", d.nudges.quiet_hours, (v) => { d.nudges.quiet_hours = v; markDirty(); }, { placeholder: "18:00-08:30" })));

  // 4. Repositories & Discovery
  const reposCard = el("section", { class: "settings-card" },
    el("h3", { text: "Repositories & Discovery" }),
    el("div", { class: "settings-grid" },
      fieldInput("Scan paths (one per line)", listToLines(d.scan.paths), (v) => { d.scan.paths = linesToList(v); markDirty(); }, { multiline: true, placeholder: "~/code" }),
      fieldInput("Explicit watched repos (one per line)", listToLines(d.git.repos), (v) => { d.git.repos = linesToList(v); markDirty(); }, { multiline: true, placeholder: "~/code/herd" })),
    el("div", { class: "settings-grid" },
      fieldInput("Scan depth", d.scan.depth, (v) => { d.scan.depth = v; markDirty(); }, { type: "number", min: 0 }),
      fieldInput("Scan interval (e.g. 10m)", d.scan.interval, (v) => { d.scan.interval = v; markDirty(); }, { placeholder: "10m" }),
      fieldInput("Stale worktree age (e.g. 14d)", d.git.loose_ends.worktree_after, (v) => { d.git.loose_ends.worktree_after = v; markDirty(); }, { placeholder: "14d" }),
      fieldInput("Old stash age (e.g. 30d)", d.git.loose_ends.stash_after, (v) => { d.git.loose_ends.stash_after = v; markDirty(); }, { placeholder: "30d" }),
      fieldInput("Unpushed commit age (e.g. 2d)", d.git.loose_ends.unpushed_after, (v) => { d.git.loose_ends.unpushed_after = v; markDirty(); }, { placeholder: "2d" }),
      toggleCard("Background git fetch", "Opt-in periodic fetch on watched repos.", d.git.fetch, (v) => { d.git.fetch = v; markDirty(); }, true)));

  // 5. AI tools & Git hosts
  const sourcesCard = el("section", { class: "settings-card" },
    el("h3", { text: "AI tools & Git hosts" }),
    el("div", { class: "settings-grid" },
      toggleCard("Claude Code", "Read local plans, sessions and token usage (never transcripts).", d.sources.claude_code.enabled, (v) => { d.sources.claude_code.enabled = v; markDirty(); }, true),
      fieldInput("Claude Code dir (optional)", d.sources.claude_code.dir, (v) => { d.sources.claude_code.dir = v; markDirty(); }, { placeholder: "~/.claude" }),
      toggleCard("Codex", "Read local plans, sessions and token usage.", d.sources.codex.enabled, (v) => { d.sources.codex.enabled = v; markDirty(); }, true),
      fieldInput("Codex dir (optional)", d.sources.codex.dir, (v) => { d.sources.codex.dir = v; markDirty(); }, { placeholder: "~/.codex" }),
      toggleCard("Cursor", "Read local plans, sessions and token usage.", d.sources.cursor.enabled, (v) => { d.sources.cursor.enabled = v; markDirty(); }, true),
      fieldInput("Cursor dir (optional)", d.sources.cursor.dir, (v) => { d.sources.cursor.dir = v; markDirty(); }, { placeholder: "~/.cursor" }),
      toggleCard("GitHub reviews", "Read-only poll for PRs waiting on you (token via env).", d.sources.github.enabled, (v) => { d.sources.github.enabled = v; markDirty(); }, true),
      fieldInput("GitHub token env var", d.sources.github.token_env, (v) => { d.sources.github.token_env = v; markDirty(); }, { placeholder: "GITHUB_TOKEN" }),
      toggleCard("GitLab reviews", "Read-only poll for MRs waiting on you (token via env).", d.sources.gitlab.enabled, (v) => { d.sources.gitlab.enabled = v; markDirty(); }, true),
      fieldInput("GitLab URL", d.sources.gitlab.url, (v) => { d.sources.gitlab.url = v; markDirty(); }, { placeholder: "https://gitlab.com" })));

  // 6. Web, Handoff & Local LLM
  const netCard = el("section", { class: "settings-card" },
    el("h3", { text: "Web UI, Handoff & Local LLM" }),
    el("div", { class: "settings-grid" },
      toggleCard("Web UI enabled", "Serve this local web UI from the daemon.", d.web.enabled, (v) => { d.web.enabled = v; markDirty(); }, true),
      fieldInput("Web address", d.web.addr, (v) => { d.web.addr = v; markDirty(); }, { placeholder: "127.0.0.1:7070" }),
      fieldInput("Handoff default folder", d.handoff.dir, (v) => { d.handoff.dir = v; markDirty(); }, { placeholder: "~/code" }),
      fieldInput("Local LLM URL", d.llm.url, (v) => { d.llm.url = v; markDirty(); }, { placeholder: "http://127.0.0.1:11434" }),
      fieldInput("Local LLM model", d.llm.model, (v) => { d.llm.model = v; markDirty(); }, { placeholder: "llama3.2" })));

  container.replaceChildren(modCard, boardNotesCard, nudgesCard, reposCard, sourcesCard, netCard);
}

async function saveSettings() {
  if (!state.cfgResp || !state.cfgResp.editable) return;
  showSettingsBanner("", "");
  const payload = state.settingsMode === "yaml"
    ? { yaml: state.settingsYamlDraft }
    : { config: state.settingsDraft };
  try {
    const res = await api("PUT", "/v1/config", payload);
    applyConfig(res);
    drawSettings(true);
    if (res.restart_required) {
      showSettingsBanner("warn", `Saved to ${shortPath(res.path)}. UI & live switches updated now; restart the Herd daemon for background watcher or listener changes.`);
    } else {
      showSettingsBanner("ok", `Saved to ${shortPath(res.path)} and applied live.`);
    }
    toast("Settings saved");
    await load();
  } catch (err) {
    showSettingsBanner("warn", `Could not save settings: ${err.message}`);
    toast(err.message);
  }
}

// Slide-over Detail & Resume Drawer
function closeDrawer() {
  state.drawerRef = null;
  state.drawerEditing = false;
  $("#drawer").hidden = true;
  $("#drawer-backdrop").hidden = true;
}

async function openDrawer(ref) {
  state.drawerRef = ref;
  state.drawerEditing = false;
  $("#drawer-backdrop").hidden = false;
  $("#drawer").hidden = false;
  $("#drawer-title").textContent = "Loading…";
  $("#drawer-meta").textContent = "";
  $("#drawer-content").replaceChildren();

  try {
    const fetchResume = cfgModules().session_resume
      ? api("GET", `/v1/items/${ref}/resume`).catch(() => null)
      : Promise.resolve(null);
    const [it, res] = await Promise.all([api("GET", `/v1/items/${ref}`), fetchResume]);
    if (state.drawerRef !== ref) return;
    renderDrawer(it, res);
  } catch (err) {
    toast(err.message);
    closeDrawer();
  }
}

function renderDrawer(it, res) {
  const g = $("#drawer-glyph");
  g.className = `glyph ${it.state || ""}`;
  g.textContent = glyphs[it.state] || "·";
  $("#drawer-title").textContent = it.title;
  $("#drawer-meta").textContent = [
    stateLabels[it.state] || it.state,
    it.short_id,
    it.updated ? `updated ${ago(it.updated)} ago` : "",
    it.spaces && it.spaces.length ? it.spaces.join(", ") : "",
    it.tags && it.tags.length ? it.tags.map((t) => `#${t}`).join(" ") : "",
  ].filter(Boolean).join(" · ");

  const content = $("#drawer-content");
  const blocks = [];

  // Project metadata
  const repo = (it.links && it.links.repo) || (res && res.repo) || "";
  const branch = (it.links && it.links.branch) || (res && res.branch) || "";
  const worktree = (it.links && it.links.worktree) || (res && res.worktree) || "";
  if (repo || branch || worktree) {
    const dl = el("dl", { class: "detail-kv" });
    if (repo) dl.append(el("dt", { text: "Project" }), el("dd", { title: repo, text: shortPath(repo) }));
    if (branch) dl.append(el("dt", { text: "Branch" }), el("dd", { text: branch }));
    if (worktree) dl.append(el("dt", { text: "Worktree" }), el("dd", { title: worktree, text: shortPath(worktree) }));
    blocks.push(el("section", { class: "detail-block" }, el("h2", { text: "Project" }), dl));
  }

  // Quick actions + inline edit toggle
  const dropWrap = el("div", { hidden: true });
  const editWrap = el("div", { hidden: !state.drawerEditing });
  const refreshDrawer = () => openDrawer(it.short_id);
  const actRow = el("div", { class: "row" });
  if (left[it.column]) {
    actRow.append(el("button", {
      type: "button", text: `← ${stateLabels[left[it.column]] || left[it.column]}`,
      onclick: () => act("Moved", () => api("POST", `/v1/items/${it.short_id}/move`, { state: left[it.column] })).then(refreshDrawer),
    }));
  }
  if (right[it.column]) {
    actRow.append(el("button", {
      type: "button", class: "primary", text: `→ ${stateLabels[right[it.column]] || right[it.column]}`,
      onclick: () => act("Moved", () => api("POST", `/v1/items/${it.short_id}/move`, { state: right[it.column] })).then(refreshDrawer),
    }));
  }
  actRow.append(el("button", {
    type: "button", text: it.pinned ? "Unpin Today" : "Pin to Today",
    onclick: () => act(it.pinned ? "Unpinned" : "Pinned", () => api("PATCH", `/v1/items/${it.short_id}`, { pinned: !it.pinned })).then(refreshDrawer),
  }));
  actRow.append(el("button", {
    type: "button", text: state.drawerEditing ? "Cancel edit" : "Edit",
    onclick: () => { state.drawerEditing = !state.drawerEditing; renderDrawer(it, res); },
  }));
  if (it.origin === "auto") {
    actRow.append(el("button", {
      type: "button", text: "Keep",
      onclick: () => act(`Kept ${it.title}`, () => api("POST", `/v1/items/${it.short_id}/keep`)).then(refreshDrawer),
    }));
    actRow.append(el("button", {
      type: "button", text: "Dismiss",
      onclick: () => act(`Dismissed ${it.title}`, () => api("POST", `/v1/items/${it.short_id}/dismiss`), { closeDrawer: true }),
    }));
  }
  if (it.state !== "needs_you" && it.column !== "done") {
    actRow.append(el("button", {
      type: "button", text: "! Needs you",
      onclick: () => act("Marked needs you", () => api("POST", `/v1/items/${it.short_id}/move`, { state: "needs_you" })).then(refreshDrawer),
    }));
  }
  if (it.state === "going_cold") {
    actRow.append(el("button", {
      type: "button", text: "Undo cold",
      onclick: () => act("Back in Doing", () => api("POST", `/v1/items/${it.short_id}/undo`)).then(refreshDrawer),
    }));
  }
  if (it.state !== "parked" && it.column !== "done") {
    actRow.append(el("button", {
      type: "button", text: "Park",
      onclick: () => act("Parked", () => api("POST", `/v1/items/${it.short_id}/move`, { state: "parked" })).then(refreshDrawer),
    }));
  }
  if (it.column !== "done") {
    actRow.append(el("button", {
      type: "button", text: "Drop…",
      onclick: () => {
        const input = el("input", { placeholder: "Why drop this task?", autocomplete: "off", required: true });
        const form = el("form", {
          class: "inline-form",
          onsubmit: (ev) => {
            ev.preventDefault();
            const reason = input.value.trim();
            if (!reason) return;
            act("Dropped", () => api("POST", `/v1/items/${it.short_id}/move`, { state: "dropped", reason })).then(refreshDrawer);
          },
        }, input, el("button", { type: "submit", text: "Drop" }));
        dropWrap.replaceChildren(form);
        dropWrap.hidden = false;
        input.focus();
      },
    }));
  }
  if (it.plan) {
    const picker = sendSelect(it);
    if (picker) actRow.append(picker);
  }

  if (state.drawerEditing) {
    const titleIn = el("input", { value: it.title || "", required: true });
    const crumbIn = el("input", { value: it.breadcrumb || "", placeholder: "Short note on where you got to…" });
    const branchIn = el("input", { value: branch, placeholder: "feat/branch-name" });
    const tagsIn = el("input", { value: (it.tags || []).join(", "), placeholder: "tag1, tag2" });
    const bodyIn = el("textarea", { value: it.body || "" });
    const editForm = el("form", {
      class: "edit-form",
      onsubmit: (ev) => {
        ev.preventDefault();
        const links = { ...(it.links || {}) };
        if (branchIn.value.trim()) links.branch = branchIn.value.trim();
        else delete links.branch;
        const tags = tagsIn.value.split(",").map((s) => s.trim().replace(/^#/, "")).filter(Boolean);
        const patch = {
          title: titleIn.value.trim(),
          breadcrumb: crumbIn.value.trim(),
          body: bodyIn.value,
          tags,
          links,
        };
        act("Updated task", () => api("PATCH", `/v1/items/${it.short_id}`, patch)).then(() => {
          state.drawerEditing = false;
          refreshDrawer();
        });
      },
    },
      el("label", {}, "Title", titleIn),
      el("label", {}, "Where you got to", crumbIn),
      el("label", {}, "Branch", branchIn),
      el("label", {}, "Tags (comma-separated)", tagsIn),
      el("label", {}, "Body", bodyIn),
      el("div", { class: "row" },
        el("button", { type: "submit", class: "primary", text: "Save changes" }),
        el("button", { type: "button", text: "Cancel", onclick: () => { state.drawerEditing = false; renderDrawer(it, res); } })));
    editWrap.replaceChildren(editForm);
  }

  blocks.push(el("section", { class: "detail-block" }, el("h2", { text: "Actions" }), actRow, dropWrap, editWrap));

  // Timebox controls (hidden when timebox module is off)
  if (cfgModules().timebox) {
    const box = state.boxes.find((b) => b.item && b.item.id === it.id);
    const tbRow = el("div", { class: "row" });
    if (!box) {
      tbRow.append(el("button", {
        type: "button", text: "Start 25m time box",
        onclick: () => act("Time box started", () => api("POST", `/v1/items/${it.short_id}/timebox`, { action: "start", for: "25m" })).then(refreshDrawer),
      }));
    } else {
      tbRow.append(
        el("button", {
          type: "button", text: box.running ? "Pause box" : "Resume box",
          onclick: () => act("Updated time box", () => api("POST", `/v1/items/${it.short_id}/timebox`, { action: box.running ? "pause" : "resume" })).then(refreshDrawer),
        }),
        el("button", {
          type: "button", text: "+10m",
          onclick: () => act("Extended 10m", () => api("POST", `/v1/items/${it.short_id}/timebox`, { action: "extend", for: "10m" })).then(refreshDrawer),
        }),
        el("button", {
          type: "button", text: "Cancel box",
          onclick: () => act("Time box cancelled", () => api("POST", `/v1/items/${it.short_id}/timebox`, { action: "cancel" })).then(refreshDrawer),
        }));
    }
    blocks.push(el("section", { class: "detail-block" }, el("h2", { text: "Time box" }), tbRow));
  }

  // Breadcrumb & Body
  if (!state.drawerEditing) {
    if (it.breadcrumb || (res && res.breadcrumb)) {
      blocks.push(el("section", { class: "detail-block" },
        el("h2", { text: "Where you got to" }),
        el("p", { text: it.breadcrumb || res.breadcrumb })));
    }
    if (it.body && it.body.trim()) {
      blocks.push(el("section", { class: "detail-block" },
        el("h2", { text: "Body" }),
        el("pre", { class: "detail-body", text: it.body.trim() })));
    }
  }

  // Resume info (commits & uncommitted changes)
  if (res && ((res.commits && res.commits.length) || (res.changes && res.changes.length) || res.repo_error)) {
    const resumeBlock = el("section", { class: "detail-block" }, el("h2", { text: "Pick up where you left off" }));
    if (res.commits && res.commits.length) {
      resumeBlock.append(el("ul", { class: "commit-list" }, ...res.commits.map((c) => el("li", {},
        el("span", { class: "commit-hash", text: (c.hash || "").slice(0, 7) }),
        el("span", { text: c.subject })))));
    }
    if (res.changes && res.changes.length) {
      resumeBlock.append(el("ul", { class: "commit-list" }, ...res.changes.map((c) => el("li", {},
        el("span", { class: "change-code", text: c.code }),
        el("span", { text: c.path })))));
    }
    if (res.repo_error) resumeBlock.append(el("p", { class: "quiet sub", text: `Couldn't read the repo: ${res.repo_error}` }));
    blocks.push(resumeBlock);
  }

  // Notes under this task + inline add note (hidden if notes.show or notes.nest is off)
  const ncfg = cfgNotes();
  if (ncfg.show && ncfg.nest) {
    const childNotes = state.items.filter((n) => n.type === "note" && n.parent === it.id);
    const noteInput = el("input", { placeholder: "Add a note to this task…", autocomplete: "off", required: true });
    const noteForm = el("form", {
      class: "inline-form",
      onsubmit: (ev) => {
        ev.preventDefault();
        const title = noteInput.value.trim();
        if (!title) return;
        act("Added note", () => api("POST", "/v1/items", { type: "note", title, parent: it.id, spaces: it.spaces })).then(() => {
          noteInput.value = "";
          refreshDrawer();
        });
      },
    }, noteInput, el("button", { type: "submit", text: "Add" }));

    blocks.push(el("section", { class: "detail-block" },
      el("h2", { text: `Notes (${childNotes.length})` }),
      childNotes.length
        ? el("ul", {}, ...childNotes.map((n) => el("li", { class: "row-item" },
            el("span", { class: "title", text: n.title }),
            el("span", { class: "age", text: ago(n.updated) }))))
        : el("p", { class: "quiet sub", text: "No notes on this task yet." }),
      noteForm));
  }

  content.replaceChildren(...blocks);
}

// View switching & shortcuts modal
function showView(view) {
  state.view = validViews.includes(view) ? view : "board";
  localStorage.setItem("herd.view", state.view);
  for (const v of validViews) {
    $(`#view-${v}`).hidden = v !== state.view;
  }
  for (const b of document.querySelectorAll(".views button")) {
    if (b.dataset.view === state.view) b.setAttribute("aria-current", "page");
    else b.removeAttribute("aria-current");
  }
  if (state.view === "settings") drawSettings(false);
}

function toggleShortcuts(open) {
  const show = open === undefined ? $("#shortcuts").hidden : open;
  $("#shortcuts").hidden = !show;
  $("#shortcuts-backdrop").hidden = !show;
}

function drawSpaces(items) {
  const names = new Set();
  for (const it of items) for (const s of it.spaces || []) names.add(s);
  const select = $("#space");
  const keep = state.space;
  select.replaceChildren(el("option", { value: "", text: "All" }), ...[...names].sort().map((s) => el("option", { value: s, text: s })));
  select.value = keep;
}

// Load all state from /v1/* with queued reload so back-to-back mutations
// never drop a refresh.
let loading = null;
let reloadQueued = false;
async function load(opts = {}) {
  if (loading) {
    reloadQueued = true;
    return loading;
  }
  const sp = encodeURIComponent(state.space);
  const bq = `?space=${sp}${state.parked ? "&parked=1" : ""}`;
  const q = `?space=${sp}`;

  loading = (async () => {
    try {
      if (!state.config || opts.refreshConfig) {
        const cfgResp = await api("GET", "/v1/config").catch(() => null);
        if (cfgResp) {
          applyConfig(cfgResp);
          if (state.view === "settings" && !state.settingsDirty) drawSettings(true);
        }
      }
      const mods = cfgModules();
      const [items, targets] = await Promise.all([
        api("GET", "/v1/items"),
        mods.handoff ? api("GET", "/v1/handoff-targets").catch(() => []) : Promise.resolve([]),
      ]);
      state.items = items || [];
      state.targets = targets || [];
      drawSpaces(state.items);
      drawPlans(state.items);
      drawNotes(state.items);

      const tasks = [
        api("GET", `/v1/board${bq}`).then(drawBoard),
        api("GET", `/v1/nudge${q}`).then(drawNudge),
        api("GET", "/v1/loose-ends").then((les) => drawLoose(les || [])),
        mods.auto_record
          ? api("GET", "/v1/auto").then(drawNoticed, () => drawNoticed(null))
          : Promise.resolve(drawNoticed(null)),
        mods.timebox
          ? api("GET", "/v1/timeboxes").then(drawTimeboxes, () => drawTimeboxes([]))
          : Promise.resolve(drawTimeboxes([])),
        mods.churn
          ? api("GET", "/v1/churn").then(drawChurn, () => drawChurn(null))
          : Promise.resolve(drawChurn(null)),
        cfgMeshOn()
          ? api("GET", "/v1/conflicts").then(drawConflicts, () => drawConflicts(null))
          : Promise.resolve(drawConflicts(null)),
        mods.divergence || mods.duplicate_repos
          ? api("GET", "/v1/drift").then(drawDrift, () => drawDrift(null))
          : Promise.resolve(drawDrift(null)),
        api("GET", "/v1/repos").then(drawRepos, () => drawRepos(null)),
      ];
      if (state.view === "graph") {
        tasks.push(api("GET", `/v1/graph${q}&by=${encodeURIComponent(state.by)}`).then(drawGraph));
      }
      if (state.view === "recap") {
        tasks.push(api("GET", `/v1/recap${q}&by=${encodeURIComponent(state.recapBy)}&back=${state.recapBack}`).then(drawRecap));
      }
      await Promise.all(tasks);
      if (state.view === "settings" && !state.settingsDirty) {
        drawSettings(false);
      }
    } catch (err) {
      toast(err.message);
    }
  })().finally(() => {
    loading = null;
    if (reloadQueued) {
      reloadQueued = false;
      load();
    }
  });
  return loading;
}

// Redraw at most a few times a second, however busy the feed is.
let pending = false;
let pendingConfig = false;
function soon(refreshConfig = false) {
  if (refreshConfig) pendingConfig = true;
  if (pending) return;
  pending = true;
  setTimeout(() => {
    const rc = pendingConfig;
    pending = false;
    pendingConfig = false;
    load({ refreshConfig: rc });
  }, 180);
}

function follow() {
  const es = new EventSource("/v1/events");
  es.onopen = () => { $("#live").classList.add("on"); $("#live").title = "Live updates connected"; };
  es.onerror = () => { $("#live").classList.remove("on"); $("#live").title = "Reconnecting…"; };
  es.onmessage = () => soon(false);
  for (const kind of [
    "item.changed", "item.removed", "item.touched", "item.auto_recorded",
    "nudge.changed", "loose_end.added", "loose_end.removed", "timebox.changed",
  ]) {
    es.addEventListener(kind, () => soon(false));
  }
  es.addEventListener("config.changed", () => soon(true));
  es.addEventListener("item.swept", (m) => {
    soon(false);
    const ev = JSON.parse(m.data);
    toast("A quiet task went cold.", { label: "Undo", run: () => act("Back in Doing", () => api("POST", `/v1/items/${ev.id}/undo`)) });
  });
}

function showCol(col) {
  state.col = col;
  document.body.dataset.col = col;
  for (const b of document.querySelectorAll(".col-tabs button")) {
    if (b.dataset.col === col) b.setAttribute("aria-current", "true");
    else b.removeAttribute("aria-current");
  }
}

// Event wiring
for (const b of document.querySelectorAll(".views button")) {
  b.addEventListener("click", () => { showView(b.dataset.view); load(); });
}
for (const b of document.querySelectorAll(".col-tabs button")) {
  b.addEventListener("click", () => showCol(b.dataset.col));
}
for (const b of document.querySelectorAll("#add-kind-seg button")) {
  b.addEventListener("click", () => {
    state.addKind = b.dataset.kind;
    for (const x of document.querySelectorAll("#add-kind-seg button")) {
      x.setAttribute("aria-pressed", String(x.dataset.kind === state.addKind));
    }
    $("#add-title").placeholder = state.addKind === "note" ? "Capture a half-thought…" : "What are you going to do?";
    $("#add-repo-wrap").hidden = state.addKind === "note";
  });
}
for (const b of document.querySelectorAll("#settings-mode-seg button")) {
  b.addEventListener("click", () => {
    state.settingsMode = b.dataset.mode;
    drawSettings(false);
  });
}

$("#settings-save").addEventListener("click", saveSettings);
$("#settings-revert").addEventListener("click", () => {
  showSettingsBanner("", "");
  load({ refreshConfig: true }).then(() => drawSettings(true));
});

$("#add").addEventListener("submit", (e) => {
  e.preventDefault();
  const input = $("#add-title");
  const title = input.value.trim();
  if (!title) return;
  if (state.addKind === "note" && cfgModules().quick_capture) {
    act("Captured note", () => api("POST", "/v1/capture", { text: title })).then(() => { input.value = ""; });
    return;
  }
  const spaces = state.space ? [state.space] : undefined;
  const repo = $("#add-repo").value;
  const links = repo ? { repo } : undefined;
  act(`Added ${title}`, () => api("POST", "/v1/items", { title, spaces, links })).then(() => { input.value = ""; });
});

$("#note-capture").addEventListener("submit", (e) => {
  e.preventDefault();
  const input = $("#note-text");
  const text = input.value.trim();
  if (!text) return;
  act("Captured note", () => api("POST", "/v1/capture", { text })).then(() => { input.value = ""; });
});

$("#search").addEventListener("focus", () => {
  drawSearchChips($("#search").value);
  if (!$("#search").value.trim()) {
    $("#search-title").textContent = "Search — type a title, branch, project, or pick a filter";
    $("#search-results").replaceChildren();
  }
  $("#search-panel").hidden = false;
});
$("#search").addEventListener("input", (e) => {
  clearTimeout(searchTimer);
  const val = e.target.value;
  if (!val.trim()) { $("#search-panel").hidden = true; return; }
  searchTimer = setTimeout(() => runSearch(val), 180);
});
$("#search").addEventListener("keydown", (e) => {
  if (e.key === "Enter") { clearTimeout(searchTimer); runSearch(e.target.value); }
  if (e.key === "Escape") { closeSearch(); e.target.blur(); }
});
$("#search-close").addEventListener("click", closeSearch);

$("#parked").checked = state.parked;
$("#parked").addEventListener("change", (e) => {
  state.parked = e.target.checked;
  localStorage.setItem("herd.parked", state.parked ? "1" : "0");
  load();
});
$("#space").addEventListener("change", (e) => {
  state.space = e.target.value;
  localStorage.setItem("herd.space", state.space);
  load();
  if (!$("#search-panel").hidden) runSearch($("#search").value);
});
$("#graph-by").value = state.by;
$("#graph-by").addEventListener("change", (e) => {
  state.by = e.target.value;
  localStorage.setItem("herd.by", state.by);
  load();
});
$("#recap-by").value = state.recapBy;
$("#recap-by").addEventListener("change", (e) => {
  state.recapBy = e.target.value;
  localStorage.setItem("herd.recapBy", state.recapBy);
  load();
});
$("#recap-back").value = String(state.recapBack);
$("#recap-back").addEventListener("change", (e) => {
  state.recapBack = Number(e.target.value);
  localStorage.setItem("herd.recapBack", String(state.recapBack));
  load();
});
$("#recap-copy").addEventListener("click", () => {
  if (!state.lastRecap) return;
  navigator.clipboard.writeText(recapToMarkdown(state.lastRecap))
    .then(() => toast("Copied Friday recap Markdown"))
    .catch((err) => toast(err.message));
});

$("#drawer-close").addEventListener("click", closeDrawer);
$("#drawer-backdrop").addEventListener("click", closeDrawer);
$("#shortcuts-btn").addEventListener("click", () => toggleShortcuts());
$("#shortcuts-close").addEventListener("click", () => toggleShortcuts(false));
$("#shortcuts-backdrop").addEventListener("click", () => toggleShortcuts(false));

// Keyboard shortcuts when not typing in a field
document.addEventListener("keydown", (e) => {
  const tag = (e.target && e.target.tagName) || "";
  const typing = tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT";
  if (e.key === "Escape") {
    if (!$("#shortcuts").hidden) { toggleShortcuts(false); return; }
    if (!$("#drawer").hidden) { closeDrawer(); return; }
    if (!$("#search-panel").hidden || $("#search").value) { closeSearch(); $("#search").blur(); return; }
  }
  if (typing || e.metaKey || e.ctrlKey || e.altKey) return;
  if (e.key === "/") { e.preventDefault(); $("#search").focus(); return; }
  if (e.key === "?") { e.preventDefault(); toggleShortcuts(); return; }
  const idx = Number(e.key) - 1;
  if (idx >= 0 && idx < validViews.length) {
    const btn = document.querySelector(`.views button[data-view="${validViews[idx]}"]`);
    if (btn && !btn.hidden) {
      showView(validViews[idx]);
      load();
    }
  }
});

// Swipe between columns on a phone.
let startX = null;
$("#board").addEventListener("touchstart", (e) => { startX = e.touches[0].clientX; }, { passive: true });
$("#board").addEventListener("touchend", (e) => {
  if (startX === null) return;
  const dx = e.changedTouches[0].clientX - startX;
  startX = null;
  if (Math.abs(dx) < 60) return;
  const order = ["todo", "doing", "done"];
  const i = order.indexOf(state.col) + (dx < 0 ? 1 : -1);
  if (i >= 0 && i < order.length) showCol(order[i]);
});

drawSearchChips("");
showCol(state.col);
showView(state.view);
load();
follow();
