// Fixes the engine's repair agent prepared for errors it was told about: a
// badge on the settings gear when one waits for you, and a pop-over with
// each fix's report, files and diff, to apply, dismiss or undo it. Hidden
// while the engine has no /api/fixes (404).
import { get, post } from './api.js';
import { h, toast } from './dom.js';
import { markdown } from './markdown.js';
import { place, track } from './menus.js';

const POLL_MS = 60 * 1000;
const WAITING = new Set(['ready', 'manual']); // these light the badge
const SHOWN = new Set(['ready', 'manual', 'investigating', 'applying', 'applied', 'rolling_back', 'stale']);
const RESTART = 'Applying. Agent Desk will restart and reconnect.';
const UNDOING = 'Undoing. Agent Desk will restart and reconnect.';
const STATUS = {
  investigating: 'Looking into it', applying: 'Applying', rolling_back: 'Undoing',
  applied: 'Applied', stale: 'Out of date: the code changed since', manual: 'Review and apply by hand',
};

let state = { enabled: null, fixes: [] }; // enabled stays null without the engine's support
let onChange = () => {};

export const doctorEnabled = () => state.enabled;

export async function setDoctor(enabled) {
  try {
    await post('/api/doctor', { enabled });
  } catch (err) {
    toast(err.message, 'error');
  }
  await refresh();
}

let timer = null;
async function refresh() {
  clearTimeout(timer);
  try {
    const out = await get('/api/fixes');
    state = { enabled: Boolean(out.enabled), fixes: out.fixes ?? [] };
  } catch (err) {
    if (err.status === 404) { state = { enabled: null, fixes: [] }; onChange(); return; } // not here: stop asking
  }
  onChange();
  timer = setTimeout(refresh, POLL_MS);
}

// A unified diff, styled like the tool diffs in chats.
function diffView(patch) {
  const lines = String(patch ?? '').split('\n');
  const kind = (l) => (l.startsWith('+++') || l.startsWith('---') || l.startsWith('@@') ? 'ctx hunk'
    : l.startsWith('+') ? 'add' : l.startsWith('-') ? 'del' : 'ctx');
  return h('pre', { class: 'diff fix-diff' }, lines.map((l) => h('div', { class: kind(l) }, l || ' ')));
}

function rowFor(f) {
  const row = h('div', { class: 'fix-row' });
  const changes = h('div', { class: 'fix-changes', hidden: true });
  const act = async (path, note) => {
    row.replaceChildren(h('p', { class: 'fix-note' }, note));
    try { await post(path, { id: f.id }); } catch (err) { toast(err.message, 'error'); }
    refresh();
  };
  const showChanges = async (btn) => {
    if (!changes.hidden) { changes.hidden = true; btn.textContent = 'Show changes'; return; }
    btn.textContent = 'Hide changes';
    changes.hidden = false;
    changes.replaceChildren(h('p', { class: 'fix-note' }, 'Loading the changes'));
    try {
      changes.replaceChildren(diffView((await get('/api/fixes/patch', { id: f.id })).patch));
    } catch (err) {
      changes.replaceChildren(h('p', { class: 'fix-note' }, err.message));
    }
  };
  const btn = (label, onclick, cls = '') => h('button', { type: 'button', class: `btn small ${cls}`, onclick: (e) => onclick(e.currentTarget) }, label);
  const actions = [];
  if (f.status === 'ready') actions.push(btn('Apply', () => act('/api/fixes/apply', RESTART), 'primary'));
  if (f.status === 'applied') actions.push(btn('Undo', () => act('/api/fixes/rollback', UNDOING)));
  if (['ready', 'manual', 'applied'].includes(f.status)) actions.push(btn('Show changes', showChanges));
  if (['ready', 'manual', 'stale'].includes(f.status)) actions.push(btn('Dismiss', () => act('/api/fixes/dismiss', 'Dismissed.')));
  row.append(...[
    h('div', { class: 'fix-top' }, h('span', { class: 'fix-title' }, f.title || 'A fix'), STATUS[f.status] ? h('span', { class: `fix-status s-${f.status}` }, STATUS[f.status]) : null),
    f.summary ? h('div', { class: 'prose fix-summary' }, markdown(f.summary)) : null,
    f.files?.length ? h('p', { class: 'fix-files' }, f.files.join('  ')) : null,
    actions.length ? h('div', { class: 'fix-actions' }, actions) : null,
    changes,
  ].filter(Boolean));
  return row;
}

function open(anchor) {
  const shown = state.fixes.filter((f) => SHOWN.has(f.status));
  const pop = h('div', { class: 'popover fixes-pop', role: 'dialog', 'aria-label': 'Fixes', tabindex: '-1' },
    h('div', { class: 'menu-title' }, 'Fixes'),
    h('div', { class: 'fix-list' }, shown.length ? shown.map(rowFor) : h('p', { class: 'fix-note' }, 'Nothing waiting right now.')));
  track(pop);
  place(pop, anchor, { above: true });
  pop.focus();
}

export function initFixes(gear) {
  const badge = h('button', { type: 'button', class: 'fix-badge', hidden: true, title: 'A fix is waiting for you', 'aria-label': 'Fixes waiting', onclick: () => open(badge) });
  gear.after(badge);
  onChange = () => { badge.hidden = !state.fixes.some((f) => WAITING.has(f.status)); };
  refresh();
}
