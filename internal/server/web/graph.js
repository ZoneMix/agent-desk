// The Graph tab: the orchestrator (HEAD) and its threads as cards on a
// canvas you pan and zoom, with one SVG layer of curved edges underneath.
// It can fill the window, where a card opens its chat in a floating panel.
import { bypassTag } from './bypass.js';
import { modelName } from './choices.js';
import { harnessMark } from './brand.js';
import { h, icon, svgEl, toast } from './dom.js';
import { createFullScreen } from './graphfull.js';
import { CARD_H, CARD_W, HEAD, edgePath, layoutGraph } from './graphlayout.js';
import { createViewport } from './graphview.js';
import { isTextField } from './pane.js';
import { titleOf } from './rename.js';
import { agentName, orchestratorInfo, stateInfo } from './threadstate.js';

const ARROW_ID = 'graph-arrow';

function edgeLayer(g, byId, threads) {
  const svg = svgEl('svg', { class: 'graph-edges', width: g.width, height: g.height, viewBox: `0 0 ${g.width} ${g.height}`, 'aria-hidden': 'true' });
  const marker = svgEl('marker', { id: ARROW_ID, viewBox: '0 0 10 10', refX: 9, refY: 5, markerWidth: 7, markerHeight: 7, orient: 'auto-start-reverse' });
  marker.append(svgEl('path', { d: 'M0 1L10 5L0 9z', class: 'graph-arrow-head' }));
  const defs = svgEl('defs', {});
  defs.append(marker);
  svg.append(defs);
  for (const e of g.edges) {
    const a = byId.get(e.from);
    const b = byId.get(e.to);
    if (!a || !b) continue;
    const to = threads.find((t) => t.id === e.to);
    const live = to && (to.state === 'working' || to.state === 'starting');
    const attrs = { d: edgePath(a, b), class: `graph-edge ${e.kind}${live ? ' live' : ''}` };
    if (e.kind === 'after') attrs['marker-end'] = `url(#${ARROW_ID})`;
    svg.append(svgEl('path', attrs));
  }
  return svg;
}

function card({ kind, tone, chip, title, agent, model, unblocks, finished, note, bypass, selected, open, onOpen, hint }) {
  const el = h('button', { type: 'button', class: `gnode tone-${tone}${selected ? ' selected' : ''}${open ? ' has-panel' : ''}`, title: hint || title, onclick: onOpen },
    h('div', { class: 'gnode-top' }, h('span', { class: 'gnode-kinds' }, h('span', { class: 'gnode-kind' }, kind), bypass ? bypassTag() : null), h('span', { class: `chip-state tone-${tone}` }, chip)),
    h('div', { class: 'gnode-title' }, title),
    h('div', { class: 'gnode-foot' }, harnessMark(agent, 'meta-mark'), h('span', { class: 'gnode-model' }, model ? modelName(model) : agentName(agent)),
      unblocks > 0 ? h('span', { class: `gnode-unblocks${finished ? ' muted' : ''}` }, `unblocks ${unblocks}`) : null,
      note ? h('span', { class: 'gnode-note' }, note) : null));
  el.style.width = `${CARD_W}px`;
  el.style.height = `${CARD_H}px`;
  return el;
}

// Resolved threads stay on the graph only while a shown thread hangs from them.
function shownThreads(threads, withResolved) {
  if (withResolved) return threads;
  const keep = new Set(threads.filter((t) => t.state !== 'resolved').map((t) => t.id));
  let grew = true;
  while (grew) {
    grew = false;
    for (const t of threads) {
      if (!keep.has(t.id)) continue;
      for (const id of [t.parent, ...(t.after ?? [])]) {
        if (id && !keep.has(id) && threads.some((x) => x.id === id)) { keep.add(id); grew = true; }
      }
    }
  }
  return threads.filter((t) => keep.has(t.id));
}

