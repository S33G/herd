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
// Right and left moves, as in the TUI.
const right = { todo: "moving", doing: "done" };
const left = { doing: "going_cold", done: "captured" };
const validViews = ["board", "graph", "notes", "loose", "noticed", "recap"];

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
  lastRecap: null,
  drawerRef: null,
};

async function api(method, path, body) {
  const res = await fetch(path, {
    method,
    headers: body ? { "Content-Type": "application/json" } : {},
    body: body ? JSON.stringify(body) : undefined,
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

function projHead(g) {
  const sp = shortPath(g.path);
  const showPath = sp && sp !== g.name;
  return el("div", { class: `proj-head${g.path ? "" : " general"}` },
    el("span", { class: "proj-name", text: g.name }),
    showPath ? el("span", { class: "proj-path", title: g.path, text: sp }) : null);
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

let toastTimer;
function toast(text, action) {
  const t = $("#toast");
  t.replaceChildren(el("span", { text }));
  if (action) t.append(el("button", { type: "button", text: action.label, onclick: () => { t.hidden = true; action.run(); } }));
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { t.hidden = true; }, action ? 10000 : 4000);
}

async function act(label, fn) {
  try {
    await fn();
    if (label) toast(label);
    return true;
  } catch (err) {
    toast(err.message);
    return false;
  }
}

function openTasks() {
  return state.items.filter((it) => it.type === "task" && it.column !== "done");
}

function sendSelect(it) {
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
  const li = el("li", {
    class: `item ${e.state}`,
    title: [stateLabels[e.state] || e.state, e.short_id, shortPath(e.links && e.links.repo)].filter(Boolean).join(" · "),
    onclick: () => openDrawer(e.short_id),
  },
    el("span", { class: "glyph", "aria-hidden": "true", text: glyphs[e.state] || "·" }),
    el("span", { class: "title", text: e.title }),
    e.origin === "auto" ? el("span", { class: "badge", text: "auto" }) : null,
    branch ? el("span", { class: "branch-chip", title: branch, text: branch }) : null,
    el("span", { class: "age", text: ago(e.last_activity) }),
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
  if (state.boxes.some((b) => b.running)) drawTimeboxes(state.boxes);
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
  cardEl.hidden = !w;
  if (!w) return;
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
  const rows = $("#graph-rows");
  rows.replaceChildren(...g.repos.map((r) => {
    const ids = r.plans.filter((id) => plans.has(id));
    const nodes = ids.map((id) => {
      const n = plans.get(id);
      const folded = [
        n.commits && `${n.commits} commit${n.commits === 1 ? "" : "s"}`,
        n.sessions && `${n.sessions} session${n.sessions === 1 ? "" : "s"}`,
        n.handoffs && `sent ${n.handoffs}×`,
        n.tokens && `${tokens(n.tokens)} tokens`,
      ].filter(Boolean).join(" · ");
      const node = el("li", { class: `node ${n.state}`, id: `node-${n.id}`, onclick: () => openDrawer(n.short_id) },
        el("div", { class: "line" },
          el("span", { class: "glyph", "aria-hidden": "true", text: glyphs[n.state] || "·" }),
          el("span", { class: "title", text: n.title })),
        el("div", { class: "who" },
          el("span", { class: `by ${n.created_by === "you" ? "person" : "tool"}`, text: `Created by ${n.created_by}` }),
          n.worked_on && n.worked_on.length ? el("span", { text: ` · also ${n.worked_on.join(", ")}` }) : null),
        folded ? el("div", { class: "age", text: folded }) : null,
        n.plan ? sendSelect(n) : null);
      return node;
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
  const notes = items.filter((it) => it.type === "note" && (!state.space || (it.spaces || []).includes(state.space)));
  if (!notes.length) {
    container.replaceChildren(el("p", { class: "quiet", text: "No notes yet. Capture one above." }));
    return;
  }
  const free = notes.filter((n) => !n.parent);
  const byParent = new Map();
  for (const n of notes) {
    if (!n.parent) continue;
    if (!byParent.has(n.parent)) byParent.set(n.parent, []);
    byParent.get(n.parent).push(n);
  }
  const tasks = openTasks();
  const noteRow = (n) => {
    const fileSelect = el("select", { "aria-label": `File ${n.title} under a task` },
      el("option", { value: "", text: "File under…" }),
      ...tasks.map((t) => el("option", { value: t.short_id, text: `${t.title}${t.links && t.links.repo ? ` (${projectName(t.links.repo)})` : ""}` })));
    fileSelect.addEventListener("change", () => {
      const parent = fileSelect.value;
      fileSelect.value = "";
      if (parent) act("Filed note", () => api("POST", `/v1/items/${n.short_id}/file`, { parent }));
    });
    const sp = !n.parent ? shortPath(n.links && n.links.repo) : "";
    return el("li", { class: "row-item" },
      el("div", { class: "main" },
        el("span", { class: "title", text: n.title }),
        sp ? el("span", { class: "proj-path", title: n.links.repo, text: sp }) : null,
        el("span", { class: "age", text: ago(n.updated) })),
      el("div", { class: "row-actions" },
        el("button", { type: "button", text: "Make task", onclick: () => act(`Now a task: ${n.title}`, () => api("POST", `/v1/items/${n.short_id}/promote`)) }),
        tasks.length ? fileSelect : null,
        el("button", { type: "button", text: "Clear", onclick: () => act(`Cleared ${n.title}`, () => api("DELETE", `/v1/items/${n.short_id}`)) })));
  };

  const sections = [];
  if (free.length) {
    sections.push(el("section", { class: "group-card" },
      el("div", { class: "proj-head" }, el("span", { class: "proj-name", text: `Inbox (${free.length})` })),
      el("ul", {}, ...free.map(noteRow))));
  }
  for (const [parentID, list] of byParent.entries()) {
    const p = items.find((x) => x.id === parentID);
    const sp = p && p.links && p.links.repo ? shortPath(p.links.repo) : "";
    sections.push(el("section", { class: "group-card" },
      el("div", { class: "proj-head" },
        p ? el("span", { class: `glyph ${p.state}`, "aria-hidden": "true", text: glyphs[p.state] || "·" }) : null,
        el("span", {
          class: "proj-name",
          text: p ? p.title : parentID,
          onclick: p ? () => openDrawer(p.short_id) : null,
        }),
        sp ? el("span", { class: "proj-path", title: p.links.repo, text: sp }) : null),
      el("ul", {}, ...list.map(noteRow))));
  }
  container.replaceChildren(...sections);
}

// Loose ends view (full list, grouped by project)
function drawLoose(les) {
  const badge = $("#nav-loose-count");
  badge.textContent = les.length;
  badge.hidden = !les.length;

  const container = $("#loose-body");
  if (!les.length) {
    container.replaceChildren(el("p", { class: "quiet", text: "No loose ends. Work Herd can't link to a task shows up here." }));
    return;
  }
  const tasks = openTasks();
  const groups = groupByProject(les, (le) => le.repo || "");
  container.replaceChildren(...groups.map((g) => el("section", { class: "group-card" },
    projHead(g),
    el("ul", {}, ...g.items.map((le) => {
      const what = leftoverLabels[le.kind] || (le.count === 1 ? "1 event" : `${le.count} events`);
      const linkSelect = el("select", { "aria-label": `Link ${le.subject || le.branch} to a task` },
        el("option", { value: "", text: "Link to task…" }),
        ...tasks.map((t) => el("option", { value: t.short_id, text: t.title })));
      linkSelect.addEventListener("change", () => {
        const task = linkSelect.value;
        linkSelect.value = "";
        if (task) act("Linked loose end", () => api("POST", `/v1/loose-ends/${le.id}/link`, { task }));
      });
      return el("li", { class: "row-item" },
        el("div", { class: "main" },
          le.branch ? el("span", { class: "badge", text: le.branch }) : null,
          el("span", { class: "title", text: le.subject || "(no subject)" }),
          el("span", { class: "age", text: `${what}, ${ago(le.at)}` })),
        el("div", { class: "row-actions" },
          tasks.length ? linkSelect : null,
          el("button", { type: "button", text: "Dismiss", onclick: () => act("Dismissed", () => api("POST", `/v1/loose-ends/${le.id}/dismiss`)) })));
    })))));
}

// Noticed (auto-recorded) view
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
  container.replaceChildren(...groups.map((g) => el("section", { class: "group-card" },
    projHead(g),
    el("ul", {}, ...g.items.map((it) => {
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
      return el("li", { class: `row-item ${it.state}` },
        el("div", { class: "main" },
          el("span", { class: "glyph", "aria-hidden": "true", text: glyphs[it.state] || "·" }),
          titleEl,
          it.links && it.links.branch ? el("span", { class: "badge", text: it.links.branch }) : null),
        el("div", { class: "row-actions" },
          el("button", { type: "button", class: "primary", text: "Keep", onclick: () => act(`Kept ${it.title}`, () => api("POST", `/v1/items/${it.short_id}/keep`)) }),
          renameBtn,
          el("button", { type: "button", text: "Dismiss", onclick: () => act(`Dismissed ${it.title}`, () => api("POST", `/v1/items/${it.short_id}/dismiss`)) })));
    })))));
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

// Search panel
let searchTimer;
function closeSearch() {
  $("#search").value = "";
  $("#search-panel").hidden = true;
}

async function runSearch(query) {
  const q = query.trim();
  if (!q) { $("#search-panel").hidden = true; return; }
  const params = new URLSearchParams({ q, limit: "50" });
  if (state.space) params.set("space", state.space);
  try {
    const items = await api("GET", `/v1/search?${params}`);
    $("#search-title").textContent = `Search: ${q} (${items.length})`;
    const container = $("#search-results");
    if (!items.length) {
      container.replaceChildren(el("p", { class: "quiet sub", text: "No matching tasks or notes." }));
    } else {
      const groups = groupByProject(items, itemRepo);
      container.replaceChildren(...groups.map((g) => el("div", { class: "proj-group" },
        projHead(g),
        el("ul", {}, ...g.items.map((it) => el("li", {
          class: `row-item clickable ${it.state || ""}`,
          onclick: () => {
            if (it.type === "note") { closeSearch(); showView("notes"); load(); }
            else { closeSearch(); openDrawer(it.short_id); }
          },
        },
          el("div", { class: "main" },
            el("span", { class: "glyph", "aria-hidden": "true", text: it.type === "note" ? "✎" : (glyphs[it.state] || "·") }),
            el("span", { class: "title", text: it.title })),
          el("span", { class: "age", text: it.short_id })))))));
    }
    $("#search-panel").hidden = false;
  } catch (err) {
    toast(err.message);
  }
}

// Slide-over Detail & Resume Drawer
function closeDrawer() {
  state.drawerRef = null;
  $("#drawer").hidden = true;
  $("#drawer-backdrop").hidden = true;
}

async function openDrawer(ref) {
  state.drawerRef = ref;
  $("#drawer-backdrop").hidden = false;
  $("#drawer").hidden = false;
  $("#drawer-title").textContent = "Loading…";
  $("#drawer-meta").textContent = "";
  $("#drawer-content").replaceChildren();

  try {
    const [it, res] = await Promise.all([
      api("GET", `/v1/items/${ref}`),
      api("GET", `/v1/items/${ref}/resume`).catch(() => null),
    ]);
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

  // Quick actions
  const dropWrap = el("div", { hidden: true });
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
  blocks.push(el("section", { class: "detail-block" }, el("h2", { text: "Actions" }), actRow, dropWrap));

  // Timebox controls for this task
  const box = state.boxes.find((b) => b.item && b.item.id === it.id);
  const tbRow = el("div", { class: "row" });
  if (!box) {
    tbRow.append(el("button", {
      type: "button", text: "Start 25m time box",
      onclick: () => act("Time box started", () => api("POST", `/v1/items/${it.short_id}/timebox`, { action: "start", for: "25m" })).then(() => load().then(refreshDrawer)),
    }));
  } else {
    tbRow.append(
      el("button", {
        type: "button", text: box.running ? "Pause box" : "Resume box",
        onclick: () => act("Updated time box", () => api("POST", `/v1/items/${it.short_id}/timebox`, { action: box.running ? "pause" : "resume" })).then(() => load().then(refreshDrawer)),
      }),
      el("button", {
        type: "button", text: "+10m",
        onclick: () => act("Extended 10m", () => api("POST", `/v1/items/${it.short_id}/timebox`, { action: "extend", for: "10m" })).then(() => load().then(refreshDrawer)),
      }),
      el("button", {
        type: "button", text: "Cancel box",
        onclick: () => act("Time box cancelled", () => api("POST", `/v1/items/${it.short_id}/timebox`, { action: "cancel" })).then(() => load().then(refreshDrawer)),
      }));
  }
  blocks.push(el("section", { class: "detail-block" }, el("h2", { text: "Time box" }), tbRow));

  // Breadcrumb & Body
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

  // Notes under this task + inline add note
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
        load().then(refreshDrawer);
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

// Load all state from /v1/*
let loading = null;
async function load() {
  if (loading) return loading;
  const sp = encodeURIComponent(state.space);
  const bq = `?space=${sp}${state.parked ? "&parked=1" : ""}`;
  const q = `?space=${sp}`;
  loading = Promise.all([
    api("GET", "/v1/items"),
    api("GET", "/v1/handoff-targets"),
  ]).then(([items, targets]) => {
    state.items = items || [];
    state.targets = targets || [];
    drawSpaces(state.items);
    drawPlans(state.items);
    drawNotes(state.items);

    const tasks = [
      api("GET", `/v1/board${bq}`).then(drawBoard),
      api("GET", `/v1/nudge${q}`).then(drawNudge),
      api("GET", "/v1/loose-ends").then((les) => drawLoose(les || [])),
      api("GET", "/v1/auto").then(drawNoticed, () => drawNoticed(null)),
      api("GET", "/v1/timeboxes").then(drawTimeboxes, () => drawTimeboxes([])),
      api("GET", "/v1/churn").then(drawChurn, () => drawChurn(null)),
      api("GET", "/v1/conflicts").then(drawConflicts, () => drawConflicts(null)),
      api("GET", "/v1/drift").then(drawDrift, () => drawDrift(null)),
      api("GET", "/v1/repos").then(drawRepos, () => drawRepos(null)),
    ];
    if (state.view === "graph") {
      tasks.push(api("GET", `/v1/graph${q}&by=${encodeURIComponent(state.by)}`).then(drawGraph));
    }
    if (state.view === "recap") {
      tasks.push(api("GET", `/v1/recap${q}&by=${encodeURIComponent(state.recapBy)}&back=${state.recapBack}`).then(drawRecap));
    }
    return Promise.all(tasks);
  }).catch((err) => toast(err.message)).finally(() => { loading = null; });
  return loading;
}

// Redraw at most a few times a second, however busy the feed is.
let pending = false;
function soon() {
  if (pending) return;
  pending = true;
  setTimeout(() => { pending = false; load(); }, 250);
}

function follow() {
  const es = new EventSource("/v1/events");
  es.onopen = () => { $("#live").classList.add("on"); $("#live").title = "Live updates connected"; };
  es.onerror = () => { $("#live").classList.remove("on"); $("#live").title = "Reconnecting…"; };
  es.onmessage = soon;
  for (const kind of ["item.changed", "item.removed", "item.touched", "item.auto_recorded", "nudge.changed", "loose_end.added", "timebox.changed"]) {
    es.addEventListener(kind, soon);
  }
  es.addEventListener("item.swept", (m) => {
    soon();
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
for (const b of document.querySelectorAll(".seg button")) {
  b.addEventListener("click", () => {
    state.addKind = b.dataset.kind;
    for (const x of document.querySelectorAll(".seg button")) {
      x.setAttribute("aria-pressed", String(x.dataset.kind === state.addKind));
    }
    $("#add-title").placeholder = state.addKind === "note" ? "Capture a half-thought…" : "What are you going to do?";
    $("#add-repo-wrap").hidden = state.addKind === "note";
  });
}

$("#add").addEventListener("submit", (e) => {
  e.preventDefault();
  const input = $("#add-title");
  const title = input.value.trim();
  if (!title) return;
  if (state.addKind === "note") {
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

$("#search").addEventListener("input", (e) => {
  clearTimeout(searchTimer);
  const val = e.target.value;
  if (!val.trim()) { $("#search-panel").hidden = true; return; }
  searchTimer = setTimeout(() => runSearch(val), 180);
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
    showView(validViews[idx]);
    load();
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

showCol(state.col);
showView(state.view);
load();
follow();
