// The right panel for a chat: Rex (the agent's live terminal pane in Rex),
// Terminal (shells of its own in Rex, as many as MAX_TERMINALS), Diff (live
// git changes), Browser (its own browser, in the Mac app), Helpers (its
// subagents) and Tasks (its background shells and watchers), the last two
// Claude only. It shows one view, or several stacked or side by side with
// dividers between them, each on its own bar with buttons to show it alone
// (the others are remembered) or close it. It follows the pane in use,
// slides in beside it, resizes from its left edge, and remembers per chat
// which views it shows, how they share the room, and whether it is open.
import { hasBrowser } from './attach.js';
import { createBrowserView, schedule as placeBrowser } from './browserview.js';
import { createDiffView } from './diffview.js';
import { h, icon, toast } from './dom.js';
import { createHelpersView } from './helpers.js';
import { isPhone, popover } from './menus.js';
import { VIEW_LABELS, createCell, createDivider, drag, drawTabs, labelCell, setVar, syncChildren } from './panelcells.js';
import * as L from './panellayout.js';
import { createRequestsView } from './requests.js';
import { animate, fadeIn, ms } from './panelmotion.js';
import { MAIN_MIN, WIDTH_MIN, createPanelSlide } from './panelslide.js';
import { createTasksView } from './tasks.js';
import { createRexView, createTermView, scheduleTerminals } from './termview.js';

export { VIEW_LABELS };

const KEY = 'agentdesk.chatpanel';
const WIDTH_MAX = 1100;
const WIDTH_BASE = 420;
const LAYOUT_MEMORY = 60; // chats whose views are remembered
const KEY_STEP = 0.05; // the share an arrow key moves a divider

function load() {
  try {
    const m = L.migrate(JSON.parse(localStorage.getItem(KEY) ?? '{}'));
    return { ...m, width: Number.isFinite(m.width) ? m.width : WIDTH_BASE };
  } catch {
    return { v: 2, width: WIDTH_BASE, layouts: {} }; // storage blocked: defaults for this visit
  }
}

// Which views a chat's panel has.
export const tabsFor = (c) => L.viewsFor(c, hasBrowser());

// What view id is called: Terminal, Terminal 2, Browser...
export const viewName = (id) => (L.isTerminal(id) && L.terminalNumber(id) > 1 ? `Terminal ${L.terminalNumber(id)}` : VIEW_LABELS[L.kindOf(id)]?.[1] ?? id);

