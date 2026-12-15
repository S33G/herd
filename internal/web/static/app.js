// Herd's web UI. Plain JavaScript, no build step: it reads the same JSON
// API as the TUI and redraws when the daemon's live feed reports a change.
"use strict";

const glyphs = {
  captured: "+", planned: "○", moving: "▶", needs_you: "!",
  going_cold: "~", parked: "‖", done: "✓", dropped: "×",
};
// Right and left moves, as in the TUI.
const right = { todo: "moving", doing: "done" };
const left = { doing: "going_cold", done: "captured" };

const $ = (sel) => document.querySelector(sel);
const state = {
  space: localStorage.getItem("herd.space") || "",
  col: "doing",
  view: localStorage.getItem("herd.view") || "board",
  by: localStorage.getItem("herd.by") || "",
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
    if (k === "class") n.className = v;
    else if (k === "text") n.textContent = v;
    else if (k.startsWith("on")) n.addEventListener(k.slice(2), v);
    else n.setAttribute(k, v);
  }
  n.append(...children);
  return n;
}

function ago(iso) {
  if (!iso || iso.startsWith("0001")) return "";
  const mins = Math.max(0, (Date.now() - Date.parse(iso)) / 60000);
  if (mins < 60) return `${Math.round(mins)}m`;
  if (mins < 48 * 60) return `${Math.round(mins / 60)}h`;
  return `${Math.round(mins / 1440)}d`;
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
    toast(label);
  } catch (err) {
    toast(err.message);
  }
}

function card(e, col) {
  const actions = el("span", { class: "actions" });
  if (left[col]) {
    actions.append(el("button", {
      type: "button", title: "Move left", "aria-label": `Move ${e.title} left`, text: "‹",
      onclick: () => act(`${e.title} → ${left[col].replace("_", " ")}`, () => api("POST", `/v1/items/${e.short_id}/move`, { state: left[col] })),
    }));
  }
  if (right[col]) {
    actions.append(el("button", {
      type: "button", title: "Move right", "aria-label": `Move ${e.title} right`, text: "›",
      onclick: () => act(`${e.title} → ${right[col]}`, () => api("POST", `/v1/items/${e.short_id}/move`, { state: right[col] })),
    }));
  }
  const li = el("li", { class: `item ${e.state}` },
    el("span", { class: "glyph", "aria-hidden": "true", text: glyphs[e.state] || "·" }),
    el("span", { class: "title", text: e.title }),
  );
  if (e.origin === "auto") li.append(el("span", { class: "badge", text: "auto" }));
  li.append(el("span", { class: "age", text: ago(e.last_activity) }), actions);
  li.title = `${e.state.replace("_", " ")} · ${e.short_id}`;
  return li;
}

function drawBoard(b) {
  const today = $("#today");
  today.replaceChildren(...(b.today || []).map((e) => el("li", { class: e.state },
    el("span", { class: "glyph", "aria-hidden": "true", text: glyphs[e.state] || "·" }), " ", e.title)));
  if (!today.children.length) today.append(el("li", { class: "quiet", text: "Nothing pinned or waiting on you." }));
  for (const col of ["todo", "doing", "done"]) {
    const section = document.querySelector(`.col[data-col="${col}"]`);
    const entries = b[col] || [];
    section.querySelector(".count").textContent = entries.length;
    section.querySelector("ul").replaceChildren(...entries.map((e) => card(e, col)));
  }
}

function drawNudge(reply) {
  const box = $("#nudge");
  const n = reply && reply.nudge;
  if (!n) { box.hidden = true; return; }
  const labels = { keep: "Keep", park: "Park", drop: "Drop", snooze: "Snooze a day", later: "Later", stop: "Stop" };
  const buttons = n.answers.map((a) => el("button", {
    type: "button", text: labels[a] || a,
    onclick: () => {
      const body = { answer: a };
      if (a === "drop") {
        const why = prompt(`Why drop ${n.item.title}?`);
        if (!why) return;
        body.reason = why;
      }
      if (a === "snooze") body.until = new Date(Date.now() + 86400000).toISOString();
      act("Answered", () => api("POST", `/v1/items/${n.item.short_id}/answer`, body));
    },
  }));
  box.replaceChildren(el("p", { text: n.question }), el("div", { class: "row" }, ...buttons));
  box.hidden = false;
}

// Items edited on two machines while they were apart: keep the later
// edit, take the one set aside, or merge them by hand.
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

