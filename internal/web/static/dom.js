// A very small view layer: h() describes elements, patch() makes the DOM
// match by reusing nodes, matched by key where given and by position
// otherwise. Reusing nodes is the point: focus, selection, scroll and
// half-typed input survive a redraw from the live feed.
//
// Props: "key" (matching), "ref" (called with the element after each
// patch), "on<event>" handlers, "class" (string, array or {name: bool}),
// "style" ({prop: value}, set through the CSSOM so the page's CSP holds),
// "value"/"checked" (set as properties, only when they differ, so a caret
// never jumps), and anything else as an attribute (false/null removes).

const handlersKey = Symbol("handlers");
const propsKey = Symbol("props");

/** h describes an element. Children may be nested arrays, strings or null. */
export function h(tag, props, ...children) {
  return { tag, props: props || {}, key: props && props.key != null ? String(props.key) : null, children: flat(children) };
}

function flat(list, out = []) {
  for (const c of list) {
    if (c === null || c === undefined || c === false || c === true) continue;
    if (Array.isArray(c)) flat(c, out);
    else out.push(c);
  }
  return out;
}

function className(v) {
  if (!v) return "";
  if (typeof v === "string") return v;
  if (Array.isArray(v)) return v.filter(Boolean).join(" ");
  return Object.keys(v).filter((k) => v[k]).join(" ");
}

function trampoline(ev) {
  const fn = this[handlersKey] && this[handlersKey][ev.type];
  if (fn) fn(ev);
}

// live are the elements whose "value" is the user's current input; an
// option's value is just its attribute.
const live = new Set(["INPUT", "TEXTAREA", "SELECT"]);

function setProp(el, k, v, old) {
  if (k === "key" || k === "ref") return;
  if (k.startsWith("on")) {
    const type = k.slice(2).toLowerCase();
    const hs = el[handlersKey] || (el[handlersKey] = {});
    if (!hs[type] && v) el.addEventListener(type, trampoline);
    hs[type] = v || null;
    return;
  }
  if (k === "class") {
    const c = className(v);
    if (el.getAttribute("class") !== c) {
      if (c) el.setAttribute("class", c);
      else el.removeAttribute("class");
    }
    return;
  }
  if (k === "style") {
    const prev = old || {};
    const next = v || {};
    for (const p of Object.keys(prev)) if (!(p in next)) el.style.removeProperty(p);
    for (const [p, val] of Object.entries(next)) if (prev[p] !== val) el.style.setProperty(p, String(val));
    return;
  }
  if (k === "value" && live.has(el.tagName)) {
    const s = v == null ? "" : String(v);
    if (el.value !== s) el.value = s;
    return;
  }
  if (k === "checked" || k === "selected" || k === "indeterminate") {
    if (el[k] !== Boolean(v)) el[k] = Boolean(v);
    return;
  }
  if (v === null || v === undefined || v === false) el.removeAttribute(k);
  else {
    const s = v === true ? "" : String(v);
    if (el.getAttribute(k) !== s) el.setAttribute(k, s);
  }
}

function create(v) {
  if (typeof v !== "object") return document.createTextNode(String(v));
  const el = document.createElement(v.tag);
  update(el, v);
  return el;
}

function update(el, v) {
  const old = el[propsKey] || {};
  for (const k of Object.keys(old)) if (!(k in v.props)) setProp(el, k, null, old[k]);
  // A select's value can only be set once its options exist.
  const isSelect = el.tagName === "SELECT";
  for (const [k, val] of Object.entries(v.props)) {
    if (isSelect && k === "value") continue;
    if (old[k] !== val || k === "value" || k === "checked") setProp(el, k, val, old[k]);
  }
  el[propsKey] = v.props;
  el.__key = v.key;
  patchChildren(el, v.children);
  if (isSelect && "value" in v.props) setProp(el, "value", v.props.value);
  if (typeof v.props.ref === "function") v.props.ref(el);
  return el;
}

function same(node, v) {
  if (typeof v !== "object") return node.nodeType === 3;
  return node.nodeType === 1 && node.tagName === v.tag.toUpperCase() && (node.__key ?? null) === v.key;
}

function patchChildren(parent, vs) {
  const old = [...parent.childNodes];
  const keyed = new Map();
  const loose = [];
  for (const n of old) {
    if (n.__key != null) keyed.set(n.__key, n);
    else loose.push(n);
  }
  let li = 0;
  const next = vs.map((v) => {
    let n = null;
    if (typeof v === "object" && v.key != null) {
      n = keyed.get(v.key) || null;
      if (n) keyed.delete(v.key);
      if (n && !same(n, v)) n = null;
    } else if (li < loose.length && same(loose[li], v)) {
      n = loose[li++];
    }
    if (!n) return create(v);
    if (typeof v !== "object") {
      const s = String(v);
      if (n.nodeValue !== s) n.nodeValue = s;
      return n;
    }
    return update(n, v);
  });
  let ref = parent.firstChild;
  for (const n of next) {
    if (n === ref) ref = ref.nextSibling;
    else parent.insertBefore(n, ref);
  }
  while (ref) {
    const after = ref.nextSibling;
    parent.removeChild(ref);
    ref = after;
  }
}

/** patch makes parent's children match the description vs. */
export function patch(parent, vs) {
  patchChildren(parent, flat(Array.isArray(vs) ? vs : [vs]));
}
