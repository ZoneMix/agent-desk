// Agent Desk: live state from the engine, the sidebar, and either one or
// two chat panes or one project (its orchestrator, threads, and graph).
import { get, post } from './api.js';
import { installAttach } from './attach.js';
import { installErrorReports, setBuild } from './errors.js';
import { initFixes } from './fixes.js';
import { agentMark, h, icon, toast } from './dom.js';
import { newProjectDialog, newThreadDialog } from './dialogs.js';
import { closeMenus, isPhone, palette, popover } from './menus.js';
import { createChatPanel } from './chatpanel.js';
import { requestsChip } from './requests.js';
import { createPane, isTextField } from './pane.js';
import { migrateLocal } from './drafts.js';
import { drawerOpen, fitPhone, setDrawer } from './phone.js';
import { createProjectView } from './projectview.js';
import { openProjectSettings } from './projsettings.js';
import { projectMark } from './projicons.js';
import { apply as applySettings, enableSidebarResize, openSettings, setSidebarHidden, setSidebarSort, sidebarHidden, sidebarSort, zoom as userZoom } from './settings.js';
import { SORTS, sortId, sortLabel } from './sidebarsort.js';
import { editingIn, onRename } from './rename.js';
import { archivedCount, isDraggingChat, renderSidebar } from './sidebar.js';
import { sliding } from './disclose.js';
import { findStep, openFind } from './find.js';
import { noteState } from './notify.js';
import { installTitlebar } from './titlebar.js';