// Repos on more than one machine, and whether their copies drifted apart.
function drawDrift(ws) {
  const box = $("#drift");
  if (!ws || !ws.length) { box.hidden = true; return; }
  $("#drift-list").replaceChildren(...ws.map((w) => el("li", { class: w.state },
    el("span", { class: "title", text: w.name }), " ",
    el("span", { text: w.summary }),
    el("div", { class: "copies", text: w.copies.map((c) => `${c.machine}: ${c.path}${c.unpushed ? ` (${c.unpushed} unpushed)` : ""}`).join(" · ") }))));
  box.hidden = false;
}

function drawLoose(les) {
  $("#loose-count").textContent = les.length || "";
  const ul = $("#loose");
  ul.replaceChildren(...les.slice(0, 8).map((le) => el("li", { title: [le.repo, le.branch, le.subject].filter(Boolean).join(" · ") },
    el("span", { class: "title", text: [le.repo.split("/").pop(), le.branch || le.subject].filter(Boolean).join(": ") }),
    el("span", { class: "age", text: ago(le.at) }))));
  if (!les.length) ul.append(el("li", { class: "quiet", text: "No loose ends." }));
}

// The repos discovery found, newest first. Hidden while discovery is off.
function drawRepos(rs) {
  const box = $("#repos-card");
  if (!rs || !rs.length) { box.hidden = true; return; }
  const sorted = [...rs].sort((a, b) => Date.parse(b.first_seen) - Date.parse(a.first_seen) || a.path.localeCompare(b.path));
  const shown = sorted.slice(0, 8);
  $("#repos-count").textContent = rs.length;
  $("#repos").replaceChildren(...shown.map((r) => el("li", { title: r.path },
    el("span", { class: "title", text: r.path.split("/").pop() }),
    el("span", { class: "age", text: r.baseline ? "first scan" : ago(r.first_seen) }))));
  const more = rs.length - shown.length;
  $("#repos-note").textContent = (more > 0 ? `and ${more} more. ` : "") + "Herd only reads these; it never changes a repo.";
  box.hidden = false;
}

// Send a plan to a tool. The browser has its own clipboard; the editor
// target needs a terminal, so it is left to the CLI and TUI.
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

function drawPlans(items, targets) {
  const plans = items
    .filter((it) => it.type === "task" && it.plan && it.column !== "done" && (!state.space || (it.spaces || []).includes(state.space)))
    .sort((a, b) => Date.parse(b.updated) - Date.parse(a.updated));
  const usable = targets.filter((t) => t !== "editor");
  $("#plans-count").textContent = plans.length || "";
  const ul = $("#plans");
  ul.replaceChildren(...plans.slice(0, 8).map((it) => {
    const li = el("li", {},
      el("span", { class: "title", text: it.title }),
      el("span", { class: "age", text: `by ${it.author || "you"}` }));
    if (usable.length) {
      const pick = el("select", { "aria-label": `Send ${it.title} to a tool` },
        el("option", { value: "", text: "Send to…" }), ...usable.map((t) => el("option", { value: t, text: t })));
      pick.addEventListener("change", () => {
        const target = pick.value;
        pick.value = "";
        if (target) sendPlan(it, target).catch((err) => toast(err.message));
      });
      li.append(pick);
    }
    return li;
  }));
  if (!plans.length) ul.append(el("li", { class: "quiet", text: "No plans yet." }));
}

