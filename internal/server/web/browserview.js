// The Browser view of a side panel, in the Mac app only. The page keeps a
// slot where the view goes and tells the app its rectangle whenever it
// changes; the app lays that chat's own native browser over the slot. A
// native view covers anything the page draws there, so while a menu, a
// dialog, the image view, the full-screen graph or the phone drawer overlaps
// the slot, the browser hides, and toasts move to the left of the slot. It
// also hides while the slot slides or resizes in an animation (the panel
// opening, a split, the sidebar), since a native view a frame behind would
// jitter, and comes back where the slot ends up.
import { browser, hasBrowser } from './attach.js';
import { h } from './dom.js';
import { overlaps, slotMessage } from './panellayout.js';

// Page elements that would end up behind the browser.
const COVERS = '#popover-root > *, .popover, .lightbox, .graph-full, .phone .app.drawer-open .sidebar';
const SETTLE_MS = 400; // after a change, check every frame this long (slides, drags)
const POLL_MS = 500; // and this often while a slot shows, for anything else that moves it
const TOAST_GAP = 16; // page pixels between the toasts and the slot
const TOAST_ROOM = 240; // narrower than this to the left of the slot, toasts hide the browser instead
const ASK_MS = 2000; // a pick or focus waits this long for the browser to show
// Animated properties that move or resize what they animate.
const GEOMETRY = /grid|width|height|margin|inset|left|right|top|bottom|transform|translate|flex/i;
const MOTION_EVENTS = ['transitionrun', 'transitionend', 'transitioncancel', 'animationstart', 'animationend'];

const views = new Set(); // every Browser view: { root, key(), running }
let sent = null; // the last message, as JSON
let frame = 0;
let settleUntil = 0;
let poll = null;
let observer = null;
let asked = null; // { key, action, at }: sent once that chat's browser shows

const zoom = () => window.agentdeskZoom || 1;
const front = () => [...views].find((v) => v.running && v.root.isConnected) ?? null;

// Toasts sit bottom right, where the slot often is: move them to its left
// when there is room (true), or leave them and say there is none (false).
function placeToasts(rect) {
  const box = document.getElementById('toasts');
  if (!box) return true;
  const left = rect ? rect.left / zoom() : 0;
  const room = rect ? left - 2 * TOAST_GAP >= TOAST_ROOM : true;
  const right = rect && room ? `${Math.round(innerWidth / zoom() - left + TOAST_GAP)}px` : '';
  if (box.style.right !== right) {
    box.style.right = right;
    box.style.maxWidth = right ? `min(420px, ${Math.round(left - 2 * TOAST_GAP)}px)` : '';
  }
  return room;
}

function covered(rect, toastsFit) {
  if (document.querySelector('dialog[open]')) return true; // a modal dims the whole window
  const sel = toastsFit ? COVERS : `${COVERS}, .toast`;
  return [...document.querySelectorAll(sel)].some((el) => overlaps(el.getBoundingClientRect(), rect));
}

// Whether a finite animation is moving or resizing el or what holds it.
function moving(el) {
  return document.getAnimations().some((a) => {
    const target = a.effect?.target;
    if (a.playState !== 'running' || !target?.contains?.(el)) return false;
    if (a.effect.getComputedTiming().endTime === Infinity) return false;
    const props = typeof CSSTransition !== 'undefined' && a instanceof CSSTransition
      ? [a.transitionProperty] : (a.effect.getKeyframes?.() ?? []).flatMap((k) => Object.keys(k));
    return props.some((p) => GEOMETRY.test(p));
  });
}

function check() {
  frame = 0;
  const v = front();
  const r = v ? v.root.getBoundingClientRect() : null;
  const shown = r && r.width > 0 && r.height > 0 ? r : null;
  const busy = Boolean(shown) && moving(v.root);
  const fit = placeToasts(shown);
  const bar = v?.root.firstChild.getBoundingClientRect().height ?? 0;
  const msg = slotMessage(v?.key() ?? '', shown && !busy && !covered(shown, fit) ? shown : null, bar);
  const json = JSON.stringify(msg);
  if (json !== sent) {
    sent = json;
    browser('slot', msg);
  }
  if (asked && msg.key === asked.key) {
    browser(asked.action, { key: asked.key });
    asked = null;
  } else if (asked && performance.now() - asked.at > ASK_MS) {
    asked = null; // it never showed (covered, or the panel went away)
  }
  if (!v) { unwatch(); return; }
  if (busy || performance.now() < settleUntil) frame = requestAnimationFrame(check);
}

// Check on the next frame, and every frame for a moment after.
export function schedule() {
  settleUntil = performance.now() + SETTLE_MS;
  if (!frame) frame = requestAnimationFrame(check);
}

// The slow poll: one check, no run of frames after it.
const checkOnce = () => { if (!frame) frame = requestAnimationFrame(check); };

// What can move the slot or cover it: sizes, styles and classes (drags,
// widths, the phone layout), open dialogs, menus coming and going, slides,
// the window, and the page zoom (a window resize to the page).
function watch() {
  if (observer || !hasBrowser()) return;
  observer = new MutationObserver(schedule);
  observer.observe(document.documentElement, { subtree: true, attributes: true, attributeFilter: ['style', 'class', 'open', 'hidden'] });
  observer.observe(document.body, { childList: true });
  const pops = document.getElementById('popover-root');
  if (pops) observer.observe(pops, { childList: true });
  window.addEventListener('resize', schedule);
  for (const ev of MOTION_EVENTS) document.addEventListener(ev, schedule);
  poll = setInterval(checkOnce, POLL_MS);
}

function unwatch() {
  if (!observer) return;
  observer.disconnect();
  observer = null;
  window.removeEventListener('resize', schedule);
  for (const ev of MOTION_EVENTS) document.removeEventListener(ev, schedule);
  clearInterval(poll);
  poll = null;
}

const sizes = new ResizeObserver(() => schedule());

// key(): the chat whose browser this is.
export function createBrowserView({ key }) {
  // The bar is the header the app's address field and buttons sit on, so
  // it takes the panel's own colours in either theme.
  const root = h('div', { class: 'bv', 'aria-label': 'Browser' }, h('div', { class: 'bv-bar' }), h('div', { class: 'bv-page' }));
  const view = { root, key, running: false };
  views.add(view);
  sizes.observe(root);
  // Asked for by the user: pick elements in this browser, or (with no page
  // open yet) type an address, as soon as the app shows it (it may first
  // have to slide in).
  const ask = (action) => {
    const k = key();
    if (!k || !view.running) return;
    asked = { key: k, action, at: performance.now() };
    check();
  };
  return {
    root,
    start: () => {
      view.running = true;
      watch();
      schedule();
    },
    stop: () => {
      if (!view.running) return;
      view.running = false;
      schedule();
    },
    reset: () => {},
    pick: () => ask('pick'),
    focus: () => ask('focus'),
  };
}
