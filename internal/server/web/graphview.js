// Pan and zoom for the graph canvas. Drag (anywhere) or scroll to pan;
// ctrl or cmd with the wheel, or a trackpad pinch, zooms around the
// pointer. A drag never counts as a click on the card under it.
import { h, icon } from './dom.js';

const MIN = 0.3;
const MAX = 2.5;
const STEP = 1.2;
const MARGIN = 24;
const DRAG_PX = 4;
const WHEEL_ZOOM = 0.01;

const clamp = (s) => Math.max(MIN, Math.min(MAX, s));
const pageZoom = () => window.agentdeskZoom || 1;

export function createViewport() {
  const content = h('div', { class: 'gv-content' });
  const zoomLabel = h('button', { type: 'button', class: 'gv-btn gv-label', title: 'Actual size', 'aria-label': 'Actual size', onclick: () => actual() });
  const btn = (name, title, onclick) => h('button', { type: 'button', class: 'gv-btn', title, 'aria-label': title, onclick }, icon(name, 'icon tiny'));
  const controls = h('div', { class: 'gv-controls' },
    btn('minus', 'Zoom out', () => zoomBy(1 / STEP)), zoomLabel, btn('plus', 'Zoom in', () => zoomBy(STEP)),
    btn('fit', 'Fit to view', () => fit()));
  const root = h('div', { class: 'gv', tabindex: '0', 'aria-label': 'Graph. Drag to move, ctrl or cmd and scroll to zoom' }, content, controls);
  let s = 1;
  let tx = 0;
  let ty = 0;
  let size = { w: 0, h: 0 };
  let swallow = false;

  function apply() {
    content.style.transform = `translate(${tx}px, ${ty}px) scale(${s})`;
    zoomLabel.textContent = `${Math.round(s * 100)}%`;
  }

  // A pointer position in the viewport's own (page) pixels.
  function local(e) {
    const r = root.getBoundingClientRect();
    return { x: (e.clientX - r.left) / pageZoom(), y: (e.clientY - r.top) / pageZoom() };
  }

  function zoomAt(px, py, next) {
    const ns = clamp(next);
    const wx = (px - tx) / s;
    const wy = (py - ty) / s;
    s = ns;
    tx = px - wx * s;
    ty = py - wy * s;
    apply();
  }

  const zoomBy = (f) => zoomAt(root.clientWidth / 2, root.clientHeight / 2, s * f);
  const actual = () => zoomAt(root.clientWidth / 2, root.clientHeight / 2, 1);

  // The whole graph in view, never larger than actual size.
  function fit() {
    const vw = root.clientWidth;
    const vh = root.clientHeight;
    if (!vw || !vh || !size.w) return false;
    s = clamp(Math.min((vw - 2 * MARGIN) / size.w, (vh - 2 * MARGIN) / size.h, 1));
    tx = (vw - size.w * s) / 2;
    ty = Math.max(MARGIN, (vh - size.h * s) / 2);
    apply();
    return true;
  }

  root.addEventListener('pointerdown', (e) => {
    if (e.button !== 0 || e.target.closest('.gv-controls')) return;
    swallow = false;
    const start = { x: e.clientX, y: e.clientY, tx, ty };
    let dragged = false;
    const move = (ev) => {
      const dx = (ev.clientX - start.x) / pageZoom();
      const dy = (ev.clientY - start.y) / pageZoom();
      if (!dragged && Math.hypot(dx, dy) < DRAG_PX) return;
      dragged = true;
      root.classList.add('grabbing');
      tx = start.tx + dx;
      ty = start.ty + dy;
      apply();
    };
    const up = () => {
      document.removeEventListener('pointermove', move);
      document.removeEventListener('pointerup', up);
      root.classList.remove('grabbing');
      swallow = dragged;
    };
    document.addEventListener('pointermove', move);
    document.addEventListener('pointerup', up);
  });
  // The click that ends a drag is not a click on a card.
  root.addEventListener('click', (e) => {
    if (!swallow) return;
    swallow = false;
    e.preventDefault();
    e.stopPropagation();
  }, true);

  root.addEventListener('wheel', (e) => {
    e.preventDefault();
    if (e.ctrlKey || e.metaKey) {
      const p = local(e);
      zoomAt(p.x, p.y, s * Math.exp(-e.deltaY * WHEEL_ZOOM));
      return;
    }
    tx -= e.deltaX;
    ty -= e.deltaY;
    apply();
  }, { passive: false });

  // Safari (the Mac app) reports a trackpad pinch as gesture events.
  let pinchFrom = 1;
  root.addEventListener('gesturestart', (e) => { e.preventDefault(); pinchFrom = s; });
  root.addEventListener('gesturechange', (e) => {
    e.preventDefault();
    const p = local(e);
    zoomAt(p.x, p.y, pinchFrom * e.scale);
  });

  apply();
  return {
    root, content, fit,
    setSize: (w, ht) => { size = { w, h: ht }; },
  };
}
