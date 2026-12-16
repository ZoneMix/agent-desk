// One project: the orchestrator's chat in the middle, and a panel on the
// right (it slides in and out, and resizes) with the Threads and Graph tabs,
// and the orchestrator's Rex view, Terminal, Diff, Browser (Mac app),
// Helpers, Tasks and Requests.
import { post } from './api.js';
import { createBrowserView } from './browserview.js';
import { createDiffView } from './diffview.js';
import { h, icon, toast } from './dom.js';
import { newThreadDialog } from './dialogs.js';
import { VIEW_LABELS, tabsFor } from './chatpanel.js';
import { createGraphTab } from './graph.js';
import { createHelpersView } from './helpers.js';
import { createProjectRequestsView } from './requests.js';
import { isPhone } from './menus.js';
import { createPane } from './pane.js';
import { openProjectSettings } from './projsettings.js';
import { projectMark } from './projicons.js';
import { fadeIn } from './panelmotion.js';
import { createTasksView } from './tasks.js';
import { createRexView, createTermView } from './termview.js';
import { createThreadsTab } from './threads.js';
import { counts, orchestratorInfo } from './threadstate.js';

const PREFS_KEY = 'agentdesk.projects';
const PANEL_MIN = 300;
const PANEL_MAX = 760;
const MAIN_MIN = 360;
const DEFAULTS = { open: true, width: 400, tab: 'threads' };
// Below this width the panel floats over the chat. Measured in page pixels:
// media queries see terminal-browser's unzoomed viewport, so they cannot.
const NARROW_PX = 820;

function loadPrefs() {
  try {
    return { ...DEFAULTS, ...JSON.parse(localStorage.getItem(PREFS_KEY) ?? '{}') };
  } catch {
    return { ...DEFAULTS }; // storage blocked: use defaults
  }
}

