// The session list: Needs you (across every project too), Projects, Front
// Desk, Working, Recent, Claude Desktop, and Archived. Agents that belong to
// a project show under that project, not in the agent groups.
import { agentMark, ago, h, icon } from './dom.js';
import { heightOf, slideFrom } from './disclose.js';
import { popover } from './menus.js';
import { editInline, renameChat, titleOf } from './rename.js';
import { isCollapsed, setCollapsed } from './settings.js';
import { counts, isBusy, needsYou } from './threadstate.js';
import { shownState } from './chatstate.js';
import { sortChats, sortProjects } from './sidebarsort.js';
import { projectMark } from './projicons.js';

function groupOf(c) {
  if (c.archived) return 'Archived';
  if (c.frontDesk) return 'Front Desk';
  if (c.kind === 'desktop') return 'Claude Desktop';
  if (c.state === 'blocked' || c.state === 'error' || c.prompt) return 'Needs you';
  if (c.state === 'working' || shownState(c) === 'waiting') return 'Working'; // waiting on its helpers is still at work
  return 'Recent';
}

const ORDER = ['Needs you', 'Projects', 'Front Desk', 'Working', 'Recent', 'Claude Desktop', 'Archived'];

const has = (text, filter) => !filter || text.toLowerCase().includes(filter.toLowerCase());
const matches = (c, filter) => has(`${c.title} ${c.project} ${c.cwd} ${c.agent} ${c.transport ?? ''} ${c.worktreeBranch ?? ''}`, filter);

const DRAG_MIME = 'application/x-agentdesk-chat';
let draggedKey = null;

export const isDraggingChat = () => Boolean(draggedKey);

export function beginChatDrag(e, key, row) {
  draggedKey = key;
  e.dataTransfer?.setData(DRAG_MIME, key);
  e.dataTransfer?.setData('text/plain', key);
  if (e.dataTransfer) e.dataTransfer.effectAllowed = 'move';
  row.classList.add('dragging');
}

export function endChatDrag(row, onDone) {
  draggedKey = null;
  row.classList.remove('dragging');
  document.querySelectorAll('#list .drop-target').forEach((el) => el.classList.remove('drop-target'));
  onDone?.();
}

function dropKey(e) {
  return e.dataTransfer?.getData(DRAG_MIME) || draggedKey;
}

function more(items, onPick) {
  return h('button', {
    type: 'button', class: 'row-more', title: 'More',
    onclick: (e) => { e.stopPropagation(); popover(e.currentTarget, items, onPick, { align: 'right' }); },
  }, icon('more', 'icon tiny'));
}

function rowShell({ key, cls, title, onOpen, iconNode, text, tag, menu, attrs = {} }) {
  return h('div', {
    class: `row ${cls}`, role: 'button', tabindex: '0', title, 'data-key': key, ...attrs,
    onclick: (e) => onOpen(e), onkeydown: (e) => { if (e.key === 'Enter') onOpen(e); },
  }, h('span', { class: 'row-icon' }, iconNode), h('span', { class: 'row-text' }, text), tag, menu);
}

