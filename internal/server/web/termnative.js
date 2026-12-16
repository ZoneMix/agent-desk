// Native SwiftTerm NSView slot coordinator (Mac app only). Mirrors
// browserview.js so multiple native terminal overlays (Rex, Terminal, Terminal 2)
// align pixel-for-pixel with their web panel slots, hide cleanly behind
// dialogs, popovers, and CSS slides, and sync live cols/rows/ownership back.
import { overlaps } from './panellayout.js';

const COVERS = '#popover-root > *, .popover, .lightbox, .graph-full, .phone .app.drawer-open .sidebar';
const SETTLE_MS = 400;
const POLL_MS = 500;
const GEOMETRY = /grid|width|height|margin|inset|left|right|top|bottom|transform|translate|flex/i;
const MOTION_EVENTS = ['transitionrun', 'transitionend', 'transitioncancel', 'animationstart', 'animationend'];

const registry = new Map(); // id -> entry
let sentJSON = '';
let rafId = 0;
let settleUntil = 0;
let pollId = null;
let observer = null;
let metaBound = false;

export const hasNativeTerminal = () => Boolean(window.webkit?.messageHandlers?.agentdeskTerminal);

function sendNative(msg) {
  window.webkit?.messageHandlers?.agentdeskTerminal?.postMessage(msg);
}

function covered(rect) {
  if (document.querySelector('dialog[open]')) return true;
  return [...document.querySelectorAll(`${COVERS}, .toast`)].some((el) => overlaps(el.getBoundingClientRect(), rect));
}

function moving(el) {
  return document.getAnimations?.().some((a) => {
    const target = a.effect?.target;
    if (a.playState !== 'running' || !target?.contains?.(el)) return false;
    if (a.effect.getComputedTiming().endTime === Infinity) return false;
    const props = typeof CSSTransition !== 'undefined' && a instanceof CSSTransition
      ? [a.transitionProperty] : (a.effect.getKeyframes?.() ?? []).flatMap((k) => Object.keys(k));
    return props.some((p) => GEOMETRY.test(p));
  }) ?? false;
}

function syncSlots() {
  rafId = 0;
  const active = [];
  let anyRunning = false;
  let anyMoving = false;
  for (const entry of registry.values()) {
    if (!entry.running || !entry.root.isConnected) continue;
    const tgt = entry.getTarget();
    if (!tgt || !tgt.target) continue;
    anyRunning = true;
    const r = entry.root.getBoundingClientRect();
    if (!r || r.width < 20 || r.height < 20) continue;
    if (moving(entry.root)) {
      anyMoving = true;
      continue;
    }
    if (covered(r)) continue;
    active.push({
      id: entry.id,
      targetKind: tgt.kind,
      target: tgt.target,
      x: Math.round(r.left * 10) / 10,
      y: Math.round(r.top * 10) / 10,
      width: Math.round(r.width * 10) / 10,
      height: Math.round(r.height * 10) / 10,
    });
  }
  const msg = { action: 'slots', slots: active };
  const next = JSON.stringify(msg);
  if (next !== sentJSON) {
    sentJSON = next;
    sendNative(msg);
  }
  if (!anyRunning) {
    unwatch();
    return;
  }
  if (anyMoving || performance.now() < settleUntil) {
    rafId = requestAnimationFrame(syncSlots);
  }
}

export function scheduleTerminals() {
  if (!hasNativeTerminal()) return;
  settleUntil = performance.now() + SETTLE_MS;
  if (!rafId) rafId = requestAnimationFrame(syncSlots);
}

const syncOnce = () => { if (!rafId) rafId = requestAnimationFrame(syncSlots); };

function bindMetaListener() {
  if (metaBound) return;
  metaBound = true;
  window.addEventListener('agentdesk:term-meta', (e) => {
    const detail = e.detail;
    if (!detail || !detail.id) return;
    const entry = registry.get(detail.id);
    if (!entry) return;
    const tgt = entry.getTarget();
    if (detail.target && tgt?.target && detail.target !== tgt.target) return;
    if (detail.fallback) entry.onFallback?.();
    else if (detail.ended) entry.onEnded?.(detail.reason ?? '');
    else entry.onMeta?.({ cols: detail.cols, rows: detail.rows, owned: Boolean(detail.owned) });
  });
}

function watch() {
  if (observer || !hasNativeTerminal()) return;
  bindMetaListener();
  observer = new MutationObserver(scheduleTerminals);
  observer.observe(document.documentElement, { subtree: true, attributes: true, attributeFilter: ['style', 'class', 'open', 'hidden'] });
  observer.observe(document.body, { childList: true });
  const pops = document.getElementById('popover-root');
  if (pops) observer.observe(pops, { childList: true });
  window.addEventListener('resize', scheduleTerminals);
  window.addEventListener('agentdesk:zoom', scheduleTerminals);
  window.addEventListener('agentdesk:screen-change', scheduleTerminals);
  for (const ev of MOTION_EVENTS) document.addEventListener(ev, scheduleTerminals);
  pollId = setInterval(syncOnce, POLL_MS);
}

function unwatch() {
  if (!observer) return;
  observer.disconnect();
  observer = null;
  window.removeEventListener('resize', scheduleTerminals);
  window.removeEventListener('agentdesk:zoom', scheduleTerminals);
  window.removeEventListener('agentdesk:screen-change', scheduleTerminals);
  for (const ev of MOTION_EVENTS) document.removeEventListener(ev, scheduleTerminals);
  clearInterval(pollId);
  pollId = null;
}

const slotResizeObserver = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(() => scheduleTerminals()) : null;

export function createNativeTerminalSlot({ id, root, getTarget, onMeta, onEnded, onFallback }) {
  const entry = { id, root, getTarget, onMeta, onEnded, onFallback, running: false };
  registry.set(id, entry);
  slotResizeObserver?.observe(root);

  return {
    start() {
      if (!hasNativeTerminal()) return false;
      entry.running = true;
      watch();
      scheduleTerminals();
      return true;
    },
    stop() {
      if (!entry.running) return;
      entry.running = false;
      scheduleTerminals();
    },
    fit() {
      if (hasNativeTerminal()) sendNative({ action: 'fit', id });
    },
    disown() {
      if (hasNativeTerminal()) sendNative({ action: 'disown', id });
    },
    focus() {
      if (hasNativeTerminal()) sendNative({ action: 'focus', id });
    },
    close() {
      entry.running = false;
      if (hasNativeTerminal()) sendNative({ action: 'close', id });
      scheduleTerminals();
    },
    schedule: scheduleTerminals,
  };
}
