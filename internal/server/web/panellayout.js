// What a chat's side panel shows: one view, or several stacked ('rows') or
// side by side ('cols'), each with its share of the room. The kinds are
// Rex (the agent's own live Rex pane), Terminal (as many as MAX_TERMINALS,
// each its own shell), Diff (live git changes), Browser (the Mac app only,
// one per chat), Helpers and Tasks (Claude only) and Requests (requests.js,
// any agent). ACP chats omit Rex and Terminal. One view can be shown alone
// (solo) while the others are remembered. Also the geometry the Browser
// view sends to the Mac app. No page access here, so webtest/ checks it
// directly.
//
// A layout: { dir, views: [id], sizes: [share], solo: id or null }. A
// view's id is its kind, or terminal-N for the Nth terminal; sizes add up
// to 1, one per view.

export const VIEW_ORDER = ['rex', 'terminal', 'diff', 'browser', 'helpers', 'tasks', 'requests'];
export const RATIO = { min: 0.2, max: 0.8, base: 0.5 }; // the old top half's share, read when migrating
export const MAX_VIEWS = 4;
export const MAX_TERMINALS = 4;
export const MIN_SHARE = 0.1; // no view is dragged smaller than this
const TERMINAL_ID = /^terminal(?:-([2-9]))?$/;
const NONE = { dir: 'rows', views: [], sizes: [], solo: null };

export const kindOf = (id) => (TERMINAL_ID.test(id ?? '') ? 'terminal' : id);
export const isTerminal = (id) => kindOf(id) === 'terminal';
const validId = (id) => typeof id === 'string' && (TERMINAL_ID.test(id) || VIEW_ORDER.includes(id));

// The engine's id for a terminal view's shell: none for the first.
export const shellIdOf = (id) => TERMINAL_ID.exec(id ?? '')?.[1] ?? '';

// Which terminal it is, from 1.
export const terminalNumber = (id) => Number(shellIdOf(id) || 1);

// The views chat c has; browser is whether the Mac app's browser exists.
export function viewsFor(c, browser) {
  if (!c?.key) return [];
  const agent = c.kind === 'agent';
  const acp = agent && c.transport === 'acp';
  const claude = agent && c.agent === 'claude';
  const has = {
    rex: agent && !acp,
    terminal: agent && !acp,
    diff: agent,
    browser: Boolean(browser),
    helpers: claude,
    tasks: claude,
    requests: agent,
  };
  return VIEW_ORDER.filter((v) => has[v]);
}

// n shares that add up to 1: the given ones scaled, or equal ones when
// they are missing or unusable.
export function normalize(sizes, n) {
  if (n <= 0) return [];
  const ok = Array.isArray(sizes) && sizes.length === n && sizes.every((s) => Number.isFinite(s) && s > 0);
  if (!ok) return Array(n).fill(1 / n);
  const total = sizes.reduce((a, b) => a + b, 0);
  return sizes.map((s) => s / total);
}

// The layout to draw: the saved one, checked against the kinds the chat has
// now. With none saved, or none left, the chat's first kind on its own.
export function resolve(saved, have) {
  if (!have.length) return NONE;
  const dir = saved?.dir === 'cols' ? 'cols' : 'rows';
  const views = [];
  const sizes = [];
  (Array.isArray(saved?.views) ? saved.views : []).forEach((id, i) => {
    if (!validId(id) || !have.includes(kindOf(id)) || views.includes(id) || views.length >= MAX_VIEWS) return;
    views.push(id);
    sizes.push(saved.sizes?.[i]);
  });
  if (!views.length) return { dir, views: [have[0]], sizes: [1], solo: null };
  const solo = views.length > 1 && views.includes(saved?.solo) ? saved.solo : null;
  return { dir, views, sizes: normalize(sizes, views.length), solo };
}

