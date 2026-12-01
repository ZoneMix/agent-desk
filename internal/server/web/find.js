// Find in the chat, like a browser's: cmd+F opens a bar over the chat in
// use, matches are highlighted as you type (CSS Custom Highlights, so the
// messages themselves are never changed), Enter and shift+Enter (or cmd+G
// and shift+cmd+G) step through them, Esc closes. Matches inside folded tool
// runs or thinking open them. Live updates redraw the chat, so the search
// runs again after each one.
import { h, icon } from './dom.js';

const MAX_MATCHES = 2000;
const RERUN_MS = 150;
const SKIP = 'svg, button, input, textarea, .tools-hidden-note';

let bar = null; // { root, input, count, pane, matches, at, observer, timer }
let lastPane = null; // the pane the user last clicked or typed in

document.addEventListener('pointerdown', (e) => { lastPane = e.target.closest?.('.pane') ?? lastPane; }, true);
document.addEventListener('focusin', (e) => { lastPane = e.target.closest?.('.pane') ?? lastPane; }, true);

const supported = () => typeof CSS !== 'undefined' && 'highlights' in CSS && typeof Highlight !== 'undefined';

// The chat to search: the one in use, else the first one showing messages.
function targetPane() {
  const visible = (p) => p?.isConnected && p.querySelector('.messages') && p.getClientRects().length;
  if (visible(lastPane)) return lastPane;
  return [...document.querySelectorAll('.pane')].find(visible) ?? null;
}

function textNodes(root) {
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode: (n) => (n.nodeValue.trim() && !n.parentElement?.closest(SKIP) ? NodeFilter.FILTER_ACCEPT : NodeFilter.FILTER_REJECT),
  });
  const out = [];
  for (let n = walker.nextNode(); n; n = walker.nextNode()) out.push(n);
  return out;
}

function search(list, query) {
  const q = query.toLowerCase();
  if (!q) return [];
  const found = [];
  for (const node of textNodes(list)) {
    const text = node.nodeValue.toLowerCase();
    for (let i = text.indexOf(q); i !== -1 && found.length < MAX_MATCHES; i = text.indexOf(q, i + q.length)) {
      const r = document.createRange();
      r.setStart(node, i);
      r.setEnd(node, i + q.length);
      found.push(r);
    }
  }
  return found;
}

function paint() {
  if (!supported()) return;
  CSS.highlights.set('find', new Highlight(...bar.matches));
  const cur = bar.matches[bar.at];
  if (cur) CSS.highlights.set('find-current', new Highlight(cur));
  else CSS.highlights.delete('find-current');
}

function showCount() {
  const n = bar.matches.length;
  bar.count.textContent = !bar.input.value ? '' : n ? `${bar.at + 1} of ${n}${n >= MAX_MATCHES ? '+' : ''}` : 'No matches';
  bar.root.classList.toggle('none', Boolean(bar.input.value) && !n);
}

// Open any folded run or thinking around the match, then bring it to the
// middle of the chat.
function reveal(range) {
  for (let d = range.startContainer.parentElement?.closest('details'); d; d = d.parentElement?.closest('details')) {
    if (!d.open) d.open = true;
  }
  const scroller = bar.pane.querySelector('.scroller');
  const r = range.getBoundingClientRect();
  if (!scroller || !r.height) return;
  const box = scroller.getBoundingClientRect();
  const z = window.agentdeskZoom || 1;
  if (r.top >= box.top + 40 && r.bottom <= box.bottom - 40) return; // already in view
  scroller.scrollTo({ top: scroller.scrollTop + (r.top - box.top - box.height / 2) / z, behavior: 'smooth' });
}

// Where a match sits on screen; one inside a folded run counts as its header.
function topOf(range) {
  const folded = range.startContainer.parentElement?.closest('details:not([open])');
  return (folded ?? range).getBoundingClientRect().top;
}

// The first match at or below the top of what's on screen, like a browser's
// find, so a new search doesn't jump to the start of a long chat.
function firstInView() {
  const top = bar.pane.querySelector('.scroller')?.getBoundingClientRect().top ?? 0;
  const i = bar.matches.findIndex((r) => topOf(r) >= top);
  return i === -1 ? 0 : i;
}

function run({ keepPlace = false } = {}) {
  const list = bar.pane.querySelector('.messages');
  const before = bar.at;
  bar.matches = list ? search(list, bar.input.value) : [];
  const n = bar.matches.length;
  bar.at = !n ? 0 : keepPlace ? Math.min(before, n - 1) : firstInView();
  paint();
  showCount();
  if (n && !keepPlace) reveal(bar.matches[bar.at]);
}

function step(dir) {
  if (!bar?.matches.length) return;
  bar.at = (bar.at + dir + bar.matches.length) % bar.matches.length;
  paint();
  showCount();
  reveal(bar.matches[bar.at]);
}

export function closeFind() {
  if (!bar) return;
  bar.observer.disconnect();
  clearTimeout(bar.timer);
  if (supported()) { CSS.highlights.delete('find'); CSS.highlights.delete('find-current'); }
  bar.root.remove();
  bar = null;
}

export function openFind() {
  const pane = targetPane();
  if (!pane) return;
  if (bar && bar.pane === pane) { bar.input.focus(); bar.input.select(); return; }
  closeFind();
  const input = h('input', { class: 'find-input', type: 'search', placeholder: 'Find in chat', spellcheck: 'false', autocomplete: 'off', 'aria-label': 'Find in chat' });
  const count = h('span', { class: 'find-count', 'aria-live': 'polite' });
  const btn = (title, ic, onclick, cls = '') => h('button', { type: 'button', class: `icon-btn ${cls}`, title, 'aria-label': title, onclick }, icon(ic, 'icon tiny'));
  const root = h('div', { class: 'find-bar', role: 'search' }, icon('search', 'icon tiny find-glass'), input, count,
    btn('Previous match (shift+Enter)', 'chev', () => step(-1), 'find-prev'),
    btn('Next match (Enter)', 'chev', () => step(1), 'find-next'),
    btn('Close (Esc)', 'close', closeFind));
  // Redraws replace the messages; search again once they settle.
  const observer = new MutationObserver(() => {
    clearTimeout(bar.timer);
    bar.timer = setTimeout(() => { if (bar) run({ keepPlace: true }); }, RERUN_MS);
  });
  bar = { root, input, count, pane, matches: [], at: 0, observer, timer: null };
  input.addEventListener('input', () => run());
  input.addEventListener('keydown', (e) => {
    e.stopPropagation(); // typing here is never a chat shortcut
    if (e.key === 'Enter') { e.preventDefault(); step(e.shiftKey ? -1 : 1); }
    if (e.key === 'Escape') { e.preventDefault(); closeFind(); }
  });
  pane.append(root);
  observer.observe(pane.querySelector('.messages'), { childList: true, subtree: true, characterData: true });
  input.focus();
}

// cmd+G and shift+cmd+G step through matches from anywhere.
export function findStep(dir) {
  if (bar) step(dir);
  else openFind();
}

export const findOpen = () => Boolean(bar);
