// Live git diff view for a chat's working directory or a project folder.
// Polls /api/diff while visible and focused, preserves open/closed file
// state across refreshes, and skips DOM replacement when nothing changed.
import { get } from './api.js';
import { h, icon } from './dom.js';

const POLL_MS = 3000;
const AUTO_OPEN_MAX = 6;

const muted = (text) => h('p', { class: 'panel-empty' }, text);

function statusInfo(status) {
  const raw = String(status ?? '').trim();
  const up = raw.toUpperCase();
  if (!up || up.startsWith('M') || up === 'MODIFIED') return { label: 'Modified', cls: 'mod' };
  if (up === '?' || up === '??' || up === 'U' || up === 'UNTRACKED') return { label: 'Untracked', cls: 'new' };
  if (up.startsWith('R') || up === 'RENAMED') return { label: 'Renamed', cls: 'ren' };
  if (up.startsWith('A') || up === 'ADDED') return { label: 'Added', cls: 'add' };
  if (up.startsWith('D') || up === 'DELETED') return { label: 'Deleted', cls: 'del' };
  if (up.startsWith('C') || up === 'COPIED') return { label: 'Copied', cls: 'add' };
  return { label: raw, cls: 'mod' };
}

function lineText(line) {
  const text = line?.text ?? '';
  if (line?.op === 'add') return text.startsWith('+') ? text : `+${text}`;
  if (line?.op === 'del') return text.startsWith('-') ? text : `-${text}`;
  if (line?.op === 'hunk') return text.startsWith('@@') ? text : `@@ ${text}`;
  if (line?.op === 'ctx') return text.startsWith(' ') ? text : ` ${text}`;
  return text;
}

function lineNode(line) {
  const op = ['add', 'del', 'hunk', 'ctx'].includes(line?.op) ? line.op : 'ctx';
  return h('div', { class: `dv-line ${op}` }, lineText(line));
}

function summaryBar(data, fileCount) {
  const add = data.totalAdd ?? 0;
  const del = data.totalDel ?? 0;
  const branch = data.branch || 'HEAD';
  const count = `${fileCount} file${fileCount === 1 ? '' : 's'}`;
  return h('div', { class: 'dv-bar' },
    h('span', { class: 'dv-branch', title: data.repoRoot ? `${branch} (${data.repoRoot})` : branch }, branch),
    data.isWorktree ? h('span', { class: 'tag-pill tag-wt', title: 'Isolated git worktree' }, 'Worktree') : null,
    h('span', { class: 'dv-meta' },
      h('span', { class: 'dv-file-count' }, count),
      h('span', { class: 'dv-add', 'aria-label': `${add} lines added` }, `+${add}`),
      h('span', { class: 'dv-del', 'aria-label': `${del} lines removed` }, `-${del}`)));
}

function fileBody(f) {
  if (f.binary) return [h('p', { class: 'dv-note' }, 'Binary file')];
  const lines = f.lines ?? [];
  const out = [];
  if (lines.length) out.push(h('pre', { class: 'dv-code' }, lines.map(lineNode)));
  if (f.truncated) out.push(h('p', { class: 'dv-note' }, 'Diff truncated'));
  if (!out.length) out.push(h('p', { class: 'dv-note' }, 'No line changes'));
  return out;
}

function fileSection(f, defaultOpen, openState) {
  const st = statusInfo(f.status);
  const open = openState.has(f.path) ? openState.get(f.path) : defaultOpen;
  const counts = f.binary
    ? h('span', { class: 'dv-counts' }, 'Binary')
    : h('span', { class: 'dv-counts' },
      h('span', { class: 'dv-add' }, `+${f.added ?? 0}`),
      h('span', { class: 'dv-del' }, `-${f.removed ?? 0}`));
  const det = h('details', { class: 'dv-file', open },
    h('summary', { class: 'dv-head', title: f.path },
      icon('chev', 'icon tiny dv-chev'),
      h('span', { class: `dv-status s-${st.cls}` }, st.label),
      h('span', { class: 'dv-path' }, f.path || '(unnamed)'),
      counts),
    ...fileBody(f));
  det.addEventListener('toggle', () => { openState.set(f.path, det.open); });
  return det;
}

function queryFor(key, project) {
  if (key) {
    const k = key();
    return k ? { id: `k:${k}`, params: { key: k } } : null;
  }
  if (project) {
    const p = project();
    return p ? { id: `p:${p}`, params: { project: p } } : null;
  }
  return null;
}

// key(): chat key, or project(): project id.
export function createDiffView({ key = null, project = null } = {}) {
  const head = h('div', { class: 'dv-head-slot' });
  const scroll = h('div', { class: 'dv-scroll' });
  const root = h('div', { class: 'dv', 'aria-label': 'Git diff' }, head, scroll);
  const openState = new Map();
  let running = false;
  let timer = null;
  let lastSig = '';
  let lastTarget = '';
  let seq = 0;

  const stopTimer = () => { clearTimeout(timer); timer = null; };
  const canPoll = () => running && !document.hidden && document.hasFocus();

  function schedule() {
    stopTimer();
    if (canPoll()) timer = setTimeout(load, POLL_MS);
  }

  function draw(data) {
    const sig = JSON.stringify(data);
    if (sig === lastSig) return;
    lastSig = sig;
    const top = scroll.scrollTop;
    if (!data?.isRepo) {
      head.replaceChildren();
      scroll.replaceChildren(muted('Not a git repository.'));
      return;
    }
    const files = data.files ?? [];
    head.replaceChildren(summaryBar(data, files.length));
    if (!files.length) {
      scroll.replaceChildren(muted('Working tree is clean.'));
      return;
    }
    const defaultOpen = files.length <= AUTO_OPEN_MAX;
    const nodes = files.map((f) => fileSection(f, defaultOpen, openState));
    if (data.truncated) nodes.push(h('p', { class: 'dv-note dv-trunc' }, 'Diff truncated.'));
    scroll.replaceChildren(...nodes);
    scroll.scrollTop = top;
  }

  async function load() {
    stopTimer();
    const target = queryFor(key, project);
    if (!running || !target) return;
    if (target.id !== lastTarget) {
      lastTarget = target.id;
      lastSig = '';
      openState.clear();
    }
    const mySeq = ++seq;
    try {
      const data = await get('/api/diff', target.params);
      if (mySeq !== seq || queryFor(key, project)?.id !== target.id) return;
      draw(data);
    } catch (err) {
      if (mySeq !== seq) return;
      lastSig = '';
      head.replaceChildren();
      scroll.replaceChildren(muted(err.status === 404 ? 'Diff is not available for this chat.' : err.message));
    }
    schedule();
  }

  const refreshBtn = h('button', {
    type: 'button', class: 'icon-btn dv-refresh',
    title: 'Refresh diff', 'aria-label': 'Refresh diff',
    onclick: () => load(),
  }, icon('refresh'));

  const wake = () => { if (canPoll()) load(); else stopTimer(); };
  document.addEventListener('visibilitychange', wake);
  window.addEventListener('focus', wake);
  window.addEventListener('blur', stopTimer);

  return {
    root,
    actions: refreshBtn,
    start: () => {
      if (!running) {
        running = true;
        load();
      } else if (queryFor(key, project)?.id !== lastTarget) {
        load();
      }
    },
    stop: () => { running = false; stopTimer(); },
    reset: () => {
      seq += 1;
      lastSig = '';
      lastTarget = '';
      openState.clear();
      head.replaceChildren();
      scroll.replaceChildren();
    },
  };
}