function chatRow(c, ctx) {
  const selected = ctx.selected.includes(c.key);
  const needs = groupOf(c) === 'Needs you';
  const movable = c.kind === 'agent' && !c.frontDesk;
  const projects = ctx.projects ?? [];
  const acp = c.transport === 'acp';
  const items = [
    { label: 'Open', value: 'open' }, { label: 'Open beside', value: 'beside' },
    ...(c.kind === 'agent' && !acp ? [{ label: 'Live Rex view', value: 'live-rex' }, { label: 'Show in Rex', value: 'reveal' }] : []),
    ...(movable && projects.length ? [{ label: 'Move to project', value: 'move' }] : []),
    { label: 'Rename', value: 'rename' }, { label: 'Reset name', detail: 'Back to the automatic name', value: 'reset-name' },
    { divider: true },
    { label: c.archived ? 'Unarchive' : 'Archive', value: 'archive' },
    ...(c.kind === 'agent' && !c.archived ? [{ label: 'Archive and stop', value: 'archive-stop' }, { label: 'Stop agent', value: 'stop', danger: true }] : []),
  ];
  // Double-click the title (or Rename in the menu) to name it in place.
  const titleEl = h('span', { class: 'row-title', title: 'Double-click to rename' }, titleOf(c));
  const rename = () => editInline(titleEl, titleOf(c), (v) => renameChat(c.key, v));
  // The list redraws often, so a rename acts on the row on screen now.
  const renameOnScreen = () => document.querySelector(`#list .row[data-key="${CSS.escape(c.key)}"] .row-title`)?.dispatchEvent(new CustomEvent('rename'));
  // The first click redraws the list, so no dblclick event reaches the new
  // row; the second click still counts 2 (e.detail), which starts a rename.
  // Clicking the chat that is already open does not reload it.
  const onOpen = (e) => {
    if (e.type === 'click' && e.detail >= 2) { renameOnScreen(); return; }
    if (!selected || e.altKey) ctx.open(c.key, e.altKey);
  };
  titleEl.addEventListener('rename', rename);
  const attrs = movable ? {
    draggable: 'true',
    ondragstart: (e) => beginChatDrag(e, c.key, e.currentTarget),
    ondragend: (e) => endChatDrag(e.currentTarget, ctx.rerender),
  } : {};
  let menuBtn = null;
  menuBtn = more(items, (it) => {
    if (it.value === 'rename') setTimeout(renameOnScreen, 0); // after the menu closes and gives focus back (that blur would cancel the edit)
    else if (it.value === 'reset-name') renameChat(c.key, '');
    else if (it.value === 'move') setTimeout(() => popover(menuBtn, projects.map((p) => ({ label: p.name, detail: p.dir, value: p.id })), (p) => ctx.adoptChat(p.value, c.key), { align: 'right' }), 0);
    else ctx.action(c.key, it.value);
  });
  return rowShell({
    key: c.key, cls: `${selected ? 'selected' : ''}${needs ? ' needs' : ''}`, title: c.cwd, onOpen, attrs,
    iconNode: [agentMark(c.kind === 'desktop' ? 'desktop' : c.agent), needs || c.state === 'working' || shownState(c) === 'waiting' ? h('span', { class: `badge ${shownState(c)}` }) : null],
    text: [titleEl, needs ? h('span', { class: 'row-preview' }, c.prompt?.question || 'Waiting for your answer') : null],
    // Small labeled badges (helpers, ACP, Worktree) sit before the project or age tag.
    tag: h('span', { class: 'row-tags' },
      c.helpers > 0 ? h('span', { class: 'row-helpers', title: `${c.helpers} helper${c.helpers === 1 ? '' : 's'} running` }, icon('helpers', 'icon tiny'), String(c.helpers)) : null,
      acp ? h('span', { class: 'tag-pill tag-acp', title: c.dormant ? 'Saved ACP session (resumes on send)' : 'Native ACP session' }, 'ACP') : null,
      c.worktreeBranch ? h('span', { class: 'tag-pill tag-wt', title: `Git worktree: ${c.worktreeBranch}` }, 'Worktree') : null,
      h('span', { class: 'row-tag' }, c.project !== c.title ? c.project : ago(c.lastActivity))),
    menu: menuBtn,
  });
}

// What in a project waits on the user: its orchestrator's question, and
// threads that are blocked or failed to start.
function projectNeeds(p, chats) {
  const out = [];
  const orch = p.orchestrator ? chats.find((c) => c.key === p.orchestrator) : null;
  if (orch?.prompt || orch?.state === 'blocked' || p.orchestratorState === 'needs_trust') out.push({ p, chat: orch, thread: null });
  for (const t of p.threads ?? []) {
    if (needsYou(t)) out.push({ p, chat: t.key ? chats.find((c) => c.key === t.key) : null, thread: t });
  }
  return out;
}

