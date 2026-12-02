// Smooth opening and closing for <details>: the body slides open or shut
// instead of appearing at once, so the chat below glides rather than jumps.
// The chat holds its redraws while anything slides (see sliding()).

// Short slides are quick and long ones take a little longer, so the speed
// looks the same whatever the height.
const SLIDE_MIN_MS = 120;
const SLIDE_MAX_MS = 220;
const SLIDE_MS_PER_PX = 0.35;
const EASE = 'cubic-bezier(0.32, 0.72, 0, 1)';
let active = 0;

// True while a disclosure is mid-slide.
export const sliding = () => active > 0;

// No motion when the user asks for less, or in terminal-browser (each frame costs CPU there).
const still = () => matchMedia('(prefers-reduced-motion: reduce)').matches || document.documentElement.classList.contains('tb');

// Heights in the page's own pixels (see fitDensity in app.js).
export const heightOf = (el) => el.getBoundingClientRect().height / (window.agentdeskZoom || 1);

// The height of d with only its summary showing.
function closedHeight(d, summary) {
  const cs = getComputedStyle(d);
  const top = d.getBoundingClientRect().top;
  const bottom = summary.getBoundingClientRect().bottom;
  return (bottom - top) / (window.agentdeskZoom || 1) + parseFloat(cs.paddingBottom) + parseFloat(cs.borderBottomWidth);
}

const slideMs = (from, to) => Math.min(SLIDE_MAX_MS, Math.max(SLIDE_MIN_MS, Math.abs(to - from) * SLIDE_MS_PER_PX));

function slide(d, summary) {
  if (d.dataset.sliding) return; // one slide at a time; a click mid-slide is ignored
  const opening = !d.open;
  if (still()) { d.open = opening; return; }
  const from = heightOf(d);
  if (opening) d.open = true;
  const to = opening ? heightOf(d) : closedHeight(d, summary);
  d.dataset.sliding = '1';
  d.style.overflow = 'hidden';
  active += 1;
  const anim = d.animate([{ height: `${from}px` }, { height: `${to}px` }], { duration: slideMs(from, to), easing: EASE, fill: 'forwards' });
  let done = false;
  const finish = () => {
    if (done) return;
    done = true;
    if (!opening) d.open = false; // before the held height lets go, so there's no flash
    anim.cancel();
    d.style.overflow = '';
    delete d.dataset.sliding;
    active -= 1;
  };
  anim.finished.then(finish, finish); // a cancelled slide (the node was redrawn away) still settles
}

// Make a <details> slide. Clicks on buttons inside its summary (thumbnails)
// stop their own events, so they never reach this.
export function smooth(d) {
  const summary = d.querySelector(':scope > summary');
  summary?.addEventListener('click', (e) => {
    e.preventDefault(); // it opens and closes here instead
    slide(d, summary);
  });
  return d;
}

// Glide el from height `from` to its height now (after a redraw changed it).
export function slideFrom(el, from) {
  if (still()) return;
  const to = heightOf(el);
  if (Math.abs(to - from) < 1) return;
  el.style.overflow = 'hidden';
  active += 1;
  const anim = el.animate([{ height: `${from}px` }, { height: `${to}px` }], { duration: slideMs(from, to), easing: EASE });
  const finish = () => { el.style.overflow = ''; active -= 1; };
  anim.finished.then(finish, finish);
}

// Close d from a button at its bottom. The bottom edge stays under the
// pointer while it closes, so its header slides down into view rather than
// the page jumping away from where the person was reading.
export function collapseFromBottom(d) {
  const summary = d.querySelector(':scope > summary');
  const scroller = d.closest('.scroller');
  if (!d.open || !summary || d.dataset.sliding) return;
  const z = window.agentdeskZoom || 1;
  let last = d.getBoundingClientRect().height;
  const follow = () => {
    const now = d.getBoundingClientRect().height;
    if (scroller) scroller.scrollTop -= (last - now) / z;
    last = now;
  };
  if (still()) { d.open = false; follow(); return; }
  slide(d, summary);
  const step = () => {
    follow();
    if (d.dataset.sliding) requestAnimationFrame(step);
  };
  requestAnimationFrame(step);
}
