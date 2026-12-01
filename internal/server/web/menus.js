// Pop-over menus anchored to a button, and the command palette. One menu
// is open at a time; it closes on an outside click or esc.
import { h, icon } from './dom.js';

let open = null;
let hooks = {};

// Clicking the button that opened a menu closes it. The press closes the
// menu, so the click that follows must not open it again. Buttons are
// redrawn by live updates, so they are matched by what they are, not by node.
const TOGGLE_MS = 600;
let lastClick = null; // the latest button click, { scope, sig, at }
let openedBy = null; // the click that opened the open menu
let swallow = null; // a press that just closed its own menu

function buttonOf(target) {
  const b = target?.closest?.('button');
  if (!b) return null;
  return { scope: b.closest('.pane') ?? document.body, sig: `${b.className}|${b.getAttribute('title') ?? ''}|${b.textContent}` };
}
const sameButton = (a, b) => !!a && !!b && a.scope === b.scope && a.sig === b.sig;
const recent = (x) => !!x && Date.now() - x.at < TOGGLE_MS;

export function closeMenus() {
  const done = hooks.onClose;
  if (open) leave(open);
  open = null;
  openedBy = null;
  hooks = {};
  done?.();
}

document.addEventListener('click', (e) => {
  const b = buttonOf(e.target);
  if (recent(swallow) && sameButton(b, swallow)) {
    e.stopPropagation();
    e.preventDefault();
  }
  swallow = null;
  lastClick = b ? { ...b, at: Date.now() } : null;
}, true);

document.addEventListener('mousedown', (e) => {
  if (!open || open.contains(e.target)) return;
  const b = buttonOf(e.target);
  if (sameButton(b, openedBy)) swallow = { ...b, at: Date.now() };
  closeMenus();
});
document.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape' || !open) return;
  e.stopPropagation();
  if (hooks.onEscape?.()) return; // the menu handled it (it closed a submenu)
  closeMenus();
}, true);

// A closing menu fades out, then goes. With no animation to wait for
// (reduced motion, terminal-browser) it goes at once.
function leave(el) {
  el.classList.add('leaving');
  const anims = el.getAnimations?.() ?? [];
  if (!anims.length) { el.remove(); return; }
  Promise.all(anims.map((a) => a.finished)).then(() => el.remove(), () => el.remove());
}

// Make el the open menu. opts: onClose(), onEscape() returning true when
// the menu dealt with esc itself.
export function track(el, opts = {}) {
  closeMenus();
  document.getElementById('popover-root').append(el);
  open = el;
  hooks = opts;
  openedBy = recent(lastClick) ? lastClick : null;
}

// Positions are in the page's own (zoomed) pixels; see fitDensity in app.js.
export function viewport() {
  const z = window.agentdeskZoom || 1;
  return { z, vw: innerWidth / z, vh: innerHeight / z };
}

export function rectOf(el) {
  const { z } = viewport();
  const r = el.getBoundingClientRect();
  return { left: r.left / z, right: r.right / z, top: r.top / z, bottom: r.bottom / z, width: r.width / z, height: r.height / z };
}

export const isPhone = () => document.documentElement.classList.contains('phone');

// Place a pop-over under (or above) its anchor, inside the window.
export function place(pop, anchor, { align = 'left', above = false } = {}) {
  const { vw, vh } = viewport();
  const r = rectOf(anchor);
  const pw = pop.offsetWidth;
  const left = align === 'right' ? r.right - pw : r.left;
  pop.style.left = `${Math.max(8, Math.min(left, vw - pw - 8))}px`;
  pop.classList.toggle('above', above); // it drops in from the side its anchor is on
  if (above) pop.style.bottom = `${vh - r.top + 6}px`;
  else pop.style.top = `${r.bottom + 6}px`;
}

// items: [{ label, detail, value, checked, danger, mark() }] or { divider: true }
// Labels sit flush left; a menu with checks keeps a column for them on the
// right, and one without has none.
export function popover(anchor, items, onPick, { title, filter = false, align = 'left', above = false } = {}) {
  closeMenus();
  const checks = items.some((it) => it.checked);
  const list = h('div', { class: `menu-list${checks ? ' has-checks' : ''}` });
  const input = filter ? h('input', { class: 'menu-filter', placeholder: 'Filter', spellcheck: 'false' }) : null;
  let active = 0;
  const visible = () => {
    const f = (input?.value ?? '').toLowerCase();
    return items.filter((it) => it.divider ? !f : `${it.label} ${it.detail ?? ''}`.toLowerCase().includes(f));
  };
  const render = () => {
    const vis = visible();
    const pickable = vis.filter((it) => !it.divider);
    active = Math.min(active, Math.max(0, pickable.length - 1));
    list.replaceChildren(...vis.map((it) => {
      if (it.divider) return h('div', { class: 'menu-divider' });
      const idx = pickable.indexOf(it);
      return h('button', {
        type: 'button', class: `menu-item${idx === active ? ' active' : ''}${it.danger ? ' danger' : ''}`,
        // Hover only moves the highlight: rebuilding the items under the
        // pointer would swap the button between press and release, and the
        // click would never land.
        onmouseenter: () => setActive(idx),
        onclick: () => { closeMenus(); onPick(it); },
      },
      it.mark ? it.mark() : null, // a leading mark: a project's icon, a chat's agent
      h('span', { class: 'menu-label' }, it.label),
      h('span', { class: 'menu-detail' }, it.detail ?? ''),
      checks ? h('span', { class: 'menu-check' }, it.checked ? icon('check', 'icon tiny') : '') : null);
    }));
    if (!pickable.length) list.append(h('div', { class: 'menu-empty' }, 'Nothing matches.'));
  };
  const setActive = (idx) => {
    active = idx;
    list.querySelectorAll('.menu-item').forEach((b, i) => b.classList.toggle('active', i === idx));
  };
  const pop = h('div', { class: 'popover', tabindex: '-1' }, title ? h('div', { class: 'menu-title' }, title) : null, input, list);
  pop.addEventListener('keydown', (e) => {
    const pickable = visible().filter((it) => !it.divider);
    if (e.key === 'ArrowDown') { setActive((active + 1) % Math.max(1, pickable.length)); e.preventDefault(); }
    if (e.key === 'ArrowUp') { setActive((active - 1 + pickable.length) % Math.max(1, pickable.length)); e.preventDefault(); }
    if (e.key === 'Enter' && pickable[active]) { e.preventDefault(); closeMenus(); onPick(pickable[active]); }
  });
  input?.addEventListener('input', () => { active = 0; render(); });
  render();
  track(pop);
  place(pop, anchor, { align, above });
  (input ?? pop).focus();
  return pop;
}

// The command palette: a centered filterable list.
export function palette(items, onPick) {
  closeMenus();
  const anchor = h('div', { class: 'palette-anchor' });
  document.body.append(anchor);
  const pop = popover(anchor, items, onPick, { filter: true, title: 'Go to' });
  pop.classList.add('palette');
  anchor.remove();
  return pop;
}