// host: project(id), chat(key), chatAction(key, action, pane), changed()
export function createProjectView(host) {
  let prefs = loadPrefs();
  let projectId = null;
  let orch = null;
  let orchKey = null;
  let focused = null;

  const savePrefs = (patch) => {
    prefs = { ...prefs, ...patch };
    try { localStorage.setItem(PREFS_KEY, JSON.stringify(prefs)); } catch { /* storage blocked: lasts this visit */ }
  };
  const project = () => (projectId ? host.project(projectId) : null);
  const paneHost = {
    chat: host.chat, project: host.project, canClose: () => false, closePane: () => {},
    focusPane: (p) => { focused = p; }, chatAction: host.chatAction,
    // The orchestrator's helpers and tasks chips open the panel on Helpers or Tasks.
    openPanel: (_pane, tab = 'helpers') => { setOpen(true); setTab(tab); },
  };

  const main = h('div', { class: 'project-main' });
  const resizer = h('div', { class: 'panel-resizer', title: 'Drag to resize' });
  const tabButtons = Object.fromEntries(['threads', 'graph', 'rex', 'terminal', 'diff', 'browser', 'helpers', 'tasks', 'requests'].map((t) => [t,
    h('button', { type: 'button', class: 'tab', role: 'tab', onclick: () => setTab(t) })]));
  const panelBody = h('div', { class: 'panel-body' });
  const headActions = h('span', { class: 'panel-actions' }); // the shown tab's own buttons
  const panel = h('aside', { class: 'project-panel', 'aria-label': 'Threads, graph, Rex, terminal, diff, browser, helpers, tasks and requests' }, resizer,
    h('div', { class: 'panel-head' }, h('div', { class: 'tabs', role: 'tablist' }, Object.values(tabButtons)),
      h('span', { class: 'spacer' }), headActions,
      h('button', { type: 'button', class: 'icon-btn', title: 'Hide panel', onclick: () => setOpen(false) }, icon('close'))),
    panelBody);
  const root = h('section', { class: 'project-view' }, main, panel);
  // Width 0 means detached (the chats are showing): keep the last layout.
  new ResizeObserver(() => { if (root.clientWidth) root.classList.toggle('narrow', root.clientWidth < NARROW_PX); }).observe(root);

  const threads = createThreadsTab({ project, projects: host.projects, adoptChat: host.adoptChat, chat: host.chat, paneHost, chatAction: host.chatAction, newThread: () => openNewThread(), changed: host.changed });
  const graph = createGraphTab({
    project, chat: host.chat, paneHost, changed: host.changed,
    selected: () => threads.openId(), openThread: (id) => openThread(id), focusOrchestrator: () => orch?.focus(),
  });
  // Rex, Terminal, Browser, Helpers and Tasks show the orchestrator's.
  const orchKeyNow = () => project()?.orchestrator || null;
  const live = {
    rex: createRexView({ key: orchKeyNow, onReveal: () => orchKeyNow() && host.chatAction(orchKeyNow(), 'reveal') }),
    terminal: createTermView({ key: orchKeyNow }), browser: createBrowserView({ key: orchKeyNow }),
    helpers: createHelpersView({ key: orchKeyNow }), tasks: createTasksView({ key: orchKeyNow }),
  };
  // Diff and Requests run against the project's folder, orchestrator running or not.
  live.diff = createDiffView({ project: () => projectId });
  live.requests = createProjectRequestsView({ project: () => projectId });
  const tabsNow = () => {
    const c = orchKeyNow() ? host.chat(orchKeyNow()) : null;
    return [...new Set(['threads', 'graph', ...tabsFor(c), 'diff', 'requests'])];
  };
  const tabNow = () => (tabsNow().includes(prefs.tab) ? prefs.tab : 'threads');

  // On a phone the panel covers the chat, so it starts closed there and that
  // choice is not saved over the desktop one.
  let phoneOpen = false;
  const isOpen = () => (isPhone() ? phoneOpen : prefs.open);
  function syncOpen() {
    root.classList.toggle('panel-open', isOpen());
    panel.inert = !isOpen();
  }

  function setOpen(on) {
    if (isPhone()) phoneOpen = on; else savePrefs({ open: on });
    update();
  }

  // On a phone the graph is a full-screen view from the start.
  function setTab(tab) {
    savePrefs({ tab });
    renderPanel();
    if (tab === 'graph' && isPhone()) graph.enterFull();
    if (tab === 'terminal') live.terminal.open(); // the orchestrator's own shell
    if (tab === 'browser') live.browser.focus();
  }

  // The Mac app's View menu: show or hide the orchestrator's browser, or pick in it.
  function browserAction(action) {
    if (!tabsNow().includes('browser')) return;
    if (action === 'toggle' && isOpen() && tabNow() === 'browser') { setOpen(false); return; }
    if (!isOpen()) setOpen(true);
    setTab('browser');
    if (action === 'pick') live.browser.pick();
  }

  function renderTabs() {
    const p = project();
    const c = p ? counts(p) : { needs: 0 };
    const open = p ? p.threads.filter((t) => t.state !== 'resolved').length : 0;
    tabButtons.threads.replaceChildren(...[icon('list', 'icon tiny'), 'Threads', open ? h('span', { class: 'count' }, String(open)) : null,
      c.needs ? h('span', { class: 'needs-dot', title: `${c.needs} need${c.needs === 1 ? 's' : ''} you` }) : null].filter(Boolean));
    tabButtons.graph.replaceChildren(icon('graph', 'icon tiny'), 'Graph');
    for (const [k, [glyph, label]] of Object.entries(VIEW_LABELS)) tabButtons[k].replaceChildren(icon(glyph, 'icon tiny'), label);
    const have = tabsNow();
    const on = tabNow();
    for (const [k, b] of Object.entries(tabButtons)) {
      b.hidden = !have.includes(k);
      b.classList.toggle('on', on === k);
      b.setAttribute('aria-selected', String(on === k));
    }
  }

  // A full-screen graph lives in its own layer; leave it there. Terminal,
  // Browser and Helpers run only while they show.
  function renderPanel() {
    renderTabs();
    const name = tabNow();
    const tab = name === 'graph' ? graph : live[name] ?? threads;
    const away = tab === graph && graph.isFull();
    const showing = root.classList.contains('panel-open') && root.isConnected;
    if (!away && panelBody.firstChild !== tab.root) {
      panelBody.replaceChildren(tab.root);
      if (showing) fadeIn(tab.root);
    }
    headActions.replaceChildren(...(live[name]?.actions ? [live[name].actions] : []));
    for (const [k, v] of Object.entries(live)) { if (k === name && showing) v.start(); else v.stop(); }
    if (!live[name] && (showing || away || (tab === graph && graph.waiting()))) tab.render();
    if (tab !== graph && graph.isFull()) graph.render();
  }

  resizer.addEventListener('mousedown', (e) => {
    e.preventDefault();
    const z = window.agentdeskZoom || 1;
    root.classList.add('resizing');
    const move = (ev) => {
      const right = root.getBoundingClientRect().right / z;
      const most = Math.min(PANEL_MAX, root.clientWidth - MAIN_MIN);
      const w = Math.round(Math.max(PANEL_MIN, Math.min(most, right - ev.clientX / z)));
      root.style.setProperty('--panel-width', `${w}px`);
      prefs = { ...prefs, width: w };
    };
    const up = () => {
      root.classList.remove('resizing');
      savePrefs({});
      document.removeEventListener('mousemove', move);
      document.removeEventListener('mouseup', up);
    };
    document.addEventListener('mousemove', move);
    document.addEventListener('mouseup', up);
  });

  const panelToggle = () => h('button', {
    type: 'button', class: `icon-btn panel-toggle${isOpen() ? ' on' : ''}`, title: isOpen() ? 'Hide threads panel' : 'Show threads panel',
    onclick: () => setOpen(!isOpen()),
  }, icon('panel'));

  let startingId = null;
  let trustingId = null;

  async function start() {
    const id = projectId;
    if (!id || startingId === id) return;
    startingId = id;
    renderMain();
    try {
      await post('/api/projects/start', { project: id });
    } catch (err) {
      toast(err.message, 'error');
    } finally {
      if (startingId === id) {
        startingId = null;
        renderMain();
      }
    }
  }

  async function trustFolder() {
    const id = projectId;
    if (!id || trustingId === id) return;
    trustingId = id;
    renderMain();
    try {
      await post('/api/projects/trust', { project: id });
    } catch (err) {
      toast(err.message, 'error');
    } finally {
      if (trustingId === id) {
        trustingId = null;
        renderMain();
      }
    }
  }

  async function cancelStart() {
    const id = projectId;
    if (!id) return;
    try {
      await post('/api/projects/cancel-start', { project: id });
    } catch (err) {
      toast(err.message, 'error');
    }
  }

  const settingsButton = () => h('button', {
    type: 'button', class: 'icon-btn', title: 'Project settings', 'aria-label': 'Project settings', onclick: () => openProjectSettings(projectId),
  }, icon('gear'));

  const startButton = (busy = false) => h('button', {
    type: 'button', class: 'btn primary', disabled: busy, onclick: start,
  }, icon('play', 'icon tiny'), busy ? 'Starting...' : 'Start orchestrator');

  function startScreen(p) {
    const c = counts(p);
    const open = p.threads.length - c.resolved;
    const isTrust = p.orchestratorState === 'needs_trust';
    const isStarting = p.orchestratorState === 'starting' || startingId === p.id;
    const info = isTrust ? { tone: 'needs', label: 'Trust folder' }
      : isStarting ? { tone: 'working', label: 'Starting' }
        : { tone: 'stopped', label: 'Stopped' };
    let bodyNodes;
    if (isTrust) {
      const folder = p.orchestratorTrustDir || p.dir;
      const busy = trustingId === p.id;
      bodyNodes = [
        h('h2', {}, 'Trust this folder to start?'),
        h('p', {}, `Claude Code paused on its workspace safety check for ${folder}. Confirm once to let the orchestrator run here.`),
        h('div', { class: 'start-actions' },
          h('button', { type: 'button', class: 'btn primary', disabled: busy, onclick: trustFolder }, icon('shield', 'icon tiny'), busy ? 'Confirming...' : 'Trust folder and continue'),
          h('button', { type: 'button', class: 'btn', disabled: busy, onclick: cancelStart }, 'Cancel')),
      ];
    } else if (isStarting) {
      bodyNodes = [
        h('h2', {}, 'Starting the orchestrator'),
        h('p', {}, `Waiting for Claude Code in ${p.name} to finish starting in Rex.`),
        open ? h('p', { class: 'note' }, `${open} open thread${open === 1 ? '' : 's'}. Threads keep running on their own.`) : null,
        startButton(true),
      ];
    } else {
      bodyNodes = [
        h('h2', {}, 'The orchestrator is not running'),
        h('p', {}, `It plans the work in ${p.name} and starts threads that run on this Mac. Starting it picks up where it left off.`),
        p.orchestratorError ? h('p', { class: 'start-error', role: 'alert' }, p.orchestratorError) : null,
        open ? h('p', { class: 'note' }, `${open} open thread${open === 1 ? '' : 's'}. Threads keep running on their own.`) : null,
        startButton(false),
      ];
    }
    return h('section', { class: 'pane' },
      h('header', { class: 'pane-head' },
        h('div', { class: 'head-main' }, h('h1', { title: p.dir }, projectMark(p, 'head-mark'), p.name), h('div', { class: 'head-sub' }, h('span', { class: 'sub flush' }, p.dir))),
        h('div', { class: 'head-side' }, h('span', { class: `pill tone-${info.tone}` }, h('span', { class: 'dot' }), info.label), settingsButton(), panelToggle())),
      h('div', { class: 'scroller' }, h('div', { class: 'start-card' },
        projectMark(p, 'start-icon'),
        ...bodyNodes)));
  }

  function renderMain() {
    const p = project();
    if (!p) {
      main.replaceChildren(h('div', { class: 'empty' }, h('p', {}, projectId ? 'Loading the project.' : 'Pick a project on the left.')));
      return;
    }
    const key = p.orchestrator || null;
    const chat = key ? host.chat(key) : null;
    if (!key || !chat) {
      if (orch) { orch.destroy(); orch = null; orchKey = null; }
      main.replaceChildren(startScreen(p));
      return;
    }
    if (!orch) {
      orch = createPane(paneHost, {
        embedded: true, title: () => [projectMark(project(), 'head-mark'), project()?.name ?? 'Project', h('span', { class: 'head-tag' }, 'Orchestrator')], subtitle: () => project()?.dir ?? '',
        name: 'The orchestrator', placeholder: 'Message the orchestrator', headExtra: () => [settingsButton(), panelToggle()],
      });
    }
    if (main.firstChild !== orch.root) main.replaceChildren(orch.root);
    if (orchKey !== key) { orchKey = key; orch.show(key); } else orch.update();
    const stopped = orchestratorInfo(p, chat).tone === 'stopped';
    orch.setNotice(stopped ? h('div', { class: 'notice' }, h('span', {}, 'The orchestrator is stopped.'), startButton()) : null);
  }

  function openThread(id) {
    if (!isOpen()) setOpen(true);
    if (prefs.tab !== 'threads') setTab('threads');
    threads.open(id);
  }

  function openNewThread() {
    const p = project();
    if (!p) return;
    newThreadDialog(p, (id) => openThread(id));
  }

  // graphRoute (from the URL): { open: [node ids] } restores a full-screen
  // graph and its chat panels.
  function show(id, threadId = null, graphRoute = null) {
    if (id !== projectId) {
      orch?.destroy();
      orch = null;
      orchKey = null;
      focused = null;
      if (threads.openId()) threads.close();
      graph.exitFull();
      graph.project();
      Object.values(live).forEach((v) => { v.stop(); v.reset(); });
      projectId = id;
    }
    root.style.setProperty('--panel-width', `${prefs.width}px`);
    update();
    if (threadId) openThread(threadId);
    if (graphRoute) { if (prefs.tab !== 'graph') setTab('graph'); graph.restore(graphRoute); }
  }

  function update() {
    syncOpen();
    renderMain();
    renderPanel();
  }

  // The pane that last had focus: a thread, the orchestrator, or a chat
  // panel over the full-screen graph. Behind a full-screen graph only its
  // panels count, so keys never reach a chat you can't see.
  function activePane() {
    const panes = [orch, threads.pane(), ...graph.panes()].filter(Boolean);
    if (panes.includes(focused)) return graph.isFull() && !graph.panes().includes(focused) ? null : focused;
    return graph.isFull() ? null : orch;
  }

  function onKey(e) {
    const panes = graph.isFull() ? graph.panes() : [orch, threads.pane()].filter(Boolean);
    const target = panes.find((p) => p.root.contains(e.target)) ?? activePane();
    return target?.onKey(e) ?? false;
  }

  return {
    root, show, update, onKey, activePane, browserAction,
    newThread: openNewThread,
    id: () => projectId,
    threadId: () => threads.openId(),
    graphRoute: () => graph.route(),
    chatChanged: (key, delta) => { orch?.chatChanged(key, delta); threads.chatChanged(key, delta); graph.chatChanged(key, delta); },
    // After the panel's width settles, so the scroll lands at the real end.
    attached: () => requestAnimationFrame(() => { orch?.scrollToEnd(); threads.pane()?.scrollToEnd(); }),
    // Out of sight: stop polling terminals, hide the browser.
    detached: () => { graph.exitFull(); Object.values(live).forEach((v) => v.stop()); },
  };
}