// host: chat(key), changed() (redraw the layout around the panel), reveal(key)
export function createChatPanel(host) {
  let prefs = load();
  let key = null;
  const fixed = {
    rex: createRexView({ key: () => key, onReveal: () => key && host.reveal?.(key) }),
    diff: createDiffView({ key: () => key }),
    browser: createBrowserView({ key: () => key }),
    helpers: createHelpersView({ key: () => key }),
    tasks: createTasksView({ key: () => key }),
    requests: createRequestsView({ key: () => key }),
  };
  const terms = new Map(); // view id -> its terminal view
  const termFor = (id) => {
    if (!terms.has(id)) terms.set(id, createTermView({ key: () => key, id: L.shellIdOf(id), label: viewName(id), onEnded: () => viewEnded(id) }));
    return terms.get(id);
  };
  const viewFor = (id) => (L.isTerminal(id) ? termFor(id) : fixed[id]);
  const allViews = () => [...Object.entries(fixed), ...terms.entries()];

  const cells = new Map(); // view id -> its cell
  const cellFor = (id) => {
    if (!cells.has(id)) cells.set(id, createCell(id, { onSolo: (v) => change((l) => L.soloView(l, v)), onClose: closeView }));
    return cells.get(id);
  };
  const dividers = [];
  const dividerAt = (i) => (dividers[i] ??= createDivider(i, { onDrag: dragDivider, onStep: stepDivider }));

  const headTabs = h('div', { class: 'tabs', role: 'tablist' });
  const dirBtns = Object.fromEntries([['rows', 'Stacked, one above the other'], ['cols', 'Side by side']].map(([d, t]) => [d,
    h('button', { type: 'button', class: 'tab', title: t, 'aria-label': t, onclick: () => setDir(d) }, icon(d, 'icon tiny'))]));
  const dirTabs = h('div', { class: 'tabs', role: 'group', 'aria-label': 'Arrange the views' }, dirBtns.rows, dirBtns.cols);
  const headLeft = h('div', { class: 'panel-head-left' });
  const headActions = h('span', { class: 'panel-actions' });
  const addBtn = h('button', { type: 'button', class: 'icon-btn', title: 'Add a view', 'aria-label': 'Add a view', 'aria-haspopup': 'menu', onclick: () => addMenu() }, icon('plus'));
  const splitBtn = h('button', { type: 'button', class: 'icon-btn', onclick: () => toggleSplit() });
  const body = h('div', { class: 'panel-body' });
  const resizer = h('div', { class: 'panel-resizer', title: 'Drag to resize' });
  const root = h('aside', { class: 'chat-panel', 'aria-label': 'Side panel' }, resizer,
    h('div', { class: 'panel-head' }, headLeft, h('span', { class: 'spacer' }), headActions, addBtn, splitBtn,
      h('button', { type: 'button', class: 'icon-btn', title: 'Hide panel', 'aria-label': 'Hide panel', onclick: () => setOpen(false) }, icon('close'))),
    body);

  const save = (patch) => {
    prefs = { ...prefs, ...patch };
    try { localStorage.setItem(KEY, JSON.stringify(prefs)); } catch { /* storage blocked: lasts this visit */ }
  };
  const chat = () => (key ? host.chat(key) : null);
  const available = () => tabsFor(chat());
  const layout = () => L.resolve(prefs.layouts[key], available());
  const isOpen = () => Boolean(key && prefs.layouts[key]?.open) && available().length > 0;
  const keep = (entry) => save({ layouts: L.remember(prefs.layouts, key, entry, LAYOUT_MEMORY) });
  const rowsNow = (l) => l.dir !== 'cols' || isPhone(); // a phone is too narrow for side by side
  const shareIn = (l, id) => (l.solo || l.views.length === 1 ? Number(L.shown(l).includes(id)) : l.sizes[l.views.indexOf(id)] ?? 0);

  // Make next the chat's layout. A change the user made opens the shells
  // of terminals it brings into sight; following a chat never does.
  function commit(next, user) {
    if (!key) return;
    const was = layout();
    keep({ ...next, open: prefs.layouts[key]?.open ?? false });
    const fresh = user ? L.shown(next).filter((id) => L.isTerminal(id) && !L.shows(was, id)) : [];
    fresh.forEach((id) => termFor(id).willOpen());
    render();
    fresh.forEach((id) => termFor(id).open());
  }

  // Move to next smoothly: views that go shut first, then it is drawn;
  // views that come grow from nothing. Going to one view, its bar slides
  // away; coming from one, the bars slide in. then() runs once it is drawn.
  function transition(next, user = true, then = null) {
    const was = layout();
    const before = L.shown(was);
    const after = L.shown(next);
    const k = key;
    if (after.length < before.length && before.length > 1 && ms('--dur')) {
      const moves = before.map((id) => animate(cellFor(id).cell, [{ flexGrow: shareIn(was, id) }, { flexGrow: shareIn(next, id) }], '--dur', true));
      if (after.length === 1) moves.push(slideBar(cellFor(after[0]), false));
      placeBrowser(); // it hides while the views move
      scheduleTerminals();
      Promise.all(moves).then((held) => {
        if (key === k) commit(next, user);
        held.forEach((a) => a?.cancel());
        then?.();
      });
      return;
    }
    commit(next, user);
    then?.();
    if (after.length > before.length && ms('--dur')) {
      after.forEach((id) => animate(cellFor(id).cell, [{ flexGrow: before.includes(id) ? shareIn(was, id) : 0 }, { flexGrow: shareIn(next, id) }]));
      if (before.length === 1) after.forEach((id) => slideBar(cellFor(id), true));
      placeBrowser();
      scheduleTerminals();
    }
  }

  // Changes run one after another, each from the layout the last one left,
  // so two at once (two terminals ending) never undo each other. fn(layout)
  // gives the next layout, or null to close the panel.
  let queue = Promise.resolve();
  function change(fn, user = true, then = null) {
    const k = key;
    queue = queue.then(() => new Promise((done) => {
      if (!k || key !== k) { done(); return; } // another chat now: the change was for the one before
      const next = fn(layout());
      if (!next) { setOpen(false); then?.(); done(); return; }
      transition(next, user, () => { then?.(); done(); });
    })).catch((err) => toast(`The side panel could not change: ${err.message}`, 'error'));
  }

  // A cell's bar slides in from under the one above it, or away (held).
  function slideBar(c, coming) {
    const hidden = { marginTop: `${-c.bar.offsetHeight}px` };
    const there = { marginTop: '0px' };
    return animate(c.bar, coming ? [hidden, there] : [there, hidden], '--dur', !coming);
  }

  const ADD_DETAILS = { rex: 'Live agent terminal in Rex', terminal: 'A new shell in Rex', diff: 'Live git changes' };
  function addMenu() {
    const l = layout();
    const items = L.addable(l, available()).map((k) => ({
      value: k,
      label: k === 'terminal' && L.showsKind(l, 'terminal') ? 'Another terminal' : VIEW_LABELS[k][1],
      detail: ADD_DETAILS[k] ?? '',
    }));
    if (items.length) popover(addBtn, items, (it) => change((now) => L.addView(now, it.value, available())), { align: 'right', title: 'Add a view' });
  }

  // Close view id (its x). A terminal's shell closes with it, once its
  // view has glided away.
  function closeView(id) {
    change((l) => L.withoutView(l, id, available()), true, () => { if (L.isTerminal(id)) termFor(id).close(); });
  }

  function toggleSplit() {
    change((l) => (L.isSplit(l) ? L.singleLayout(l) : L.splitLayout(l, available())));
  }

  function setDir(dir) {
    const l = layout();
    if (l.dir === dir) return;
    commit({ ...l, dir }, false);
    if (root.isConnected) fadeIn(body);
  }

  // View id shows kind instead (its tabs).
  function pickIn(id, kind) {
    change((l) => L.pickKind(l, id, kind));
    if (kind === 'browser') fixed.browser.focus();
  }

  // A terminal's pane was closed (in Rex, or with its power button): its
  // view goes; with nothing else to show, the panel closes.
  function viewEnded(id) {
    if (key && layout().views.includes(id)) change((l) => L.withoutView(l, id, available()), false);
  }

  // Bring a view of kind into sight: one remembered comes back alone, one
  // view on its own shows it instead, and several make room for it.
  function showView(kind) {
    const l = layout();
    if (L.showsKind(l, kind)) {
      const t = L.shown(l).find(L.isTerminal);
      if (kind === 'terminal') termFor(t).willOpen();
      render();
      if (kind === 'terminal') termFor(t).open();
      return;
    }
    change((now) => {
      const kept = now.views.find((id) => L.kindOf(id) === kind);
      if (kept) return { ...now, solo: kept };
      if (!L.isSplit(now)) return L.pickKind(now, L.shown(now)[0], kind);
      const added = L.addView(now, kind, available());
      return added.views.length > now.views.length ? added : L.pickKind(now, now.views.at(-1), kind);
    });
  }

  // Open or close this chat's panel, then show a view of kind in it. A
  // terminal view finds its shell if the engine has one, or gives way; only
  // a chat with nothing but a terminal opens its shell, or the panel would
  // close as it opens.
  function setOpen(on, kind = null) {
    if (!key) return;
    const l = layout();
    keep({ ...l, open: on });
    const only = available().length === 1;
    const asked = on && !kind && only ? L.shown(l).filter(L.isTerminal) : [];
    asked.forEach((id) => termFor(id).willOpen());
    host.changed();
    asked.forEach((id) => termFor(id).open());
    if (on && kind) showView(kind);
  }

  function drawHead(l, have) {
    const vis = L.shown(l);
    const multi = vis.length > 1;
    if (syncChildren(headLeft, [multi ? dirTabs : headTabs]) && root.isConnected) fadeIn(headLeft);
    if (!multi) drawTabs(headTabs, { id: vis[0] ?? '', have, name: (k) => (k === L.kindOf(vis[0]) ? viewName(vis[0]) : VIEW_LABELS[k][1]), compact: false, onPick: (k) => pickIn(vis[0], k) });
    for (const [d, b] of Object.entries(dirBtns)) {
      b.classList.toggle('on', l.dir === d);
      b.setAttribute('aria-pressed', String(l.dir === d));
    }
    const own = !multi && vis[0] ? viewFor(vis[0]).actions : null;
    syncChildren(headActions, own ? [own] : []);
    addBtn.hidden = !L.addable(l, have).length;
    const dirIcon = rowsNow(l) ? 'rows' : 'cols';
    const title = multi ? 'Show one view' : l.solo ? `Show all ${l.views.length} views` : `Split: two views${rowsNow(l) ? ', one above the other' : ' side by side'}`;
    splitBtn.hidden = !multi && !l.solo && have.length < 2;
    if (splitBtn.dataset.icon !== (multi ? 'single' : dirIcon)) {
      splitBtn.dataset.icon = multi ? 'single' : dirIcon;
      splitBtn.replaceChildren(icon(splitBtn.dataset.icon));
    }
    splitBtn.title = title;
    splitBtn.setAttribute('aria-label', title);
    splitBtn.setAttribute('aria-pressed', String(multi));
  }

  function drawCell(c, l, have, multi) {
    const id = c.id;
    drawTabs(c.tabs, {
      id, have, name: (k) => (k === L.kindOf(id) ? viewName(id) : VIEW_LABELS[k][1]), compact: true, onPick: (k) => pickIn(id, k),
      onMenu: (anchor) => popover(anchor, have.filter((k) => k !== L.kindOf(id)).map((k) => ({ label: VIEW_LABELS[k][1], value: k })),
        (it) => pickIn(id, it.value), { title: `Show in place of ${viewName(id)}` }),
    });
    labelCell(c, viewName(id), L.isTerminal(id));
    // A terminal's x closes its shell, so its power button stays in the head.
    syncChildren(c.actions, multi && !L.isTerminal(id) && viewFor(id).actions ? [viewFor(id).actions] : []);
    setVar(c.cell, '--share', String(shareIn(l, id)));
  }

  function render() {
    setVar(root, '--cpanel-width', `${prefs.width}px`);
    const have = available();
    const l = layout();
    const vis = L.shown(l);
    const multi = vis.length > 1;
    drawHead(l, have);
    body.classList.toggle('multi', multi);
    body.classList.toggle('cols', multi && !rowsNow(l));
    syncChildren(body, vis.flatMap((id, i) => (i ? [dividerAt(i - 1), cellFor(id).cell] : [cellFor(id).cell])));
    vis.forEach((id, i) => {
      const d = dividers[i];
      if (d && i < vis.length - 1) d.setAttribute('aria-orientation', rowsNow(l) ? 'horizontal' : 'vertical');
      drawCell(cellFor(id), l, have, multi);
    });
    const showing = isOpen() && root.isConnected;
    for (const id of vis) {
      const c = cellFor(id);
      const v = viewFor(id);
      if (c.body.firstChild !== v.root) {
        c.body.replaceChildren(v.root);
        if (showing) fadeIn(v.root);
      }
    }
    for (const [id, v] of allViews()) {
      if (vis.includes(id) && showing) v.start(); else v.stop();
    }
    syncToggles();
  }

  // The header buttons that show or hide it, by chat: on while it shows
  // that chat's views (it can follow another chat before a header redraws).
  const toggles = new Map();
  function syncToggles() {
    for (const [b, k] of toggles) {
      if (!b.isConnected) { toggles.delete(b); continue; }
      const on = isOpen() && k === key;
      b.classList.toggle('on', on);
      b.title = on ? 'Hide the side panel' : 'Show the side panel';
    }
  }

  function toggleFor(c, onClick) {
    if (!tabsFor(c).length) return null;
    const b = h('button', { type: 'button', class: 'icon-btn panel-toggle', 'aria-label': 'Side panel', onclick: onClick }, icon('panel'));
    toggles.set(b, c.key);
    const on = isOpen() && c.key === key;
    b.classList.toggle('on', on);
    b.title = on ? 'Hide the side panel' : 'Show the side panel';
    return b;
  }

  // Follow the pane in use. Its own panel state comes with it: when that
  // opens or closes the panel, it slides in or out where it was mounted,
  // without redrawing the panes (that would lose their scroll and focus).
  function follow(next, quiet = false) {
    if (next === key) { render(); return; }
    const was = isOpen();
    allViews().forEach(([, v]) => { v.stop(); v.reset(); });
    key = next;
    if (!quiet && box && isOpen() !== was) slider.place(box);
    render();
  }

  resizer.addEventListener('mousedown', (e) => {
    e.preventDefault();
    const z = window.agentdeskZoom || 1;
    const box = root.parentElement;
    drag('resizing', (ev) => {
      const right = box.getBoundingClientRect().right / z;
      const most = Math.min(WIDTH_MAX, box.clientWidth - MAIN_MIN);
      prefs = { ...prefs, width: Math.round(Math.max(WIDTH_MIN, Math.min(most, right - ev.clientX / z))) };
      box.style.setProperty('--cpanel-width', `${prefs.width}px`);
    }, () => save({}));
  });

  // Shares as they are now, for the divider after view i to move.
  function resizeTo(i, at) {
    const l = layout();
    if (l.solo || l.views.length < 2) return null;
    const sizes = L.dragSizes(l.sizes, i, at);
    l.views.forEach((id, j) => setVar(cellFor(id).cell, '--share', String(sizes[j])));
    return { ...l, sizes };
  }

  // A divider moves the line between the views beside it; the shares are saved.
  function dragDivider(i, e) {
    e.preventDefault();
    const l = layout();
    const rows = rowsNow(l);
    const d = dividers[i].getBoundingClientRect();
    const grab = rows ? e.clientY - d.top : e.clientX - d.left;
    let last = null;
    dividers[i].classList.add('dragging');
    drag(rows ? 'resizing-rows' : 'resizing', (ev) => {
      const rects = l.views.map((id) => cellFor(id).cell.getBoundingClientRect());
      const room = rects.reduce((s, r) => s + (rows ? r.height : r.width), 0);
      if (room <= 0) return;
      const start = rows ? rects[0].top : rects[0].left;
      const line = rows ? d.height : d.width;
      last = resizeTo(i, ((rows ? ev.clientY : ev.clientX) - grab - start - i * line) / room) ?? last;
    }, () => {
      dividers[i].classList.remove('dragging');
      if (last) keep({ ...last, open: prefs.layouts[key]?.open ?? false });
    });
  }

  function stepDivider(i, delta) {
    const l = layout();
    const before = l.sizes.slice(0, i + 1).reduce((a, b) => a + b, 0);
    const next = resizeTo(i, before + delta * KEY_STEP);
    if (next) keep({ ...next, open: prefs.layouts[key]?.open ?? false });
  }

  const slider = createPanelSlide(root, { isOpen, width: () => prefs.width });
  let box = null; // the panes it was last put beside

  // Put the panel beside the panes in into (or take it away when closed),
  // following the chat with key activeKey.
  function mount(into, activeKey) {
    box = into;
    if (activeKey !== key) follow(activeKey, true);
    into.style.setProperty('--cpanel-width', `${prefs.width}px`);
    slider.place(into);
    render();
  }

  // The Mac app's View menu: show or hide the browser, or pick in it.
  function browserAction(action) {
    if (!available().includes('browser')) return;
    if (action === 'toggle' && isOpen() && L.shows(layout(), 'browser')) { setOpen(false); return; }
    setOpen(true, 'browser');
    if (action === 'pick') fixed.browser.pick();
  }

  function rexAction() {
    if (!available().includes('rex')) return;
    if (isOpen() && L.shows(layout(), 'rex')) { setOpen(false); return; }
    setOpen(true, 'rex');
  }

  return {
    isOpen, setOpen, follow, mount, browserAction, rexAction,
    // The header button that shows or hides it for a chat.
    toggle: toggleFor,
    stop: () => allViews().forEach(([, v]) => v.stop()),
  };
}