// ctx: project(), chat(key), openThread(id), focusOrchestrator(), selected(),
//   paneHost (for chat panels), changed() (the route moved)
export function createGraphTab(ctx) {
  const view = createViewport();
  const canvas = h('div', { class: 'graph-canvas' });
  view.content.append(canvas);
  const resolvedBtn = h('button', { type: 'button', class: 'chip small', onclick: () => { withResolved = !withResolved; render(); } });
  const fullBtn = h('button', { type: 'button', class: 'chip small', onclick: () => toggleFull() });
  const legend = h('div', { class: 'graph-legend' },
    h('span', { class: 'legend-item' }, h('span', { class: 'legend-line tree' }), 'started by'),
    h('span', { class: 'legend-item' }, h('span', { class: 'legend-line after' }), 'waits for'),
    h('span', { class: 'spacer' }), resolvedBtn, fullBtn);
  const root = h('div', { class: 'graph-tab' }, legend, view.root);
  let withResolved = false;
  let fittedFor = null; // the project the view was last fitted to
  let pending = null; // a full-screen route waiting for the project to load

  const full = createFullScreen({
    title: () => ctx.project()?.name ?? 'Graph',
    paneHost: ctx.paneHost,
    onChange: () => { renderFullBtn(); ctx.changed(); },
    onPanels: () => render(),
  });
  const toggleFull = () => { full.toggle(root); render(); };

  function renderFullBtn() {
    const on = full.active();
    fullBtn.hidden = on; // the full-screen bar has its own exit
    fullBtn.title = on ? 'Leave full screen (esc)' : 'Full screen (f)';
    fullBtn.replaceChildren(icon(on ? 'minimize' : 'maximize', 'icon tiny'), on ? 'Exit' : 'Full screen');
  }

  // In full screen a card opens its chat in a panel; otherwise the thread
  // opens in the Threads tab, and HEAD focuses the orchestrator.
  function openNode(p, id) {
    if (!full.active()) {
      if (id === HEAD) ctx.focusOrchestrator(); else ctx.openThread(id);
      return;
    }
    const t = id === HEAD ? null : p.threads.find((x) => x.id === id);
    const key = id === HEAD ? p.orchestrator : t?.key;
    if (!key) { toast(id === HEAD ? 'The orchestrator is not running.' : 'This thread has no running agent yet.', 'error'); return; }
    full.open(id, key, id === HEAD ? `${p.name} orchestrator` : t.title, id === HEAD ? 'Message the orchestrator' : 'Steer this thread');
  }

  function render() {
    const p = ctx.project();
    if (!p) { canvas.replaceChildren(); return; }
    if (pending) { const r = pending; pending = null; restoreNow(p, r); }
    const threads = shownThreads(p.threads, withResolved);
    const resolved = p.threads.filter((t) => t.state === 'resolved').length;
    const hidden = p.threads.length - threads.length;
    resolvedBtn.hidden = resolved === 0;
    resolvedBtn.title = withResolved ? 'Hide resolved threads' : `Show ${hidden} resolved thread${hidden === 1 ? '' : 's'}`;
    resolvedBtn.replaceChildren(icon(withResolved ? 'check' : 'resolve', 'icon tiny'), `Resolved ${resolved}`);
    resolvedBtn.classList.toggle('on', withResolved);
    renderFullBtn();
    const g = layoutGraph(threads);
    const byId = new Map(g.nodes.map((n) => [n.id, n]));
    const orch = p.orchestrator ? ctx.chat(p.orchestrator) : null;
    const openId = ctx.selected();
    const open = p.threads.filter((t) => t.state !== 'resolved').length;
    const cards = g.nodes.map((n) => {
      let el;
      if (n.id === HEAD) {
        const s = orchestratorInfo(p, orch);
        el = card({
          kind: 'HEAD', tone: s.tone, chip: s.label, title: p.name, agent: orch?.agent ?? 'claude', model: orch?.model, open: full.isOpen(HEAD),
          note: `${open} open`, onOpen: () => openNode(p, HEAD), hint: `Orchestrator, ${open} open thread${open === 1 ? '' : 's'}`,
        });
        el.classList.add('head');
      } else {
        const t = threads.find((x) => x.id === n.id);
        const s = stateInfo(t);
        el = card({
          kind: 'THREAD', tone: s.tone, chip: s.label, title: t.title, agent: t.agent, model: t.model, bypass: t.bypass, open: full.isOpen(t.id),
          unblocks: t.unblocks, finished: s.group === 'done' || s.group === 'resolved', selected: t.id === openId, onOpen: () => openNode(p, t.id),
        });
      }
      el.style.left = `${n.x}px`;
      el.style.top = `${n.y}px`;
      return el;
    });
    canvas.style.width = `${g.width}px`;
    canvas.style.height = `${g.height}px`;
    canvas.replaceChildren(edgeLayer(g, byId, threads), ...cards);
    view.setSize(g.width, g.height);
    if (fittedFor !== p.id && view.fit()) fittedFor = p.id;
    full.update((id) => (id === HEAD ? p.orchestrator : p.threads.find((x) => x.id === id)?.key),
      (id) => (id === HEAD ? orchestratorInfo(p, orch) : stateInfo(p.threads.find((x) => x.id === id) ?? { state: 'stopped' })),
      (id) => (id === HEAD ? (orch ? titleOf(orch) : null) : p.threads.find((x) => x.id === id)?.title));
  }

  function restoreNow(p, r) {
    if (!full.active()) full.enter(root);
    for (const id of r.open ?? []) openNode(p, id);
  }

  // A view that had no size yet (the panel was hidden) fits once it has one.
  new ResizeObserver(() => { const p = ctx.project(); if (p && fittedFor !== p.id && view.fit()) fittedFor = p.id; }).observe(view.root);

  // f toggles full screen while the graph has the keyboard.
  root.addEventListener('keydown', (e) => {
    if (e.key !== 'f' || e.metaKey || e.ctrlKey || e.altKey || isTextField(e.target)) return;
    e.preventDefault();
    toggleFull();
  });

  return {
    root, render,
    isFull: () => full.active(),
    enterFull: () => { if (!full.active()) toggleFull(); },
    exitFull: () => full.exit(),
    panes: () => full.panes(),
    chatChanged: (key, delta) => full.chatChanged(key, delta),
    route: () => (full.active() ? { open: full.openIds() } : null),
    // From the URL: full screen with these panels, once the project loads.
    restore: (r) => { pending = r; render(); },
    waiting: () => pending !== null,
    project: () => { fittedFor = null; },
  };
}