// Token counts the short way, as the TUI and recap write them.
function tokens(n) {
  if (n >= 10_000_000) return `${Math.floor(n / 1_000_000)}M`;
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1).replace(/\.0$/, "")}M`;
  if (n >= 1_000) return `${Math.floor(n / 1_000)}k`;
  return String(n);
}

// drawChurn fills the tracking strip, or hides it while the module is off.
// Context, not a score: no targets and no streaks.
function drawChurn(w) {
  const card = $("#churn");
  card.hidden = !w;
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
    el("span", { class: "age", text: [t.added || t.removed ? `+${t.added} −${t.removed}` : "", t.tokens ? `${tokens(t.tokens)} tokens` : ""].filter(Boolean).join(" · ") }))));
}

// drawGraph shows each open plan once, grouped by repo, with who made it,
// who else worked on it, and its notes beside it.
function drawGraph(g, targets) {
  const usable = targets.filter((t) => t !== "editor");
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
      const node = el("li", { class: `node ${n.state}`, id: `node-${n.id}` },
        el("div", { class: "line" },
          el("span", { class: "glyph", "aria-hidden": "true", text: glyphs[n.state] || "·" }),
          el("span", { class: "title", text: n.title })),
        el("div", { class: "who" },
          el("span", { class: `by ${n.created_by === "you" ? "person" : "tool"}`, text: `Created by ${n.created_by}` }),
          n.worked_on && n.worked_on.length ? el("span", { text: ` · also ${n.worked_on.join(", ")}` }) : ""),
        folded ? el("div", { class: "age", text: folded }) : "");
      if (n.plan && usable.length) {
        const pick = el("select", { "aria-label": `Send ${n.title} to a tool` },
          el("option", { value: "", text: "Send to…" }), ...usable.map((t) => el("option", { value: t, text: t })));
        pick.addEventListener("change", () => {
          const target = pick.value;
          pick.value = "";
          if (target) sendPlan(n, target).catch((err) => toast(err.message));
        });
        node.append(pick);
      }
      return node;
    });
    const side = ids.flatMap((id) => (notes.get(id) || []).map((nt) => el("li", { title: `on ${plans.get(id).title}` },
      el("span", { class: "title", text: nt.title }), el("span", { class: "age", text: nt.by }))));
    return el("section", { class: "graph-row" },
      el("h3", { class: "repo", title: r.path || "", text: r.name }),
      el("ul", { class: "nodes" }, ...nodes),
      el("ul", { class: "notes" }, ...(side.length ? side : [el("li", { class: "quiet", text: "No notes." })])));
  }));
  if (!g.repos.length) rows.append(el("p", { class: "quiet", text: "No open plans here." }));
}

function showView(view) {
  state.view = view;
  localStorage.setItem("herd.view", view);
  const graph = view === "graph";
  $("#graph").hidden = !graph;
  $(".layout").hidden = graph;
  $(".today").hidden = graph;
  $(".tabs").hidden = graph;
  $("#view").setAttribute("aria-pressed", String(graph));
  $("#view").textContent = graph ? "Board" : "Graph";
}

function drawSpaces(items) {
  const names = new Set();
  for (const it of items) for (const s of it.spaces || []) names.add(s);
  const select = $("#space");
  const keep = state.space;
  select.replaceChildren(el("option", { value: "", text: "All" }), ...[...names].sort().map((s) => el("option", { value: s, text: s })));
  select.value = keep;
}

let loading = null;
async function load() {
  if (loading) return loading;
  const q = `?space=${encodeURIComponent(state.space)}`;
  loading = Promise.all([
    api("GET", `/v1/board${q}`).then(drawBoard),
    api("GET", `/v1/nudge${q}`).then(drawNudge),
    api("GET", "/v1/loose-ends").then((les) => drawLoose(les || [])),
    api("GET", "/v1/churn").then(drawChurn, () => drawChurn(null)),
    api("GET", "/v1/conflicts").then(drawConflicts, () => drawConflicts(null)),
    api("GET", "/v1/drift").then(drawDrift, () => drawDrift(null)),
    api("GET", "/v1/repos").then(drawRepos, () => drawRepos(null)),
    Promise.all([api("GET", "/v1/items"), api("GET", "/v1/handoff-targets")]).then(([items, targets]) => {
      drawSpaces(items || []);
      drawPlans(items || [], targets || []);
      if (state.view !== "graph") return null;
      const gq = `${q}&by=${encodeURIComponent(state.by)}`;
      return api("GET", `/v1/graph${gq}`).then((g) => drawGraph(g, targets || []));
    }),
  ]).catch((err) => toast(err.message)).finally(() => { loading = null; });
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
  es.onopen = () => $("#live").classList.add("on");
  es.onerror = () => $("#live").classList.remove("on");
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
  for (const b of document.querySelectorAll(".tabs button")) {
    if (b.dataset.col === col) b.setAttribute("aria-current", "true");
    else b.removeAttribute("aria-current");
  }
}

$("#add").addEventListener("submit", (e) => {
  e.preventDefault();
  const input = $("#add-title");
  const title = input.value.trim();
  if (!title) return;
  const spaces = state.space ? [state.space] : undefined;
  act(`Added ${title}`, () => api("POST", "/v1/items", { title, spaces })).then(() => { input.value = ""; });
});
$("#space").addEventListener("change", (e) => {
  state.space = e.target.value;
  localStorage.setItem("herd.space", state.space);
  load();
});
for (const b of document.querySelectorAll(".tabs button")) b.addEventListener("click", () => showCol(b.dataset.col));
$("#view").addEventListener("click", () => { showView(state.view === "graph" ? "board" : "graph"); load(); });
$("#graph-by").addEventListener("change", (e) => {
  state.by = e.target.value;
  localStorage.setItem("herd.by", state.by);
  load();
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
$("#graph-by").value = state.by;
load();
follow();