function needsRow({ p, chat, thread }, ctx) {
  const selected = ctx.selectedProject === p.id && (thread ? ctx.selectedThread === thread.id : !ctx.selectedThread);
  let line = chat?.prompt?.question || 'Waiting for your answer';
  if (thread?.state === 'failed') line = 'Could not start';
  else if (!thread && p.orchestratorState === 'needs_trust') line = 'Trust folder to start';
  return rowShell({
    cls: `proj needs${selected ? ' selected' : ''}`, title: `${p.name}: ${thread ? thread.title : 'orchestrator'}`,
    onOpen: () => (thread ? ctx.openThread(p.id, thread.id) : ctx.openProject(p.id)),
    iconNode: [agentMark(thread?.agent ?? chat?.agent ?? 'claude'), h('span', { class: `badge ${thread?.state === 'failed' ? 'failed' : 'blocked'}` })],
    text: [h('span', { class: 'row-title' }, thread ? thread.title : `${p.name} orchestrator`), h('span', { class: 'row-preview' }, line)],
    tag: h('span', { class: 'row-tag' }, p.name),
    menu: null,
  });
}

function projectLine(p) {
  const c = counts(p);
  const bits = [
    c.needs && `${c.needs} need${c.needs === 1 ? 's' : ''} you`,
    c.working && `${c.working} working`,
    c.waiting && `${c.waiting} waiting`,
  ].filter(Boolean);
  if (p.orchestratorState === 'needs_trust') return 'Trust folder to start';
  if (p.orchestratorState === 'starting') return 'Starting orchestrator';
  if (bits.length) return bits.join(', ');
  if (p.orchestratorState === 'stopped') return 'Orchestrator stopped';
  const open = p.threads.length - c.resolved;
  return open ? `${open} open thread${open === 1 ? '' : 's'}` : 'No open threads';
}

function projectRow(p, ctx) {
  const need = projectNeeds(p, ctx.chats).length;
  const busy = p.orchestratorState === 'working' || p.orchestratorState === 'starting' || p.threads.some(isBusy);
  const last = p.threads.map((t) => t.lastActivity).filter(Boolean).sort().pop();
  const canStart = !p.orchestrator && p.orchestratorState !== 'starting' && p.orchestratorState !== 'needs_trust';
  const items = [
    { label: 'Open', value: 'open' },
    { label: 'New thread', value: 'thread' },
    ...(canStart ? [{ label: 'Start orchestrator', value: 'start' }] : []),
    { divider: true },
    { label: 'Project settings', value: 'settings' },
    { label: 'Memory', detail: 'Instructions and notes', value: 'memory' },
  ];
  const canDrop = (e) => Boolean(draggedKey || e.dataTransfer?.types?.includes(DRAG_MIME));
  const attrs = {
    'data-project': p.id,
    ondragover: (e) => {
      if (!canDrop(e)) return;
      e.preventDefault();
      if (e.dataTransfer) e.dataTransfer.dropEffect = 'move';
      e.currentTarget.classList.add('drop-target');
    },
    ondragleave: (e) => {
      if (!e.currentTarget.contains(e.relatedTarget)) e.currentTarget.classList.remove('drop-target');
    },
    ondrop: (e) => {
      const key = dropKey(e);
      e.currentTarget.classList.remove('drop-target');
      if (!key) return;
      e.preventDefault();
      draggedKey = null;
      ctx.adoptChat?.(p.id, key);
    },
  };
  return rowShell({
    cls: `proj${ctx.selectedProject === p.id ? ' selected' : ''}`, title: p.dir, onOpen: () => ctx.openProject(p.id), attrs,
    iconNode: [projectMark(p), busy ? h('span', { class: 'badge working' }) : null],
    text: [h('span', { class: 'row-title' }, p.name), h('span', { class: `row-preview quiet${need ? ' urgent' : ''}` }, projectLine(p))],
    tag: need ? h('span', { class: 'row-count' }, String(need)) : h('span', { class: 'row-tag' }, last ? ago(last) : ''),
    menu: more(items, (it) => ctx.projectAction(p.id, it.value)),
  });
}