// The views on screen: the solo one, or all of them.
export const shown = (layout) => (layout.solo ? [layout.solo] : layout.views);
export const shows = (layout, id) => shown(layout).includes(id);
export const showsKind = (layout, kind) => shown(layout).some((id) => kindOf(id) === kind);
export const isSplit = (layout) => shown(layout).length > 1;

// The first terminal id the layout doesn't use, or null at MAX_TERMINALS.
export function nextTerminal(layout) {
  for (let n = 1; n <= MAX_TERMINALS; n++) {
    const id = n === 1 ? 'terminal' : `terminal-${n}`;
    if (!layout.views.includes(id)) return id;
  }
  return null;
}

// The kinds that can be added now: another terminal while there is room
// for one, each other kind the chat has and doesn't show yet.
export function addable(layout, have) {
  if (layout.views.length >= MAX_VIEWS) return [];
  return have.filter((k) => (k === 'terminal' ? Boolean(nextTerminal(layout)) : !layout.views.includes(k)));
}

// Add a view of kind at the end, taking an equal share; everything shows.
export function addView(layout, kind, have) {
  if (!addable(layout, have).includes(kind)) return { ...layout, solo: null };
  const id = kind === 'terminal' ? nextTerminal(layout) : kind;
  const n = layout.views.length;
  const sizes = [...normalize(layout.sizes, n).map((s) => (s * n) / (n + 1)), 1 / (n + 1)];
  return { ...layout, views: [...layout.views, id], sizes, solo: null };
}

// Take view id away; the others keep their shares between them. Null when
// it was the only one.
export function removeView(layout, id) {
  const i = layout.views.indexOf(id);
  if (i < 0) return layout;
  const views = layout.views.filter((v) => v !== id);
  if (!views.length) return null;
  const sizes = normalize(normalize(layout.sizes, layout.views.length).filter((_, j) => j !== i), views.length);
  const solo = layout.solo && layout.solo !== id && views.length > 1 ? layout.solo : null;
  return { ...layout, views, sizes, solo };
}

// Show view id alone; the others are remembered.
export function soloView(layout, id) {
  return layout.views.length > 1 && layout.views.includes(id) ? { ...layout, solo: id } : layout;
}

// Split from one view: the remembered views come back if there are any,
// else Browser goes above a terminal, else the next kind goes below.
export function splitLayout(layout, have) {
  if (layout.solo) return { ...layout, solo: null };
  if (layout.views.length !== 1) return layout;
  const [only] = layout.views;
  if (isTerminal(only) && have.includes('browser')) {
    return { ...layout, views: ['browser', only], sizes: [RATIO.base, 1 - RATIO.base], solo: null };
  }
  const next = addable(layout, have).find((k) => k !== kindOf(only));
  return next ? addView(layout, next, have) : layout;
}

// Back to one view: the first stays, the others are remembered.
export const singleLayout = (layout) => (layout.views.length > 1 ? { ...layout, solo: layout.views[0] } : layout);

// View id shows kind instead. A kind shown elsewhere (only one of each,
// except terminals) swaps places with it. Showing one view, Terminal brings
// back a remembered terminal if there is one; otherwise it is a new one.
export function pickKind(layout, id, kind) {
  if (!layout.views.includes(id) || kindOf(id) === kind) return layout;
  let target = kind;
  if (kind === 'terminal') {
    const kept = layout.solo ? layout.views.find((v) => isTerminal(v) && v !== id) : null;
    target = kept ?? nextTerminal(layout);
    if (!target) return layout;
  }
  const j = layout.views.indexOf(target);
  const i = layout.views.indexOf(id);
  const views = [...layout.views];
  views[i] = target;
  if (j >= 0) views[j] = id;
  return { ...layout, views, solo: layout.solo === id ? target : layout.solo };
}

