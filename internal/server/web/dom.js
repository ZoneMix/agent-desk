// DOM helpers. Strings always become text nodes; nothing is parsed as HTML.
import { AGY_MARK, GROK_MARK } from './marks.js';

export function h(tag, props = {}, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(props ?? {})) {
    if (v === null || v === undefined || v === false) continue;
    if (k === 'class') el.className = v;
    else if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else el.setAttribute(k, v === true ? '' : String(v));
  }
  for (const c of children.flat(Infinity)) {
    if (c === null || c === undefined || c === false) continue;
    el.append(c instanceof Node ? c : String(c));
  }
  return el;
}

const NS = 'http://www.w3.org/2000/svg';
// Static path data only.
const PATHS = {
  sidebar: ['M3 5h18v14H3z', 'M9 5v14'],
  sort: ['M7 4v16', 'M3 8l4-4 4 4', 'M17 20V4', 'M13 16l4 4 4-4'],
  compose: ['M4 20h4L19 9l-4-4L4 16z', 'M13 7l4 4'],
  plus: ['M12 5v14', 'M5 12h14'],
  up: ['M12 19V5', 'M6 11l6-6 6 6'],
  stop: ['M7 7h10v10H7z'],
  chev: ['M6 9l6 6 6-6'],
  close: ['M6 6l12 12', 'M18 6L6 18'],
  more: ['M5 12h.01', 'M12 12h.01', 'M19 12h.01'],
  archive: ['M3 5h18v4H3z', 'M5 9v10h14V9', 'M10 13h4'],
  copy: ['M9 9h11v11H9z', 'M5 15H4V4h11v1'],
  terminal: ['M4 17l6-5-6-5', 'M12 19h8'],
  check: ['M5 12l5 5 9-10'],
  desktop: ['M3 4h18v12H3z', 'M8 20h8', 'M12 16v4'],
  shield: ['M12 3l8 3v6c0 5-4 8-8 9-4-1-8-4-8-9V6z'],
  back: ['M15 5l-7 7 7 7'],
  panel: ['M3 5h18v14H3z', 'M15 5v14'],
  folder: ['M3 7V5h6l2 2h10v12H3z', 'M3 9h18'],
  play: ['M8 5l11 7-11 7z'],
  resolve: ['M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z', 'M8 12l3 3 5-6'],
  graph: ['M12 3v5', 'M6 16v-3h12v3', 'M12 8v5', 'M9 3h6v5H9z', 'M3 16h6v5H3z', 'M15 16h6v5h-6z'],
  fit: ['M4 9V4h5', 'M20 9V4h-5', 'M4 15v5h5', 'M20 15v5h-5'],
  list: ['M8 6h13', 'M8 12h13', 'M8 18h13', 'M3 6h.01', 'M3 12h.01', 'M3 18h.01'],
  todo: ['M10 6h11', 'M10 12h11', 'M10 18h11', 'M3 6l1.5 1.5L7 5', 'M3 12l1.5 1.5L7 11', 'M3.5 18h3'],
  minus: ['M5 12h14'],
  helpers: ['M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7z', 'M2.5 20c.6-3.4 3.2-5.5 6.5-5.5s5.9 2.1 6.5 5.5', 'M16 4.3a3.5 3.5 0 0 1 0 6.4', 'M18.5 14.8c1.7.8 2.8 2.6 3 5.2'],
  maximize: ['M15 3h6v6', 'M9 21H3v-6', 'M21 3l-7 7', 'M3 21l7-7'],
  minimize: ['M4 14h6v6', 'M20 10h-6V4', 'M14 10l7-7', 'M3 21l7-7'],
  search: ['M11 18a7 7 0 1 0 0-14 7 7 0 0 0 0 14z', 'M20 20l-4.2-4.2'],
  eye: ['M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7S2 12 2 12z', 'M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z'],
  'eye-off': ['M2 12s3.6-7 10-7c1.6 0 3 .4 4.2 1M22 12s-3.6 7-10 7c-1.6 0-3-.4-4.2-1', 'M9.9 9.9a3 3 0 0 0 4.2 4.2', 'M4 4l16 16'],
  globe: ['M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z', 'M3 12h18', 'M12 3c2.4 2.6 3.6 5.6 3.6 9s-1.2 6.4-3.6 9c-2.4-2.6-3.6-5.6-3.6-9S9.6 5.6 12 3z'],
  pick: ['M5 3l13 6.5-5.6 1.9L10.5 17z', 'M12.5 11.5L19 18'],
  rows: ['M3 5h18v14H3z', 'M3 12h18'],
  cols: ['M3 5h18v14H3z', 'M12 5v14'],
  tasks: ['M3 12h4l3-7 4 14 3-7h4'],
  single: ['M3 5h18v14H3z'],
  power: ['M12 3v8', 'M6.6 6.6a7.5 7.5 0 1 0 10.8 0'],
  memory: ['M6 3h12v18H6z', 'M9 3v18', 'M12 8h3', 'M12 12h3'],
  trash: ['M4 7h16', 'M9 7V4h6v3', 'M6 7l1 13h10l1-13', 'M10 11v5', 'M14 11v5'],
  diff: ['M5 3h10l4 4v14H5z', 'M15 3v4h4', 'M12 10v4', 'M10 12h4', 'M10 17h4'],
  refresh: ['M20 12a8 8 0 1 1-1.6-4.8', 'M18.4 3.2v4h-4'],
  gear: ['M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6z', 'M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z'],
};