// A section header is a toggle. Folded, it shows how many rows it holds and
// how many of those need the user, so nothing urgent hides.
function groupHead(label, rows, folded, ctx) {
  const urgent = rows.filter((r) => r.classList?.contains('needs') || r.querySelector?.('.row-count')).length;
  // The section glides open or shut, and the ones below glide with it.
  const flip = (e) => {
    const before = e.currentTarget.closest('.group');
    const from = before ? heightOf(before) : 0;
    setCollapsed(label, !folded);
    ctx.rerender();
    const after = document.querySelector(`#list .group[data-group="${CSS.escape(label)}"]`);
    if (after && before) slideFrom(after, from);
  };
  return h('h3', { class: 'group-head' },
    h('button', { type: 'button', class: 'group-toggle-btn', 'aria-expanded': String(!folded), title: folded ? `Show ${label}` : `Hide ${label}`, onclick: flip },
      icon('chev', `icon tiny chev${folded ? ' folded' : ''}`), h('span', { class: 'group-label' }, label),
      folded && urgent !== rows.length ? h('span', { class: 'group-count' }, String(rows.length)) : null,
      folded && urgent ? h('span', { class: `group-badge${label === 'Needs you' ? '' : ' proj'}`, title: `${urgent} need${urgent === 1 ? 's' : ''} you` }, String(urgent)) : null),
    label === 'Projects' ? h('button', { type: 'button', class: 'group-add', title: 'New project', 'aria-label': 'New project', onclick: () => ctx.newProject() }, icon('plus', 'icon tiny')) : null);
}

// While searching every section stays open; a folded one still shows the
// row that is open in the main view.
function section(label, rows, ctx) {
  const folded = !ctx.filter && isCollapsed(label);
  const shown = folded ? rows.filter((r) => r.classList?.contains('selected')) : rows;
  return h('section', { class: `group${label === 'Needs you' ? ' g-needs' : ''}${folded ? ' folded' : ''}`, 'data-group': label }, groupHead(label, rows, folded, ctx), shown);
}

// ctx.sort: how rows are ordered within each section (sidebarsort.js).
export function renderSidebar(el, ctx) {
  const projects = sortProjects(ctx.projects ?? [], ctx.sort, ctx.chats);
  const visible = sortChats(ctx.chats.filter((c) => !c.projectId && matches(c, ctx.filter) && (ctx.showArchived || !c.archived)), ctx.sort, titleOf);
  const groups = new Map(ORDER.map((g) => [g, []]));
  for (const p of projects) {
    for (const n of projectNeeds(p, ctx.chats)) {
      if (has(`${p.name} ${n.thread?.title ?? 'orchestrator'}`, ctx.filter)) groups.get('Needs you').push(needsRow(n, ctx));
    }
    if (has(`${p.name} ${p.dir}`, ctx.filter)) groups.get('Projects').push(projectRow(p, ctx));
  }
  for (const c of visible) groups.get(groupOf(c)).push(chatRow(c, ctx));
  const sections = [];
  for (const [label, rows] of groups) {
    if (label === 'Projects' && !rows.length && !ctx.filter) {
      rows.push(h('button', { type: 'button', class: 'row-link', onclick: () => ctx.newProject() }, icon('plus', 'icon tiny'), 'New project'));
    }
    if (!rows.length) continue;
    sections.push(section(label, rows, ctx));
  }
  if (!sections.length) sections.push(h('p', { class: 'list-empty' }, 'No matches.'));
  if (ctx.error) sections.unshift(h('p', { class: 'list-error' }, ctx.error));
  el.replaceChildren(...sections);
}

export function archivedCount(chats) {
  return chats.filter((c) => c.archived && !c.projectId).length;
}
