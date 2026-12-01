// The pieces of a chat's side panel (see chatpanel.js): a view's kind tabs,
// the cell a view sits in (its own bar, then the view), the dividers
// between cells, and the small DOM chores that keep redraws from moving
// nodes (and the keyboard focus) when nothing changed.
import { h, icon } from './dom.js';
import { kindOf } from './panellayout.js';

export const VIEW_LABELS = { rex: ['desktop', 'Rex'], terminal: ['terminal', 'Terminal'], diff: ['diff', 'Diff'], browser: ['globe', 'Browser'], helpers: ['helpers', 'Helpers'], tasks: ['tasks', 'Tasks'], requests: ['todo', 'Requests'] };

// Set a style variable only when it changes (each change wakes the
// browser's slot check).
export function setVar(el, name, value) {
  if (el.style.getPropertyValue(name) !== value) el.style.setProperty(name, value);
}

// Put nodes in parent, in order, only if they aren't already.
export function syncChildren(parent, nodes) {
  const now = parent.children;
  if (now.length === nodes.length && nodes.every((n, i) => now[i] === n)) return false;
  parent.replaceChildren(...nodes);
  return true;
}

// Run move(ev) from a mousedown until the button comes up, with cls on the
// page meanwhile (its cursor, no text selection), then done().
export function drag(cls, move, done) {
  document.documentElement.classList.add(cls);
  const up = () => {
    document.documentElement.classList.remove(cls);
    done();
    document.removeEventListener('mousemove', move);
    document.removeEventListener('mouseup', up);
  };
  document.addEventListener('mousemove', move);
  document.addEventListener('mouseup', up);
}

// The kind tabs of view id: one per kind the chat has, the shown one on.
// name(kind) is its label; compact tabs show only the icon unless on, and
// the shown one, clicked, calls onMenu(itself) to offer the others (a
// narrow view shows no others).
export function drawTabs(bar, { id, have, name, compact, onPick, onMenu = null }) {
  const current = kindOf(id);
  const sig = `${id}|${have.join(',')}|${compact}|${have.map(name).join(',')}`;
  if (bar.dataset.sig === sig) return;
  bar.dataset.sig = sig;
  bar.replaceChildren(...have.map((k) => {
    const on = k === current;
    const label = name(k);
    return h('button', {
      type: 'button', class: `tab${on ? ' on' : ''}`, role: 'tab', 'aria-selected': String(on), title: label, 'aria-label': label,
      'aria-haspopup': on && onMenu ? 'menu' : null,
      onclick: (e) => (on ? onMenu?.(e.currentTarget) : onPick(k)),
    }, icon(VIEW_LABELS[k][0], 'icon tiny'), compact && !on ? null : h('span', { class: 'tab-label' }, label));
  }));
}

// The cell for view id: its bar (kind tabs, the view's own buttons, show it
// alone, close it), then the view.
export function createCell(id, { onSolo, onClose }) {
  const tabs = h('div', { class: 'tabs', role: 'tablist' });
  const actions = h('span', { class: 'panel-actions' });
  const soloBtn = h('button', { type: 'button', class: 'icon-btn pv-btn', onclick: () => onSolo(id) }, icon('maximize'));
  const closeBtn = h('button', { type: 'button', class: 'icon-btn pv-btn', onclick: () => onClose(id) }, icon('close'));
  const bar = h('div', { class: 'pv-bar' }, tabs, h('span', { class: 'spacer' }), actions, soloBtn, closeBtn);
  const body = h('div', { class: 'pv-body' });
  const cell = h('section', { class: 'pv', 'data-view': id }, bar, body);
  return { id, cell, bar, tabs, actions, soloBtn, closeBtn, body };
}

// Name a cell's buttons after the view in it.
export function labelCell(c, name, terminal) {
  const solo = `Show ${name} alone`;
  const shut = terminal ? `Close ${name} and its shell` : `Close ${name}`;
  for (const [b, t] of [[c.soloBtn, solo], [c.closeBtn, shut]]) {
    if (b.title !== t) { b.title = t; b.setAttribute('aria-label', t); }
  }
  c.tabs.setAttribute('aria-label', `${name}: what it shows`);
}

// The divider after cell i: drag it, or move it with the arrow keys.
// onDrag(i, event) starts a drag; onStep(i, delta) moves it a step.
export function createDivider(i, { onDrag, onStep }) {
  const d = h('div', { class: 'pv-divider', role: 'separator', tabindex: '0', title: 'Drag to resize', 'aria-label': 'Resize the views beside this line' });
  d.addEventListener('mousedown', (e) => onDrag(i, e));
  d.addEventListener('keydown', (e) => {
    const back = e.key === 'ArrowUp' || e.key === 'ArrowLeft';
    const ahead = e.key === 'ArrowDown' || e.key === 'ArrowRight';
    if (!back && !ahead) return;
    e.preventDefault();
    onStep(i, back ? -1 : 1);
  });
  return d;
}
