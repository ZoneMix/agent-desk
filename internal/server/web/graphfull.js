// The graph in full screen: the Graph tab's own element moves into a layer
// over the whole window (so pan and zoom carry over), and a node's chat can
// open there in floating panels: dragged by the bar, resized from the
// corner, the last one used on top. Esc closes the top panel, then leaves.
import { h, icon } from './dom.js';
import { isPhone } from './menus.js';
import { createPane } from './pane.js';
import { editInline, editingIn, renameChat } from './rename.js';

const PANEL_W = 520;
const PANEL_H = 620;
const CASCADE = 28;
const EDGE = 12;

// opts: title(), paneHost, onChange() (the route), onPanels() (highlights)
export function createFullScreen(opts) {
  const titleEl = h('span', { class: 'gf-title' });
  const body = h('div', { class: 'gf-body' });
  const layer = h('div', { class: 'graph-full', role: 'dialog', 'aria-label': 'Graph, full screen' },
    h('div', { class: 'gf-head' }, icon('graph', 'icon tiny'), titleEl, h('span', { class: 'spacer' }),
      h('span', { class: 'gf-hint' }, 'Drag to move, ctrl or cmd and scroll to zoom'),
      h('button', { type: 'button', class: 'btn small', title: 'Leave full screen (esc)', onclick: () => exit() }, icon('minimize', 'icon tiny'), 'Exit full screen')),
    body);
  let graphRoot = null;
  let spot = null; // where the graph goes back to
  let panels = []; // { id, key, el, pane, pill, title }
  let top = 10;

  const active = () => Boolean(spot);
  const zoom = () => window.agentdeskZoom || 1;

  function enter(root) {
    if (active()) return;
    graphRoot = root;
    spot = document.createComment('graph');
    if (root.parentNode) root.replaceWith(spot);
    body.append(root);
    titleEl.textContent = opts.title();
    document.body.append(layer);
    window.addEventListener('keydown', onKey, true);
    opts.onChange();
  }

  function exit() {
    if (!active()) return;
    panels.forEach((p) => p.pane.destroy());
    panels = [];
    // Back where it was; if that spot is gone, the tab puts it back itself.
    if (spot.parentNode) spot.replaceWith(graphRoot); else graphRoot.remove();
    spot = null;
    layer.remove();
    window.removeEventListener('keydown', onKey, true);
    opts.onPanels();
    opts.onChange();
  }

  function front(panel) {
    top += 1;
    panel.el.style.zIndex = String(top);
    panels = [...panels.filter((p) => p !== panel), panel];
  }

  function close(panel) {
    panel.pane.destroy();
    panel.el.remove();
    panels = panels.filter((p) => p !== panel);
    opts.onPanels();
    opts.onChange();
  }

  // Drag a panel by its bar; positions are in page pixels.
  function dragBy(panel, e) {
    if (e.button !== 0 || e.target.closest('button') || isPhone()) return;
    e.preventDefault();
    const start = { x: e.clientX, y: e.clientY, left: panel.el.offsetLeft, top: panel.el.offsetTop };
    const move = (ev) => {
      const maxL = layer.clientWidth - 80;
      const maxT = layer.clientHeight - 40;
      panel.el.style.left = `${Math.max(-panel.el.offsetWidth + 80, Math.min(maxL, start.left + (ev.clientX - start.x) / zoom()))}px`;
      panel.el.style.top = `${Math.max(0, Math.min(maxT, start.top + (ev.clientY - start.y) / zoom()))}px`;
    };
    const up = () => { document.removeEventListener('pointermove', move); document.removeEventListener('pointerup', up); };
    document.addEventListener('pointermove', move);
    document.addEventListener('pointerup', up);
  }

  // Open (or raise) the chat of node id, whose agent has chat key `key`.
  function open(id, key, label, placeholder) {
    const have = panels.find((p) => p.id === id);
    if (have) { front(have); have.pane.focus(); return; }
    const pill = h('span', { class: 'gp-state' });
    // Double-click the name to rename the chat (a thread's own name too).
    const title = h('span', { class: 'gp-title', title: `${label}\nDouble-click to rename` }, label);
    title.addEventListener('dblclick', () => editInline(title, title.textContent, (v) => renameChat(panel.key, v)));
    const bar = h('div', { class: 'gp-bar' }, title, pill,
      h('button', { type: 'button', class: 'icon-btn', title: 'Close (esc)', 'aria-label': 'Close', onclick: () => close(panel) }, icon('close', 'icon tiny')));
    const host = { ...opts.paneHost, focusPane: (p) => { front(panel); opts.paneHost.focusPane(p); } };
    const pane = createPane(host, { header: false, embedded: true, placeholder, name: label });
    const el = h('section', { class: 'gpanel' }, bar, pane.root);
    const panel = { id, key, el, pane, pill, title };
    const w = Math.min(PANEL_W, layer.clientWidth - 2 * EDGE);
    const ht = Math.min(PANEL_H, layer.clientHeight - 2 * EDGE - 40);
    const n = panels.length;
    el.style.width = `${w}px`;
    el.style.height = `${ht}px`;
    el.style.left = `${Math.max(EDGE, layer.clientWidth - w - EDGE - 40 - n * CASCADE)}px`;
    el.style.top = `${Math.max(EDGE + 40, 56 + n * CASCADE)}px`;
    bar.addEventListener('pointerdown', (e) => { front(panel); dragBy(panel, e); });
    el.addEventListener('pointerdown', () => front(panel));
    layer.append(el);
    panels = [...panels, panel];
    front(panel);
    pane.show(key);
    pane.focus();
    opts.onPanels();
    opts.onChange();
  }

  // Esc closes the top panel, then leaves full screen. Menus, dialogs and
  // the lightbox handle their own esc first.
  function onKey(e) {
    if (e.key !== 'Escape' || document.querySelector('.popover, .lightbox, dialog[open], .inline-edit') || e.target?.closest?.('.tv, .pc-free-input')) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    if (panels.length) close(panels[panels.length - 1]);
    else exit();
  }

  return {
    enter, exit, open, active,
    toggle: (root) => (active() ? exit() : enter(root)),
    openIds: () => panels.map((p) => p.id),
    isOpen: (id) => panels.some((p) => p.id === id),
    panes: () => panels.map((p) => p.pane),
    // A panel follows its node's chat (a restart gives a new key).
    // labelOf(id) is the node's current name.
    update: (keyOf, stateOf, labelOf) => {
      titleEl.textContent = opts.title();
      for (const p of panels) {
        const label = labelOf?.(p.id);
        if (label && !editingIn(p.title)) p.title.textContent = label;
        const key = keyOf(p.id);
        if (key && key !== p.key) { p.key = key; p.pane.show(key); } else p.pane.update();
        const s = stateOf(p.id);
        p.pill.className = `gp-state chip-state tone-${s.tone}`;
        p.pill.textContent = s.label;
      }
    },
    chatChanged: (key, delta) => panels.forEach((p) => p.pane.chatChanged(key, delta)),
  };
}
