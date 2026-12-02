// The Threads tab: search, New thread, threads grouped by what they need,
// and one thread opened in place with its chat (steer it, answer it).
import { post } from './api.js';
import { bypassTag } from './bypass.js';
import { modelName } from './choices.js';
import { harnessMark } from './brand.js';
import { ago, copyText, h, icon, toast } from './dom.js';
import { popover } from './menus.js';
import { createPane } from './pane.js';
import { editInline, editingIn, renameChat, titleOf } from './rename.js';
import { beginChatDrag, endChatDrag } from './sidebar.js';
import { GROUPS, agentName, stateInfo } from './threadstate.js';

const byRecent = (a, b) => Date.parse(b.lastActivity || b.createdAt || '') - Date.parse(a.lastActivity || a.createdAt || '');
const byCreated = (a, b) => Date.parse(a.createdAt || '') - Date.parse(b.createdAt || '');
const many = (n, what) => `${n} ${what}${n === 1 ? '' : 's'}`;

// Running helpers and background tasks, as small badges (as in the sidebar).
function workBadges(x) {
  return [
    x.helpers > 0 ? h('span', { class: 'row-helpers', title: `${many(x.helpers, 'helper')} running` }, icon('helpers', 'icon tiny'), String(x.helpers)) : null,
    x.tasks > 0 ? h('span', { class: 'row-helpers', title: `${many(x.tasks, 'background task')} running` }, icon('tasks', 'icon tiny'), String(x.tasks)) : null,
  ];
}

