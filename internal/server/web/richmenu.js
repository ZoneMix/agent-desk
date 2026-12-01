// A menu with checks, shortcut digits, one-line descriptions, group
// headers, and one level of side submenu (used for model and effort, and
// permission mode).
// Keys: up and down, enter, esc, digits for shortcuts, right opens the
// submenu and left closes it. Hovering a submenu row opens it too.
import { paint } from './brand.js';
import { h, icon } from './dom.js';
import { closeMenus, isPhone, place, rectOf, track, viewport } from './menus.js';

const EDGE = 8;
const GAP = 6;

// item: { label, desc, detail, shortcut, checked, danger, disabled, hx,
//   pick(), submenu() -> items } or { divider: true } or { note: 'muted text' }
//   or { header: 'Group name', mark: node, hx }.
// A disabled row still shows (its desc says why) but cannot be picked. hx (a
// harness id) colours the row's check and, when checked, tints it.
const header = (it) => {
  const el = h('div', { class: 'rm-head', role: 'presentation' }, it.mark ?? null, h('span', {}, it.header));
  return it.hx ? paint(el, it.hx) : el;
};
function buildList(items, { onPick: pickRow, onHover }) {
  const onPick = (it, node) => { if (!it.disabled) pickRow(it, node); };
  const el = h('div', { class: 'rm-list', role: 'menu' });
  const rows = [];
  let active = -1;
  const setActive = (i) => {
    active = i;
    rows.forEach((r, j) => r.node.classList.toggle('active', j === i));
  };
  for (const it of items) {
    if (it.divider) { el.append(h('div', { class: 'menu-divider' })); continue; }
    if (it.note) { el.append(h('p', { class: 'rm-note' }, it.note)); continue; }
    if (it.header) { el.append(header(it)); continue; }
    const i = rows.length;
    const node = h('button', {
      type: 'button', role: 'menuitem', 'aria-disabled': it.disabled ? 'true' : null,
      class: `rm-item${it.submenu ? ' has-sub' : ''}${it.checked ? ' checked' : ''}${it.danger ? ' danger' : ''}${it.disabled ? ' disabled' : ''}`,
      onmouseenter: () => { setActive(i); onHover(it, node); },
      onclick: () => onPick(it, node),
    },
    h('span', { class: 'rm-main' }, h('span', { class: 'rm-label' }, it.label), it.desc ? h('span', { class: 'rm-desc' }, it.desc) : null),
    it.detail ? h('span', { class: 'rm-detail' }, it.detail) : null,
    it.checked ? icon('check', 'icon tiny rm-check') : null,
    it.shortcut ? h('span', { class: 'rm-key' }, it.shortcut) : null,
    it.submenu ? icon('chev', 'icon tiny rm-chev') : null);
    if (it.hx) paint(node, it.hx);
    rows.push({ it, node });
    el.append(node);
  }
  return {
    el, rows, pick: onPick,
    active: () => rows[active] ?? null,
    setActive,
    // Keys move the active row into view when the list scrolls (a short window).
    move: (d) => {
      setActive(rows.length ? (active + d + rows.length) % rows.length : -1);
      rows[active]?.node.scrollIntoView({ block: 'nearest' });
    },
    firstChecked: () => Math.max(0, rows.findIndex((r) => r.it.checked)),
  };
}

// Beside the main menu, flipped left when there is no room on the right,
// and below its row on a phone or when neither side fits.
function placeSub(sub, row, main) {
  const { vw, vh } = viewport();
  const m = rectOf(main);
  const r = rectOf(row);
  const w = sub.offsetWidth;
  const ht = sub.offsetHeight;
  let left;
  let top = r.top - GAP;
  if (!isPhone() && m.right + GAP + w <= vw - EDGE) left = m.right + GAP;
  else if (!isPhone() && m.left - GAP - w >= EDGE) left = m.left - GAP - w;
  else {
    left = Math.min(Math.max(EDGE, m.left), vw - w - EDGE);
    top = r.bottom + 4 + ht <= vh - EDGE ? r.bottom + 4 : r.top - 4 - ht;
  }
  sub.style.left = `${Math.max(EDGE, left)}px`;
  sub.style.top = `${Math.max(EDGE, Math.min(top, vh - ht - EDGE))}px`;
}

// hx (a harness id) gives the menu and its submenu that harness's colour.
export function richMenu(anchor, items, { above = false, align = 'left', label = 'Menu', hx = null } = {}) {
  const root = h('div', { class: 'rm-root' });
  if (hx) paint(root, hx);
  const main = h('div', { class: 'popover rm', tabindex: '-1', 'aria-label': label });
  let sub = null; // { el, list, owner }
  let inSub = false;

  const done = (it) => { if (it.disabled) return; closeMenus(); it.pick?.(); };
  const closeSub = () => { sub?.el.remove(); sub = null; inSub = false; main.focus(); };
  const openSub = (it, row, focus) => {
    if (sub?.owner !== it) {
      sub?.el.remove();
      const list = buildList(it.submenu(), { onPick: done, onHover: () => {} });
      const el = h('div', { class: 'popover rm rm-sub', tabindex: '-1' }, list.el);
      root.append(el);
      placeSub(el, row, main);
      list.setActive(list.firstChecked());
      sub = { el, list, owner: it };
    }
    inSub = focus;
    if (focus) sub.el.focus();
  };
  const mainList = buildList(items, {
    onPick: (it, row) => (it.submenu ? openSub(it, row, true) : done(it)),
    onHover: (it, row) => { if (it.submenu) openSub(it, row, false); else if (sub) closeSub(); },
  });
  main.append(mainList.el);
  root.append(main);

  root.addEventListener('keydown', (e) => {
    // Keys typed in an open menu are the menu's: a digit picks a model here
    // and must never also reach the chat behind (where it would answer).
    e.stopPropagation();
    const list = inSub && sub ? sub.list : mainList;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); list.move(e.key === 'ArrowDown' ? 1 : -1); return; }
    if (e.key === 'Enter') {
      e.preventDefault();
      const r = list.active();
      if (!r) return;
      if (r.it.submenu) openSub(r.it, r.node, true); else done(r.it);
      return;
    }
    if (e.key === 'ArrowRight' && !inSub) {
      const r = mainList.active()?.it.submenu ? mainList.active() : mainList.rows.find((x) => x.it.submenu);
      if (r) { e.preventDefault(); mainList.setActive(mainList.rows.indexOf(r)); openSub(r.it, r.node, true); }
      return;
    }
    if (e.key === 'ArrowLeft' && sub) { e.preventDefault(); closeSub(); return; }
    if (/^[1-9]$/.test(e.key) && !inSub) {
      const r = mainList.rows.find((x) => x.it.shortcut === e.key);
      if (r) { e.preventDefault(); done(r.it); }
    }
  });

  track(root, { onEscape: () => { if (!sub) return false; closeSub(); return true; } });
  place(main, anchor, { align, above });
  mainList.setActive(mainList.firstChecked());
  main.focus();
  return root;
}
