// Live git diff and worktree lifecycle view for a chat's working directory
// or a project folder. Polls /api/diff while visible and focused, preserves
// open/closed file state across refreshes, and exposes commit, merge, PR,
// and worktree removal controls for chats.
import { get, post } from './api.js';
import { h, icon, toast } from './dom.js';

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
  const ahead = data.ahead ?? 0;
  const base = data.baseBranch || 'base';
  return h('div', { class: 'dv-bar' },
    h('span', { class: 'dv-branch', title: data.repoRoot ? `${branch} (${data.repoRoot})` : branch }, branch),
    data.isWorktree ? h('span', { class: 'tag-pill tag-wt', title: 'Isolated git worktree' }, 'Worktree') : null,
    ahead > 0 ? h('span', { class: 'tag-pill dv-ahead', title: `${ahead} commit${ahead === 1 ? '' : 's'} ahead of ${base}` }, `${ahead} ahead`) : null,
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
    return k ? { id: `k:${k}`, params: { key: k }, chatKey: k } : null;
  }
  if (project) {
    const p = project();
    return p ? { id: `p:${p}`, params: { project: p }, chatKey: null } : null;
  }
  return null;
}

// key(): chat key, or project(): project id.
export function createDiffView({ key = null, project = null } = {}) {
  const head = h('div', { class: 'dv-head-slot' });
  const formSlot = h('div', { class: 'dv-form-slot', hidden: true });
  const noticeSlot = h('div', { class: 'dv-notice', hidden: true, role: 'status' });
  const scroll = h('div', { class: 'dv-scroll' });
  const root = h('div', { class: 'dv', 'aria-label': 'Git diff' }, head, formSlot, noticeSlot, scroll);
  const openState = new Map();
  let running = false;
  let timer = null;
  let noticeTimer = null;
  let lastSig = '';
  let lastTarget = '';
  let lastData = null;
  let activeForm = null; // 'commit' | 'merge' | 'pr' | 'remove' | null
  let busy = false;
  let seq = 0;

  const stopTimer = () => { clearTimeout(timer); timer = null; };
  const canPoll = () => running && !document.hidden && document.hasFocus();

  function showNotice(text, href = null) {
    clearTimeout(noticeTimer);
    const body = href && /^https?:\/\//.test(href)
      ? [h('span', {}, `${text} `), h('a', { href, target: '_blank', rel: 'noopener noreferrer', class: 'dv-notice-link' }, href)]
      : [h('span', {}, text)];
    noticeSlot.replaceChildren(
      ...body,
      h('button', { type: 'button', class: 'dv-notice-close', 'aria-label': 'Dismiss notice', onclick: clearNotice }, icon('close', 'icon tiny')),
    );
    noticeSlot.hidden = false;
    if (!href) noticeTimer = setTimeout(clearNotice, 8000);
  }

  function clearNotice() {
    clearTimeout(noticeTimer);
    noticeTimer = null;
    noticeSlot.hidden = true;
    noticeSlot.replaceChildren();
  }

  function schedule() {
    stopTimer();
    if (canPoll()) timer = setTimeout(load, POLL_MS);
  }

  function closeForm() {
    activeForm = null;
    formSlot.hidden = true;
    formSlot.replaceChildren();
  }

  async function runAction(path, body, onOk) {
    if (busy) return;
    busy = true;
    renderForm();
    try {
      const out = await post(path, body);
      closeForm();
      onOk(out);
      lastSig = '';
      await load();
    } catch (err) {
      toast(err.message, 'error');
    } finally {
      busy = false;
      if (activeForm) renderForm();
    }
  }

  function actionBar(data, chatKey) {
    if (!chatKey || !data?.isRepo) return null;
    const dirty = Boolean(data.dirty || (data.files?.length ?? 0) > 0);
    const isWT = Boolean(data.isWorktree);
    const ahead = data.ahead ?? 0;
    const base = data.baseBranch || 'main';
    const open = (kind) => {
      activeForm = activeForm === kind ? null : kind;
      renderForm();
    };
    const btns = [
      h('button', {
        type: 'button',
        class: `dv-btn${activeForm === 'commit' ? ' active' : ''}`,
        disabled: !dirty,
        title: dirty ? 'Stage all changes and commit' : 'Working tree is clean',
        onclick: () => open('commit'),
      }, 'Commit'),
    ];
    if (isWT) {
      btns.push(
        h('button', {
          type: 'button',
          class: `dv-btn${activeForm === 'merge' ? ' active' : ''}`,
          disabled: dirty || ahead === 0,
          title: dirty ? 'Commit changes before merging' : (ahead === 0 ? `No commits ahead of ${base}` : `Merge into ${base}`),
          onclick: () => open('merge'),
        }, `Merge to ${base}`),
        h('button', {
          type: 'button',
          class: `dv-btn${activeForm === 'pr' ? ' active' : ''}`,
          disabled: dirty || ahead === 0,
          title: dirty ? 'Commit changes before opening a PR' : (ahead === 0 ? `No commits ahead of ${base}` : 'Push branch and open pull request'),
          onclick: () => open('pr'),
        }, 'Open PR'),
        h('button', {
          type: 'button',
          class: `dv-btn dv-btn-danger${activeForm === 'remove' ? ' active' : ''}`,
          title: 'Remove isolated worktree',
          onclick: () => open('remove'),
        }, 'Remove'),
      );
    }
    return h('div', { class: 'dv-actions' }, ...btns);
  }

  function renderForm() {
    const target = queryFor(key, project);
    if (!activeForm || !target?.chatKey || !lastData?.isRepo) {
      formSlot.hidden = true;
      formSlot.replaceChildren();
      return;
    }
    const chatKey = target.chatKey;
    const base = lastData.baseBranch || 'main';
    const dirty = Boolean(lastData.dirty || (lastData.files?.length ?? 0) > 0);

    if (activeForm === 'commit') {
      const msg = h('input', { type: 'text', class: 'dv-input', placeholder: 'Commit message', required: true, disabled: busy });
      const form = h('form', {
        class: 'dv-form',
        onsubmit: (e) => {
          e.preventDefault();
          const text = msg.value.trim();
          if (!text) return;
          runAction('/api/worktree/commit', { key: chatKey, message: text }, (out) => {
            showNotice(`Committed ${out.shortSha}: ${out.summary}`);
          });
        },
      },
        msg,
        h('div', { class: 'dv-form-row' },
          h('button', { type: 'submit', class: 'dv-btn dv-btn-primary', disabled: busy }, busy ? 'Committing…' : 'Commit all'),
          h('button', { type: 'button', class: 'dv-btn', disabled: busy, onclick: closeForm }, 'Cancel')));
      formSlot.replaceChildren(form);
      formSlot.hidden = false;
      requestAnimationFrame(() => msg.focus());
      return;
    }

    if (activeForm === 'merge') {
      const removeCheck = h('input', { type: 'checkbox', checked: true, disabled: busy });
      const form = h('form', {
        class: 'dv-form',
        onsubmit: (e) => {
          e.preventDefault();
          runAction('/api/worktree/merge', { key: chatKey, target: base, remove: removeCheck.checked }, (out) => {
            showNotice(out.removed ? `Merged into ${out.targetBranch} and removed worktree.` : `Merged into ${out.targetBranch}.`);
          });
        },
      },
        h('p', { class: 'dv-form-note' }, `Merge ${lastData.branch} into ${base} with --no-ff.`),
        h('label', { class: 'dv-check' }, removeCheck, 'Remove worktree and branch after merge'),
        h('div', { class: 'dv-form-row' },
          h('button', { type: 'submit', class: 'dv-btn dv-btn-primary', disabled: busy }, busy ? 'Merging…' : `Merge into ${base}`),
          h('button', { type: 'button', class: 'dv-btn', disabled: busy, onclick: closeForm }, 'Cancel')));
      formSlot.replaceChildren(form);
      formSlot.hidden = false;
      return;
    }

    if (activeForm === 'pr') {
      const title = h('input', { type: 'text', class: 'dv-input', placeholder: 'Pull request title', required: true, disabled: busy });
      const body = h('textarea', { class: 'dv-input dv-textarea', rows: 2, placeholder: 'Summary (optional)', disabled: busy });
      const form = h('form', {
        class: 'dv-form',
        onsubmit: (e) => {
          e.preventDefault();
          const t = title.value.trim();
          if (!t) return;
          runAction('/api/worktree/pr', { key: chatKey, title: t, body: body.value.trim(), base }, (out) => {
            showNotice(out.url ? 'Opened pull request:' : 'Opened pull request.', out.url || null);
          });
        },
      },
        title,
        body,
        h('div', { class: 'dv-form-row' },
          h('button', { type: 'submit', class: 'dv-btn dv-btn-primary', disabled: busy }, busy ? 'Opening PR…' : `Create PR to ${base}`),
          h('button', { type: 'button', class: 'dv-btn', disabled: busy, onclick: closeForm }, 'Cancel')));
      formSlot.replaceChildren(form);
      formSlot.hidden = false;
      requestAnimationFrame(() => title.focus());
      return;
    }

    if (activeForm === 'remove') {
      const note = dirty
        ? 'Uncommitted changes exist in this worktree. Removing discards them permanently.'
        : `Remove worktree for ${lastData.branch}.`;
      const form = h('form', {
        class: 'dv-form',
        onsubmit: (e) => {
          e.preventDefault();
          runAction('/api/worktree/remove', { key: chatKey, force: dirty }, () => {
            showNotice('Removed worktree.');
          });
        },
      },
        h('p', { class: 'dv-form-note' }, note),
        h('div', { class: 'dv-form-row' },
          h('button', { type: 'submit', class: 'dv-btn dv-btn-danger-solid', disabled: busy }, busy ? 'Removing…' : (dirty ? 'Discard and remove' : 'Remove worktree')),
          h('button', { type: 'button', class: 'dv-btn', disabled: busy, onclick: closeForm }, 'Cancel')));
      formSlot.replaceChildren(form);
      formSlot.hidden = false;
    }
  }

  function draw(data, chatKey) {
    const sig = JSON.stringify(data);
    if (sig === lastSig) return;
    lastSig = sig;
    lastData = data;
    const top = scroll.scrollTop;
    if (!data?.isRepo) {
      closeForm();
      head.replaceChildren();
      scroll.replaceChildren(muted('Not a git repository.'));
      return;
    }
    const files = data.files ?? [];
    head.replaceChildren(...[summaryBar(data, files.length), actionBar(data, chatKey)].filter(Boolean));
    if (!files.length) {
      const ahead = data.ahead ?? 0;
      const base = data.baseBranch || 'main';
      scroll.replaceChildren(muted(ahead > 0
        ? `Working tree is clean. ${ahead} commit${ahead === 1 ? '' : 's'} ahead of ${base}.`
        : 'Working tree is clean.'));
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
      lastData = null;
      closeForm();
      clearNotice();
      openState.clear();
    }
    const mySeq = ++seq;
    try {
      const data = await get('/api/diff', target.params);
      if (mySeq !== seq || queryFor(key, project)?.id !== target.id) return;
      draw(data, target.chatKey);
    } catch (err) {
      if (mySeq !== seq) return;
      lastSig = '';
      lastData = null;
      closeForm();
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
      lastData = null;
      closeForm();
      clearNotice();
      openState.clear();
      head.replaceChildren();
      scroll.replaceChildren();
    },
  };
}
