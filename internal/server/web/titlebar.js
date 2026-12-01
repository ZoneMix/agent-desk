// In the Mac app the top of the window is its title bar: the app lays a
// strip over the page there that drags the window (mac/AgentDesk.swift).
// The page's own controls up there (the sidebar toggle, Sort, New session,
// a header's buttons) say where they are, so their clicks reach the page.
const HANDLER = 'agentdeskTitlebar';
const ZONE_PX = 120; // page pixels from the top worth reporting: the 44pt bar at any zoom down to a third
const MAX_RECTS = 64;
// Where controls can sit near the top, and what in them takes a click.
const AREAS = '.sidebar-top, .app > .show-sidebar, .search, .pane-head, .panel-head, .gf-head, .notice, .find-bar';
const CONTROLS = 'button, input, select, textarea, a[href], [role="button"], [role="tab"], h1';
// Surfaces laid over everything: the whole of each is the page's.
const SURFACES = '.popover, dialog[open], .lightbox, .slash-pop';

let frame = 0;
let sent = '';

function rects() {
  const out = [];
  const add = (el) => {
    if (el.checkVisibility ? !el.checkVisibility({ visibilityProperty: true }) : getComputedStyle(el).visibility === 'hidden') return; // the hidden sidebar's
    const r = el.getBoundingClientRect();
    if (r.width > 0 && r.height > 0 && r.top < ZONE_PX && r.bottom > 0) out.push([r.left, r.top, r.width, r.height].map((n) => Math.round(n * 10) / 10));
  };
  for (const area of document.querySelectorAll(AREAS)) {
    if (area.matches(CONTROLS)) add(area);
    area.querySelectorAll(CONTROLS).forEach(add);
  }
  document.querySelectorAll(SURFACES).forEach(add);
  return out.slice(0, MAX_RECTS);
}

function report() {
  frame = 0;
  const msg = JSON.stringify({ clear: rects() });
  if (msg === sent) return;
  sent = msg;
  window.webkit?.messageHandlers?.[HANDLER]?.postMessage(JSON.parse(msg));
}

const soon = () => { if (!frame) frame = requestAnimationFrame(report); };

// Only the Mac app has the strip; elsewhere this does nothing.
export function installTitlebar() {
  if (!document.documentElement.classList.contains('mac') || !window.webkit?.messageHandlers?.[HANDLER]) return;
  new ResizeObserver(soon).observe(document.documentElement);
  // Headers redraw with live updates, menus open and close, the sidebar
  // slides: any of them can move a control in the bar.
  new MutationObserver(soon).observe(document.body, { childList: true, subtree: true, attributes: true, attributeFilter: ['class', 'hidden', 'open', 'style'] });
  document.addEventListener('transitionend', soon, true);
  document.addEventListener('animationend', soon, true);
  window.addEventListener('resize', soon);
  soon();
}