// The layout once view id goes away (its terminal was closed, or it was
// closed with its x): the others keep its room. A lone view gives way to
// Helpers if the chat has them, else to its next kind. Null when nothing is
// left to show.
export function withoutView(layout, id, have) {
  if (!layout.views.includes(id)) return layout;
  const rest = removeView(layout, id);
  if (rest) return rest;
  const kind = kindOf(id);
  const next = have.includes('helpers') && kind !== 'helpers' ? 'helpers' : have.find((k) => k !== kind);
  return next ? { ...layout, views: [next], sizes: [1], solo: null } : null;
}

// The shares after the divider after view i is dragged to at (0 to 1, the
// fraction of the room before it). Both views beside it keep MIN_SHARE.
export function dragSizes(sizes, i, at) {
  if (i < 0 || i >= sizes.length - 1 || !Number.isFinite(at)) return sizes;
  const before = sizes.slice(0, i).reduce((a, b) => a + b, 0);
  const pair = sizes[i] + sizes[i + 1];
  if (pair < 2 * MIN_SHARE) return sizes;
  const a = Math.min(pair - MIN_SHARE, Math.max(MIN_SHARE, at - before));
  return sizes.map((s, j) => (j === i ? a : j === i + 1 ? pair - a : s));
}

export function clampRatio(r) {
  const n = Number(r);
  return Number.isFinite(n) ? Math.min(RATIO.max, Math.max(RATIO.min, n)) : RATIO.base;
}

// map with key set to value, most recent last, at most limit keys.
export function remember(map, key, value, limit) {
  const { [key]: _old, ...rest } = map ?? {};
  const keys = Object.keys(rest);
  const kept = keys.slice(Math.max(0, keys.length - (limit - 1)));
  return { ...Object.fromEntries(kept.map((k) => [k, rest[k]])), [key]: value };
}

// One saved chat from before several views: { top, bottom, split } (or
// just a tab name, from before the split), shown open when the panel was.
function migrateEntry(old, ratio, open) {
  const entry = typeof old === 'string' ? { top: old } : old ?? {};
  if (Array.isArray(entry.views)) return { ...entry, open: entry.open ?? open };
  const views = [...new Set([entry.top, entry.bottom].filter(validId))];
  const sizes = views.length === 2 ? [ratio, 1 - ratio] : [1];
  const solo = views.length === 2 && !entry.split ? views[0] : null;
  return { dir: 'rows', views, sizes, solo, open };
}

// The saved panel (agentdesk.chatpanel) in today's shape: { v: 2, width,
// layouts }, each chat's layout with whether its panel is open. Before, one
// open flag covered every chat: chats that had a layout keep it.
export function migrate(saved) {
  const s = saved && typeof saved === 'object' ? saved : {};
  if (s.v === 2) return { v: 2, width: s.width, layouts: s.layouts ?? {} };
  const ratio = clampRatio(s.ratio);
  const open = Boolean(s.open);
  const old = { ...(s.tabs ?? {}), ...(s.layouts ?? {}) };
  const layouts = Object.fromEntries(Object.entries(old).map(([k, e]) => [k, migrateEntry(e, ratio, open)]));
  return { v: 2, width: s.width, layouts };
}

// Whether two rectangles ({ left, top, right, bottom }) share any area.
export function overlaps(a, b) {
  if (!a || !b || a.right <= a.left || a.bottom <= a.top) return false;
  return a.left < b.right && a.right > b.left && a.top < b.bottom && a.bottom > b.top;
}

const round = (n) => Math.round(n * 100) / 100;

// The message that places chat key's browser over rect (viewport pixels),
// its address bar the top bar pixels of it, or hides every browser when
// there is no key or no visible rect.
export function slotMessage(key, rect, bar = 0) {
  const ok = key && rect && [rect.left, rect.top, rect.width, rect.height].every(Number.isFinite) && rect.width > 0 && rect.height > 0;
  if (!ok) return { key: '' };
  const b = Number.isFinite(bar) ? Math.min(rect.height, Math.max(0, bar)) : 0;
  return { key, x: round(rect.left), y: round(rect.top), width: round(rect.width), height: round(rect.height), bar: round(b) };
}