// ctx: project(), chat(key), paneHost, newThread(), changed(), chatAction(key, action, pane)
export function createThreadsTab(ctx) {
  let filter = '';
  let openId = null;
  let showResolved = false;
  let taskOpen = false;
  let pane = null;
  let paneKey = null;

  const search = h('input', { type: 'search', placeholder: 'Search threads', autocomplete: 'off', spellcheck: 'false' });
  search.addEventListener('input', () => { filter = search.value; renderList(); });
  const groups = h('div', { class: 'thread-groups' });
  const listView = h('div', { class: 'threads-list' },
    h('div', { class: 'threads-bar' }, h('div', { class: 'search' }, search),
      h('button', { type: 'button', class: 'btn small primary', onclick: () => ctx.newThread() }, icon('plus', 'icon tiny'), 'New thread')),
    groups);
  const detailHead = h('header', { class: 'thread-head' });
  const detailInfo = h('div', { class: 'thread-info' });
  const detailBody = h('div', { class: 'thread-body' });
  const detailView = h('div', { class: 'thread-detail', hidden: true }, detailHead, detailInfo, detailBody);
  const root = h('div', { class: 'threads-tab' }, listView, detailView);

  const thread = () => ctx.project()?.threads.find((t) => t.id === openId) ?? null;

  async function act(path, body, done) {
    try {
      await post(path, { project: ctx.project()?.id, thread: openId, ...body });
      if (done) toast(done);
    } catch (err) {
      toast(err.message, 'error');
    }
  }

  function matches(t) {
    if (!filter) return true;
    return `${t.title} ${t.summary} ${t.prompt} ${t.agent} ${t.model}`.toLowerCase().includes(filter.toLowerCase());
  }

  function lineFor(t) {
    if (t.state === 'blocked') return ctx.chat(t.key)?.prompt?.question || 'Waiting for your answer';
    if (t.state === 'failed') return t.failed ? `Could not start: ${t.failed}` : 'Could not start';
    if (t.state === 'waiting') {
      const p = ctx.project();
      const names = t.after.map((id) => p.threads.find((x) => x.id === id)).filter((x) => x && x.state !== 'resolved' && x.state !== 'done').map((x) => x.title);
      if (names.length) return `Waits for ${names.join(', ')}`;
      return t.depsTotal ? 'Ready. It starts when there is room.' : 'Queued. It starts when there is room.';
    }
    return t.summary || t.prompt || '';
  }

  function row(t) {
    const s = stateInfo(t);
    const open = () => openThread(t.id);
    const dragAttrs = t.key && ctx.chat(t.key) ? {
      draggable: 'true',
      ondragstart: (e) => beginChatDrag(e, t.key, e.currentTarget),
      ondragend: (e) => endChatDrag(e.currentTarget, ctx.changed),
    } : {};
    return h('div', {
      class: `thread-row tone-${s.tone}`, role: 'button', tabindex: '0', title: t.title, onclick: open, ...dragAttrs,
      onkeydown: (e) => { if (e.key === 'Enter') open(); },
    },
    h('span', { class: `status-dot tone-${s.tone}` }),
    h('div', { class: 'thread-row-main' },
      h('div', { class: 'thread-row-top' }, h('span', { class: 'thread-title' }, t.title), h('span', { class: 'thread-time' }, ago(t.lastActivity || t.createdAt))),
      lineFor(t) ? h('p', { class: `thread-summary${s.group === 'needs' ? ' urgent' : ''}` }, lineFor(t)) : null,
      h('div', { class: 'thread-meta' }, harnessMark(t.agent, 'meta-mark'), h('span', {}, agentName(t.agent)), t.bypass ? bypassTag() : null,
        t.model ? h('span', { class: 'meta-faint' }, modelName(t.model)) : null,
        ...workBadges(t),
        s.group === 'waiting' || s.group === 'needs' ? h('span', { class: `chip-state tone-${s.tone}` }, s.label) : null)));
  }

  function renderList() {
    const p = ctx.project();
    const all = p?.threads ?? [];
    const visible = all.filter(matches);
    const sections = GROUPS.map(([g, label]) => {
      const items = visible.filter((t) => stateInfo(t).group === g).sort(g === 'waiting' ? byCreated : byRecent);
      if (!items.length) return null;
      if (g === 'resolved') {
        const head = h('button', { type: 'button', class: 'group-toggle', 'aria-expanded': String(showResolved), onclick: () => { showResolved = !showResolved; renderList(); } },
          icon('chev', `icon tiny chev${showResolved ? ' open' : ''}`), `${label} (${items.length})`);
        return h('section', { class: 'tgroup' }, head, showResolved || filter ? items.map(row) : null);
      }
      return h('section', { class: `tgroup g-${g}` }, h('h3', {}, label, h('span', { class: 'count' }, String(items.length))), items.map(row));
    }).filter(Boolean);
    if (!all.length) {
      sections.push(h('div', { class: 'panel-empty' }, h('p', {}, 'No threads yet.'),
        h('p', { class: 'note' }, 'The orchestrator starts threads as it plans the work. You can start one yourself too.')));
    } else if (!sections.length) {
      sections.push(h('p', { class: 'panel-empty' }, 'No threads match.'));
    }
    // What runs across the project: its orchestrator's and threads' helpers and tasks.
    const work = [p?.helpers > 0 ? many(p.helpers, 'helper') : null, p?.tasks > 0 ? many(p.tasks, 'background task') : null].filter(Boolean);
    const sum = work.length ? h('p', { class: 'threads-work' }, `${work.join(' and ')} running in this project`) : null;
    groups.replaceChildren(...[sum, ...sections].filter(Boolean));
  }

  function moreMenu(anchor, t) {
    const running = Boolean(t.key && ctx.chat(t.key));
    const cur = ctx.project();
    const others = (ctx.projects?.() ?? []).filter((p) => p.id !== cur?.id);
    const items = [
      ...(running ? [{ label: 'Open as a chat', detail: 'In the main view', value: 'chat' }, { label: 'Show in Rex', value: 'reveal' }, { label: 'Rename', value: 'rename' }] : []),
      ...(running && others.length ? [{ label: 'Move to project', value: 'move' }] : []),
      ...(running ? [{ label: 'Remove from project', detail: 'Keep running as a chat', value: 'detach' }] : []),
      ...(t.prompt ? [{ label: 'Copy task', value: 'copy' }] : []),
      ...(running ? [{ divider: true }, { label: 'Stop thread', detail: 'Ends its agent', value: 'stop', danger: true }] : []),
    ];
    popover(anchor, items, (it) => {
      if (it.value === 'chat') ctx.chatAction(t.key, 'open', pane);
      if (it.value === 'copy') copyText(t.prompt);
      if (it.value === 'rename') setTimeout(() => renameThread(t), 0); // after the menu closes and gives focus back
      if (it.value === 'reveal') ctx.chatAction(t.key, 'reveal', pane);
      if (it.value === 'move') setTimeout(() => popover(anchor, others.map((p) => ({ label: p.name, detail: p.dir, value: p.id })), (p) => ctx.adoptChat?.(p.value, t.key), { align: 'right' }), 0);
      if (it.value === 'detach') act('/api/threads/detach', {}, 'Removed from project.').then(() => closeThread());
      if (it.value === 'stop') act('/api/threads/stop', {}, 'Thread stopped.');
    }, { align: 'right' });
  }

  // A thread's name lives in the project; renaming its chat renames it.
  function renameThread(t) {
    if (t.key) editInline(detailHead.querySelector('h2'), titleOf({ key: t.key, title: t.title }), (v) => renameChat(t.key, v));
  }

  function renderHead(t) {
    if (editingIn(detailHead)) return; // keep the name being typed
    if (!t) {
      detailHead.replaceChildren(h('button', { type: 'button', class: 'icon-btn', title: 'Back to threads', onclick: closeThread }, icon('back')),
        h('div', { class: 'thread-head-main' }, h('h2', {}, 'Thread not found')));
      return;
    }
    const s = stateInfo(t);
    const resolved = t.state === 'resolved';
    detailHead.replaceChildren(
      h('button', { type: 'button', class: 'icon-btn', title: 'Back to threads', onclick: closeThread }, icon('back')),
      h('div', { class: 'thread-head-main' },
        h('h2', { title: t.key ? `${t.title}\nDouble-click to rename` : t.title, ondblclick: t.key ? () => renameThread(t) : null }, titleOf({ key: t.key, title: t.title })),
        h('div', { class: 'thread-head-sub' }, h('span', { class: `pill tone-${s.tone}` }, h('span', { class: 'dot' }), s.label), t.bypass ? bypassTag() : null,
          h('span', { class: 'meta-faint' }, [agentName(t.agent), t.model ? modelName(t.model) : ''].filter(Boolean).join('  ')))),
      h('div', { class: 'thread-actions' },
        h('button', { type: 'button', class: `btn small${resolved ? '' : ' resolve'}`, title: resolved ? (t.closed ? 'Resume the same conversation in a new pane' : 'Move it back to the open threads') : 'Resolve and close its agent',
          onclick: () => act('/api/threads/resolve', { resolved: !resolved }, resolved ? 'Reopened.' : 'Resolved.') },
        icon(resolved ? 'back' : 'resolve', 'icon tiny'), resolved ? 'Reopen' : 'Resolve'),
        h('button', { type: 'button', class: 'icon-btn', title: 'More', onclick: (e) => moreMenu(e.currentTarget, t) }, icon('more'))));
  }

  function renderInfo(t) {
    if (!t) { detailInfo.replaceChildren(); return; }
    const p = ctx.project();
    const deps = t.after.map((id) => p.threads.find((x) => x.id === id)).filter(Boolean);
    const task = h('details', { class: 'thread-task', open: taskOpen }, h('summary', {}, icon('chev', 'icon tiny chev'), 'Task',
      deps.length ? h('span', { class: 'meta-faint' }, `after ${deps.map((d) => d.title).join(', ')}`) : null),
    h('p', {}, t.prompt || 'No task text.'));
    task.addEventListener('toggle', () => { taskOpen = task.open; });
    detailInfo.replaceChildren(task);
  }

  function placeholder(t) {
    const s = stateInfo(t);
    const why = {
      waiting: 'This thread has not started. It starts on its own when the threads it waits for are done and there is room.',
      starting: 'Starting its agent in Rex.',
      failed: t.failed ? `It could not start: ${t.failed}` : 'It could not start.',
      stopped: 'Its agent is no longer running.',
    }[t.state] ?? 'Its agent is no longer running.';
    return h('div', { class: 'panel-empty' }, h('span', { class: `pill tone-${s.tone}` }, h('span', { class: 'dot' }), s.label), h('p', {}, why));
  }

  // A closed thread's agent is gone; its conversation reads from the record
  // (key "thread:..."), with Reopen in the header to resume it.
  function renderBody(t) {
    const key = t?.key && (ctx.chat(t.key) || t.closed) ? t.key : null;
    if (!key) {
      if (pane) { pane.destroy(); pane = null; paneKey = null; }
      detailBody.replaceChildren(t ? placeholder(t) : h('p', { class: 'panel-empty' }, 'It may have been removed.'));
      return;
    }
    if (!pane) {
      pane = createPane(ctx.paneHost, { header: false, embedded: true, placeholder: 'Steer this thread', name: 'This thread' });
      // The thread just opened is where 1 to 9 answer and esc interrupts.
      ctx.paneHost.focusPane(pane);
    }
    if (detailBody.firstChild !== pane.root) detailBody.replaceChildren(pane.root);
    if (paneKey !== key) { paneKey = key; pane.show(key); } else pane.update();
    pane.setNotice(t.closed && !ctx.chat(t.key) ? h('div', { class: 'notice neutral' }, h('span', {}, 'Closed. This is its conversation, read only. Reopen resumes it.')) : null);
  }

  function renderDetail() {
    const t = thread();
    renderHead(t);
    renderInfo(t);
    renderBody(t);
  }

  function openThread(id) {
    if (id !== openId) {
      pane?.destroy();
      pane = null;
      paneKey = null;
      taskOpen = false;
    }
    openId = id;
    listView.hidden = true;
    detailView.hidden = false;
    renderDetail();
    ctx.changed();
  }

  function closeThread() {
    pane?.destroy();
    pane = null;
    paneKey = null;
    openId = null;
    detailView.hidden = true;
    listView.hidden = false;
    renderList();
    ctx.changed();
  }

  return {
    root,
    render: () => (openId ? renderDetail() : renderList()),
    open: openThread,
    close: closeThread,
    openId: () => openId,
    pane: () => pane,
    chatChanged: (key, delta) => pane?.chatChanged(key, delta),
  };
}