// An SVG element with attributes (static values or numbers only).
export function svgEl(tag, attrs = {}) {
  const el = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, String(v));
  return el;
}

export function icon(name, cls = 'icon') {
  const svg = document.createElementNS(NS, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('class', cls);
  svg.setAttribute('aria-hidden', 'true');
  for (const d of PATHS[name] ?? []) {
    const p = document.createElementNS(NS, 'path');
    p.setAttribute('d', d);
    svg.append(p);
  }
  return svg;
}

// Claude's mark and Grok's mark, drawn simply.
export function agentMark(agent) {
  if (agent === 'grok') {
    const svg = svgEl('svg', { viewBox: '0 0 24 24', class: 'mark-svg', 'aria-hidden': 'true', focusable: 'false' });
    svg.append(svgEl('path', { d: GROK_MARK, 'fill-rule': 'evenodd' }));
    return h('span', { class: 'mark grok', 'aria-label': 'Grok' }, svg);
  }
  if (agent === 'agy') {
    const svg = svgEl('svg', { viewBox: '0 0 24 24', class: 'mark-svg', 'aria-hidden': 'true', focusable: 'false' });
    svg.append(svgEl('path', { d: AGY_MARK }));
    return h('span', { class: 'mark agy', 'aria-label': 'Antigravity' }, svg);
  }
  if (agent === 'desktop') return h('span', { class: 'mark desk', 'aria-label': 'Claude Desktop' }, icon('desktop', 'icon tiny'));
  return h('span', { class: 'mark claude', 'aria-label': 'Claude Code' }, '✳');
}

export function ago(iso) {
  const t = Date.parse(iso ?? '');
  if (Number.isNaN(t)) return '';
  const s = Math.max(0, (Date.now() - t) / 1000);
  if (s < 60) return 'now';
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  if (s < 86400) return `${Math.floor(s / 3600)}h`;
  return `${Math.floor(s / 86400)}d`;
}

export function clock(iso) {
  const t = new Date(iso ?? '');
  return Number.isNaN(t.getTime()) ? '' : t.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
}

// One line of at most n characters, ending in an ellipsis when cut.
export function clip(s, n) {
  const t = (s ?? '').replace(/\s+/g, ' ').trim();
  return t.length > n ? `${t.slice(0, n - 1)}…` : t;
}

// Only errors show as toasts; everything else shows where it happened (a
// queued chip, a new row, a changed title). An error an agent is looking into
// says so.
const TOAST_MS = 7000;
const LOOKING = 'Agent Desk is looking into it';
const investigating = new Map(); // error text -> when an agent took it on

const lookingNote = () => h('div', { class: 'toast-note' }, LOOKING);

export function toast(text, kind = 'info') {
  if (kind !== 'error') return;
  const el = h('div', { class: 'toast error', 'data-msg': text }, h('div', {}, text));
  if (Date.now() - (investigating.get(text) ?? 0) < TOAST_MS) el.append(lookingNote());
  document.getElementById('toasts').append(el);
  setTimeout(() => {
    el.classList.add('leaving');
    const anims = el.getAnimations?.() ?? [];
    if (!anims.length) { el.remove(); return; }
    Promise.all(anims.map((a) => a.finished)).then(() => el.remove(), () => el.remove());
  }, TOAST_MS);
}

export function markInvestigating(text) {
  investigating.set(text, Date.now());
  for (const el of document.querySelectorAll('.toast.error')) {
    if (el.dataset.msg === text && !el.querySelector('.toast-note')) el.append(lookingNote());
  }
}

export async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
    toast('Copied.');
  } catch {
    toast('Copy is not available here.', 'error');
  }
}