// terminal-browser re-encodes and sends every frame to the terminal, so a
// looping animation costs real CPU there; it gets a still page instead.
if (/\bterminal-browser\//.test(navigator.userAgent)) document.documentElement.classList.add('tb');

const MAX_PANES = 2;
const LIST_WAIT_MS = 220; // a sidebar redraw during a slide retries after this
const MIGRATE_WAIT_MS = 3000; // the panes open after this even if the engine has not answered
const PROJECT_ROUTE = /^project\/([^/]+)(?:\/thread\/([^/]+))?(\/graph(?:\/([^/]*))?)?$/;
const el = (id) => document.getElementById(id);

let chats = [];
let projects = [];
let error = '';
let filter = '';
let showArchived = false;
let panes = [];
let active = 0;
let view = 'chats'; // or 'project'
let loaded = false;

if (new URLSearchParams(location.search).get('shell') === 'mac') document.documentElement.classList.add('mac');

// terminal-browser can draw a pane at a very high pixel density, leaving a
// tiny layout width; scale the page to a normal Retina density there. The
// base is measured once: terminal-browser's own zoom (ctrl+= and ctrl+-)
// changes devicePixelRatio later, and measuring again would undo it.
const TARGET_DPR = 2.2;
const DENSITY_BASE = devicePixelRatio > TARGET_DPR + 0.5 ? TARGET_DPR / devicePixelRatio : 1;
function fitDensity() {
  const z = DENSITY_BASE * userZoom();
  document.body.style.zoom = String(z);
  // vh units ignore zoom; styles divide by --z to fill the window.
  document.documentElement.style.setProperty('--z', String(z));
  window.agentdeskZoom = z;
  window.dispatchEvent(new Event('agentdesk:zoom'));
}
fitDensity();

const chatByKey = (key) => chats.find((c) => c.key === key) ?? null;
const projectById = (id) => projects.find((p) => p.id === id) ?? null;

let ready = false; // set once the route is restored
function onPhoneChange() {
  if (!ready) return;
  layout();
  panes.forEach((p) => p.update());
  if (view === 'project') projectView.update(); else chatPanel.mount(el('panes'), panes[active]?.key() ?? null);
}
const rezoom = () => { fitDensity(); fitPhone(onPhoneChange); };

const projectView = createProjectView({
  project: projectById, projects: () => projects, chat: chatByKey, adoptChat,
  chatAction: (key, action, pane) => chatAction(key, action, pane),
  changed: () => { renderList(); saveRoute(); },
});

function saveRoute() {
  let hash = '';
  if (view === 'project' && projectView.id()) {
    const t = projectView.threadId();
    // A full-screen graph adds /graph and the nodes whose chats are open.
    const g = projectView.graphRoute();
    const graph = g ? `/graph${g.open.length ? `/${g.open.map(encodeURIComponent).join(',')}` : ''}` : '';
    hash = `project/${encodeURIComponent(projectView.id())}${t ? `/thread/${encodeURIComponent(t)}` : ''}${graph}`;
  } else {
    hash = panes.map((p) => p.key()).filter(Boolean).map(encodeURIComponent).join(',');
  }
  history.replaceState(null, '', `${location.pathname}${location.search}${hash ? `#${hash}` : ''}`);
}

let listHeld = null; // a live redraw waiting for a slide to finish
function renderList(now = false) {
  if (editingIn(el('list')) || isDraggingChat()) return; // a name is being typed or a row is dragged there
  if (!now && sliding()) {
    clearTimeout(listHeld);
    listHeld = setTimeout(() => renderList(), LIST_WAIT_MS);
    return;
  }
  const inProject = view === 'project';
  renderSidebar(el('list'), {
    chats, projects, filter, showArchived, error, sort: sortId(sidebarSort()),
    selected: inProject ? [] : panes.map((p) => p.key()).filter(Boolean),
    selectedProject: inProject ? projectView.id() : null,
    selectedThread: inProject ? projectView.threadId() : null,
    open, action: chatAction, openProject, openThread, newProject, projectAction, adoptChat, rerender: () => renderList(true),
  });
  const n = archivedCount(chats);
  el('archived-toggle').replaceChildren(icon('archive', 'icon tiny'), h('span', {}, showArchived ? `Hide archived (${n})` : `${n} archived`));
}

function layout() {
  const was = el('panes').firstChild;
  if (view === 'project') {
    el('panes').replaceChildren(projectView.root);
    el('panes').classList.remove('split', 'with-panel');
    chatPanel.stop();
    if (was !== projectView.root) projectView.attached();
  } else {
    // A phone shows one pane: the active one.
    const shown = isPhone() ? panes.slice(active, active + 1) : panes;
    el('panes').replaceChildren(...shown.map((p) => p.root));
    el('panes').classList.toggle('split', shown.length > 1);
    panes.forEach((p, i) => p.setActive(shown.length > 1 && i === active));
    chatPanel.mount(el('panes'), panes[active]?.key() ?? null);
    if (was === projectView.root) {
      projectView.detached();
      requestAnimationFrame(() => panes.forEach((p) => p.scrollToEnd()));
    }
  }
  renderList();
  saveRoute();
}

const host = {
  chat: chatByKey,
  project: projectById,
  // An agent restarted in bypass mode has a new key: follow it there.
  rekey: (pane, next) => { pane.show(next); layout(); },
  canClose: () => panes.length > 1,
  closePane: (pane) => {
    pane.destroy();
    panes = panes.filter((p) => p !== pane);
    active = 0;
    layout();
  },
  focusPane: (pane) => {
    active = Math.max(0, panes.indexOf(pane));
    panes.forEach((p, i) => p.setActive(panes.length > 1 && i === active));
    chatPanel.follow(pane.key()); // each chat opens or closes the panel as it was left
  },
  chatAction: (key, action, pane) => chatAction(key, action, pane),
  // The side panel (terminal, browser, helpers): a toggle in each chat's header.
  headExtra: (pane) => {
    const c = chatByKey(pane.key());
    return [requestsChip(c, () => host.openPanel(pane, 'requests')), chatPanel.toggle(c, () => {
      const on = chatPanel.isOpen() && panes[active] === pane;
      host.focusPane(pane);
      chatPanel.setOpen(!on);
    })].filter(Boolean);
  },
  openPanel: (pane, tab) => { host.focusPane(pane); chatPanel.setOpen(true, tab); },
};
const chatPanel = createChatPanel({
  chat: chatByKey,
  changed: () => { layout(); panes.forEach((p) => p.update()); },
  reveal: (k) => chatAction(k, 'reveal'),
});

function open(key, besideAsked = false) {
  view = 'chats';
  setDrawer(false);
  const beside = besideAsked && !isPhone(); // no split view on a phone
  if (beside && panes.length < MAX_PANES) {
    panes = [...panes, createPane(host)];
    active = panes.length - 1;
  } else if (beside) {
    active = active === 0 ? 1 : 0;
  }
  const pane = panes[active];
  pane.show(key);
  layout();
  pane.focus();
}

function openProject(id, threadId = null, graphRoute = null) {
  view = 'project';
  setDrawer(false);
  projectView.show(id, threadId, graphRoute);
  layout();
}

const openThread = (projectId, threadId) => openProject(projectId, threadId);

function newProject() {
  setDrawer(false);
  newProjectDialog((id) => openProject(id));
}

async function adoptChat(projectId, key) {
  const p = projectById(projectId);
  try {
    await post('/api/projects/adopt', { project: projectId, key });
    toast(p ? `Moved to ${p.name}.` : 'Moved to project.');
  } catch (err) {
    toast(err.message, 'error');
  }
}

async function projectAction(id, action) {
  if (action === 'open') return openProject(id);
  if (action === 'thread') {
    const p = projectById(id);
    if (p) newThreadDialog(p, (tid) => openProject(id, tid));
    return null;
  }
  if (action === 'settings' || action === 'memory') return openProjectSettings(id, action === 'memory' ? 'memory' : 'general');
  if (action === 'start') {
    try { await post('/api/projects/start', { project: id }); toast('Starting the orchestrator in Rex.'); } catch (err) { toast(err.message, 'error'); }
  }
  return null;
}

async function chatAction(key, action, pane) {
  const call = async (path, body, done) => {
    try { await post(path, { key, ...body }); if (done) toast(done); } catch (err) { toast(err.message, 'error'); }
  };
  switch (action) {
    case 'open': return open(key);
    case 'beside': return open(key, true);
    case 'live-rex': open(key); chatPanel.setOpen(true, 'rex'); return null;
    case 'reveal':
      try {
        const mac = document.documentElement.classList.contains('mac');
        const out = await post('/api/focus', { key, activate: mac });
        if (!out.shown) toast('Rex is in front, but it can only switch to that agent\'s tab with Remote Control on (Rex Settings > General).', 'error');
      } catch (err) { toast(err.message, 'error'); }
      return null;
    case 'archive': return call('/api/archive', { stop: false }, null);
    case 'archive-stop': return call('/api/archive', { stop: true }, 'Archived and stopped.');
    case 'stop': return call('/api/stop', {}, 'Stopped.');
    default: return null;
  }
}

function onState(data) {
  chats = data.chats ?? [];
  projects = data.projects ?? [];
  setBuild(data.build);
  error = data.error ?? '';
  // A project link to a project that is gone falls back to the chats.
  if (!loaded && view === 'project' && !projectById(projectView.id())) {
    view = 'chats';
    layout();
  }
  loaded = true;
  noteState(chats);
  renderList();
  panes.forEach((p) => p.update());
  if (view === 'project') projectView.update(); else chatPanel.mount(el('panes'), panes[active]?.key() ?? null);
}

function connect() {
  const events = new EventSource('/api/events');
  events.addEventListener('state', (e) => onState(JSON.parse(e.data)));
  events.addEventListener('chat', (e) => {
    const { key } = JSON.parse(e.data);
    panes.forEach((p) => p.chatChanged(key));
    if (view === 'project') projectView.chatChanged(key);
  });
  events.addEventListener('chat_delta', (e) => {
    const delta = JSON.parse(e.data);
    panes.forEach((p) => p.chatChanged(delta.key, delta));
    if (view === 'project') projectView.chatChanged(delta.key, delta);
  });
  const setConn = (live) => {
    const c = el('conn');
    c.classList.toggle('live', live);
    c.title = live ? 'Connected' : 'Disconnected, reconnecting';
    c.setAttribute('aria-label', live ? 'Connected' : 'Disconnected, reconnecting');
  };
  events.addEventListener('open', () => setConn(true));
  events.addEventListener('error', () => setConn(false));
}

function syncNewDialog(resetTransport = false) {
  const form = el('new-form');
  const agent = new FormData(form).get('agent') || 'claude';
  const supportsAcp = agent === 'grok' || agent === 'agy';
  el('new-transport-row').hidden = !supportsAcp;
  if (supportsAcp && resetTransport) {
    const acp = form.querySelector('input[name="transport"][value="acp"]');
    if (acp) acp.checked = true;
  }
  const transport = new FormData(form).get('transport') || 'acp';
  const useAcp = supportsAcp && transport === 'acp';
  el('new-note').textContent = useAcp
    ? 'Runs natively over ACP inside Agent Desk with no Rex tab required.'
    : 'It starts in its own Rex session, named after the folder.';
}

async function newSession() {
  setDrawer(false);
  try {
    const { folders } = await get('/api/folders');
    el('project-list').replaceChildren(...(folders ?? []).map((f) => h('option', { value: f })));
  } catch (err) {
    toast(err.message, 'error');
  }
  el('new-worktree').checked = false;
  el('new-bypass').checked = false; // bypass is never carried over
  el('new-bypass-warn').hidden = true;
  syncNewDialog(true);
  el('new-dialog').showModal();
  el('new-dir').focus();
}

async function startSession(e) {
  e.preventDefault();
  const formEl = el('new-form');
  const submit = formEl.querySelector('button[type="submit"]');
  if (submit?.disabled) return;
  const dir = el('new-dir').value.trim();
  const form = new FormData(formEl);
  const agent = form.get('agent');
  const supportsAcp = agent === 'grok' || agent === 'agy';
  const payload = {
    dir,
    agent,
    worktree: el('new-worktree').checked,
    ...(supportsAcp ? { transport: form.get('transport') || 'acp' } : {}),
    ...(el('new-bypass').checked ? { bypass: true, confirm: 'bypass' } : {}),
  };
  if (submit) {
    submit.disabled = true;
    submit.textContent = 'Starting...';
  }
  try {
    const out = await post('/api/new', payload);
    el('new-dialog').close();
    if (out?.key) {
      open(out.key);
      toast(out.worktree ? `Started on worktree ${out.worktree}.` : 'Session started.');
    } else {
      toast('Starting. It appears in the list once it is ready.');
    }
  } catch (err) {
    toast(err.message, 'error');
  } finally {
    if (submit) {
      submit.disabled = false;
      submit.textContent = 'Start';
    }
  }
}

function openPalette() {
  const items = [
    ...projects.map((p) => ({ label: p.name, detail: 'Project', value: `project:${p.id}`, mark: () => projectMark(p, 'menu-mark') })),
    ...chats.filter((c) => !c.archived && !c.projectId).map((c) => ({ label: c.title, detail: c.project, value: `open:${c.key}`, mark: () => agentMark(c.kind === 'desktop' ? 'desktop' : c.agent) })),
    { divider: true },
    { label: 'New session', detail: 'Start Claude Code or Grok in a folder', value: 'new' },
    { label: 'New project', detail: 'An orchestrator with threads', value: 'new-project' },
    ...(view === 'project' ? [{ label: 'New thread', detail: projectById(projectView.id())?.name, value: 'new-thread' },
      { label: 'Project settings', detail: projectById(projectView.id())?.name, value: 'project-settings' }] : []),
    { label: showArchived ? 'Hide archived' : 'Show archived', value: 'archived' },
    { label: 'Toggle sidebar', value: 'sidebar' },
  ];
  palette(items, (it) => {
    if (it.value.startsWith('open:')) open(it.value.slice(5));
    else if (it.value.startsWith('project:')) openProject(it.value.slice(8));
    else if (it.value === 'new') newSession();
    else if (it.value === 'new-project') newProject();
    else if (it.value === 'new-thread') projectView.newThread();
    else if (it.value === 'project-settings') openProjectSettings(projectView.id());
    else if (it.value === 'archived') { showArchived = !showArchived; renderList(); }
    else if (it.value === 'sidebar') toggleSidebar();
  });
}

// The sidebar's Sort button: recent activity or name, remembered.
function showSort() {
  const label = sortLabel(sidebarSort());
  el('sort').title = `Sort: ${label}`;
  el('sort').setAttribute('aria-label', `Sort the list, now by ${label.toLowerCase()}`);
}
function sortMenu(anchor) {
  const now = sortId(sidebarSort());
  popover(anchor, SORTS.map((s) => ({ label: s.label, detail: s.detail, value: s.id, checked: s.id === now })), (it) => {
    setSidebarSort(it.value);
    showSort();
    renderList(true);
  }, { title: 'Sort by', align: 'left' });
}

// Hide or show the sidebar (hidden: true or false; leave it out to flip),
// and remember the choice for the next visit. On a phone it is a drawer
// that starts closed, and its state is not remembered.
function toggleSidebar(hidden) {
  if (isPhone()) { setDrawer(hidden === undefined ? !drawerOpen() : !hidden); return; }
  const hide = hidden ?? !el('app').classList.contains('no-sidebar');
  el('app').classList.toggle('no-sidebar', hide);
  setSidebarHidden(hide);
}

// Images the Mac app takes (a picked element, a screenshot of a chat's
// browser) go to the chat they came from; this is the fallback pane.
installAttach(() => (view === 'project' ? projectView.activePane() : panes[active]));

// The Mac app's View menu: show or hide the browser ('toggle') or pick in it
// ('pick'), in the side panel of the chat in front (the orchestrator's in a project).
function browserAction(action) {
  if (action !== 'toggle' && action !== 'pick') return;
  if (view === 'project') { projectView.browserAction(action); return; }
  chatPanel.follow(panes[active]?.key() ?? null);
  chatPanel.browserAction(action);
}

// Keys reach the panes only from outside text fields. From a message box
// only esc goes on (it interrupts a working agent); digits typed anywhere
// in a field stay text and never answer a prompt.
function forPanes(e) {
  if (document.querySelector('.popover, .lightbox, dialog[open]')) return false;
  if (!isTextField(e.target)) return true;
  return e.key === 'Escape' && Boolean(e.target.closest('.composer'));
}

function onKey(e) {
  const mod = e.metaKey || e.ctrlKey;
  // Find in the chat, like a browser (find.js); the Mac app's Edit menu sends the same.
  if (mod && e.key.toLowerCase() === 'f' && !e.shiftKey && !e.altKey) { e.preventDefault(); openFind(); return; }
  if (mod && e.key.toLowerCase() === 'g') { e.preventDefault(); findStep(e.shiftKey ? -1 : 1); return; }
  if (mod && e.key.toLowerCase() === 'k') { e.preventDefault(); openPalette(); return; }
  if (mod && e.key.toLowerCase() === 'n') { e.preventDefault(); newSession(); return; }
  if (mod && e.key === '\\') { e.preventDefault(); toggleSidebar(); return; }
  // A key something else already used (a menu, a box) is not for the panes.
  if (e.defaultPrevented || !forPanes(e)) return;
  const handled = view === 'project' ? projectView.onKey(e) : panes[active]?.onKey(e);
  if (handled) e.preventDefault();
}

function restore() {
  const hash = decodeURIComponent(location.hash.slice(1));
  const m = PROJECT_ROUTE.exec(hash);
  if (m) {
    panes = [createPane(host)];
    openProject(m[1], m[2] ?? null, m[3] ? { open: (m[4] ?? '').split(',').filter(Boolean) } : null);
    return;
  }
  const route = hash.split(',').filter(Boolean).slice(0, MAX_PANES);
  panes = (route.length ? route : [null]).map(() => createPane(host));
  route.forEach((k, i) => panes[i].show(k));
  layout();
}

// A new name shows everywhere at once, before the engine's state confirms it.
onRename(() => { renderList(); panes.forEach((p) => p.update()); if (view === 'project') projectView.update(); });

function init() {
  el('toggle-sidebar').append(icon('sidebar'));
  el('sort').append(icon('sort'));
  el('new-chat').append(icon('compose'));
  el('toggle-sidebar').addEventListener('click', () => toggleSidebar());
  el('show-sidebar').append(icon('sidebar'));
  el('show-sidebar').addEventListener('click', () => toggleSidebar(false));
  // The Mac app's View menu (ctrl+cmd+s) sends this.
  window.addEventListener('agentdesk:toggle-sidebar', () => toggleSidebar());
  // Edit > Find, Find Next and Find Previous in the Mac app.
  window.addEventListener('agentdesk:find', (e) => { const a = e.detail?.action; if (a === 'next') findStep(1); else if (a === 'prev') findStep(-1); else openFind(); });
  window.addEventListener('agentdesk:browser', (e) => browserAction(e.detail)); // ctrl+cmd+b, or Pick Element
  window.addEventListener('agentdesk:rex-toggle', () => {
    if (view !== 'project') {
      chatPanel.follow(panes[active]?.key() ?? null);
      chatPanel.rexAction();
    }
  }); // ctrl+cmd+r
  window.addEventListener('agentdesk:open-chat', (e) => open(e.detail)); // a clicked notification
  el('app').classList.toggle('no-sidebar', sidebarHidden());
  el('scrim').addEventListener('click', () => setDrawer(false));
  el('sort').addEventListener('click', (e) => sortMenu(e.currentTarget));
  showSort();
  el('new-chat').addEventListener('click', newSession);
  el('new-cancel').addEventListener('click', () => el('new-dialog').close());
  el('new-form').addEventListener('submit', startSession);
  el('new-form').querySelectorAll('input[name="agent"]').forEach((r) => r.addEventListener('change', () => syncNewDialog(true)));
  el('new-form').querySelectorAll('input[name="transport"]').forEach((r) => r.addEventListener('change', () => syncNewDialog(false)));
  syncNewDialog(true);
  el('new-bypass').addEventListener('change', (e) => { el('new-bypass-warn').hidden = !e.target.checked; });
  el('archived-toggle').addEventListener('click', () => { showArchived = !showArchived; renderList(); });
  el('search').addEventListener('input', (e) => { filter = e.target.value; renderList(); });
  el('settings').append(icon('gear'));
  el('settings').addEventListener('click', (e) => openSettings(e.currentTarget, rezoom));
  enableSidebarResize(el('resizer'));
  installErrorReports();
  initFixes(el('settings'));
  applySettings(rezoom);
  document.addEventListener('keydown', onKey);
  window.addEventListener('blur', closeMenus);
  window.addEventListener('resize', () => fitPhone(onPhoneChange));
  // Boxes and queues this window kept itself (before the engine kept them)
  // move to the engine first, so the panes open with them.
  const opened = () => {
    restore();
    ready = true;
    connect();
    installTitlebar(); // the Mac app's title bar lets clicks on these controls through
  };
  Promise.race([moveStoredBoxes(), new Promise((done) => { setTimeout(done, MIGRATE_WAIT_MS); })]).finally(opened);
}

// Each chat leaves this window's storage only once the engine has saved it;
// what could not move stays there and is tried again on the next start.
async function moveStoredBoxes() {
  let storage;
  try {
    storage = window.localStorage;
  } catch {
    return; // storage is blocked here, so it holds nothing to move
  }
  // Saved means the engine said so: any other answer leaves the chat in storage (a failure was reported).
  const importChat = (key, box) => post('/api/queue/import', { key, ...box }).then((out) => out?.ok === true, () => false);
  const { left, error: problem } = await migrateLocal(storage, importChat);
  if (problem) toast(`Saved drafts in this window could not be read (${problem}). They were left as they are.`, 'error');
  else if (left) toast('Some queued messages saved in this window could not be moved to Agent Desk yet. They are kept and tried again next time.', 'error');
}

init();
