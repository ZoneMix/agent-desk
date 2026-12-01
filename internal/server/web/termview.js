// A chat's own shell: a Rex pane in the agent's session, started in its
// folder, drawn here live from Rex's screen in the user's theme colours, and
// sized to fill the panel (the shell reflows to that width). It takes keys
// whenever it has focus; those keys go to the shell and nowhere else.
import { get, post } from './api.js';
import { h, icon, toast } from './dom.js';

// Each poll costs the engine two Rex calls, so poll fast only while you type.
const FAST_MS = 150; // for BURST_MS after a keystroke or paste
const BURST_MS = 2000;
const RETRY_MS = 2000; // after no answer from the engine, try again this soon
const VISIBLE_MS = 1000; // otherwise, with the window focused
const BACKGROUND_MS = 3000; // with the window in the background
const SEND_MS = 30; // keystrokes batch at most this long
const RESIZE_MS = 200; // panel and window resizes settle this long
const DOUBLE_ESC_MS = 400; // esc twice within this lets go of the keyboard
const MIN_COLS = 20;
const MIN_ROWS = 5;

// Each chat's shells, by chat key and shell id (none for the first), for
// this page's life.
const shells = new Map();
const slot = (k, id) => (id ? `${k}#${id}` : k);
// Shells asked of the engine once this page life (after a reload, the
// engine still knows the terminals the page showed).
const looked = new Set();

// The terminal's text follows the app's zoom; it once had a size of its own,
// saved under this key, which is no longer read.
const OLD_FONT_KEY = 'agentdesk.termfont';
try {
  localStorage.removeItem(OLD_FONT_KEY);
} catch {
  // storage blocked: nothing was saved there to remove
}

const KEYS = {
  Enter: '\r', Backspace: '\x7f', Tab: '\t', ArrowUp: '\x1b[A', ArrowDown: '\x1b[B', ArrowRight: '\x1b[C',
  ArrowLeft: '\x1b[D', Home: '\x1b[H', End: '\x1b[F', Delete: '\x1b[3~', PageUp: '\x1b[5~', PageDown: '\x1b[6~',
};

// The bytes a key sends, or null for keys the shell doesn't get.
function bytesFor(e) {
  if (e.metaKey) return null;
  if (e.ctrlKey && /^[a-z]$/i.test(e.key)) return String.fromCharCode(e.key.toUpperCase().charCodeAt(0) - 64);
  if (KEYS[e.key]) return e.shiftKey && e.key === 'Tab' ? '\x1b[Z' : KEYS[e.key];
  if (e.key.length === 1 && !e.ctrlKey) return e.key;
  return null;
}

function span(r, text, cls) {
  const s = document.createElement('span');
  s.textContent = text;
  if (cls) s.className = cls;
  // Colours come checked from the engine; CSSOM drops anything invalid.
  if (r.fg) s.style.color = r.fg;
  if (r.bg) s.style.backgroundColor = r.bg;
  if (r.b) s.style.fontWeight = '700';
  if (r.i) s.style.fontStyle = 'italic';
  if (r.u) s.style.textDecoration = 'underline';
  if (r.d) s.style.opacity = '0.6';
  return s;
}

// One screen row, padded to exactly cols cells, with the cursor (a block
// over the cell at cursorCol, or none) drawn into it. A cell is a code point.
function row(runs, cols, cursorCol) {
  const el = h('div', { class: 'tv-row' });
  let at = 0;
  for (const r of runs) {
    const chars = Array.from(r.t);
    const i = cursorCol === null ? -1 : cursorCol - at;
    if (i >= 0 && i < chars.length) {
      if (i > 0) el.append(span(r, chars.slice(0, i).join('')));
      el.append(span(r, chars[i], 'tv-cursor'));
      if (i + 1 < chars.length) el.append(span(r, chars.slice(i + 1).join('')));
    } else {
      el.append(span(r, r.t));
    }
    at += chars.length;
  }
  if (at < cols) {
    const c = cursorCol !== null && cursorCol >= at && cursorCol < cols ? cursorCol - at : -1;
    if (c < 0) el.append(' '.repeat(cols - at));
    else el.append(' '.repeat(c), span({}, ' ', 'tv-cursor'), ' '.repeat(cols - at - c - 1));
  }
  return el;
}

// key(): the front chat (null shows nothing). id: which of the chat's
// shells this view shows (none for the first). label: what it is called.
export function createTermView({ key, id = '', label = 'Terminal', onEnded = () => {} }) {
  const which = id ? { id } : {};
  const grid = h('div', { class: 'tv-grid' });
  // The panel puts this on the bar above the terminal (its own tab bar).
  const closeBtn = h('button', { type: 'button', class: 'icon-btn tv-close', title: 'Close this terminal pane in Rex', 'aria-label': 'Close terminal',
    onclick: () => closeShell() }, icon('power'));
  const scroll = h('div', { class: 'tv-scroll' }, grid);
  const root = h('div', { class: 'tv', tabindex: '0', 'aria-label': `${label}. Click to type` }, scroll);
  let running = false;
  let timer = null;
  let hash = '';
  let shown = null; // the chat key now drawn
  let opening = false; // the user asked for a terminal and it is on its way
  let cell = null; // { w, h } of one character, measured once
  let sized = ''; // the "cols x rows" last asked for
  let resizeTimer = null;
  let outbox = '';
  let sendTimer = null;
  let escAt = 0;
  let escTimer = null;
  let lastKeyAt = 0;

  const nextDelay = () => {
    if (Date.now() - lastKeyAt < BURST_MS) return FAST_MS;
    return document.hasFocus() ? VISIBLE_MS : BACKGROUND_MS;
  };

  const shell = () => (shown ? shells.get(slot(shown, id)) ?? null : null);
  const hasShell = (k) => shells.has(slot(k, id));

  function measure() {
    if (cell || !scroll.clientWidth) return cell;
    const probe = h('div', { class: 'tv-row tv-probe' }, 'M'.repeat(100));
    grid.append(probe);
    const r = probe.getBoundingClientRect();
    const z = window.agentdeskZoom || 1;
    probe.remove();
    if (r.width) {
      cell = { w: r.width / z / 100, h: r.height / z };
      // Rows exactly one font line tall, so box-drawing lines meet.
      root.style.setProperty('--tv-line', `${cell.h}px`);
    }
    return cell;
  }

  async function fitShell() {
    const s = shell();
    const c = measure();
    if (!s || !c) return;
    const style = getComputedStyle(scroll);
    const w = scroll.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight);
    const ht = scroll.clientHeight - parseFloat(style.paddingTop) - parseFloat(style.paddingBottom);
    const cols = Math.max(MIN_COLS, Math.floor(w / c.w));
    const rows = Math.max(MIN_ROWS, Math.floor(ht / c.h));
    if (`${s} ${cols}x${rows}` === sized) return;
    sized = `${s} ${cols}x${rows}`;
    try {
      await post('/api/term/resize', { shell: s, cols, rows });
      hash = '';
      poll();
    } catch (err) {
      toast(err.message, 'error');
    }
  }

  const fitSoon = () => { clearTimeout(resizeTimer); resizeTimer = setTimeout(fitShell, RESIZE_MS); };

  function showClosed(text) {
    closeBtn.hidden = true;
    root.style.removeProperty('--tv-bg');
    root.style.removeProperty('--tv-fg');
    grid.replaceChildren(h('div', { class: 'tv-closed' }, h('p', {}, text),
      h('button', { type: 'button', class: 'btn small', onclick: () => openShell() }, icon('terminal', 'icon tiny'), 'Open a terminal')));
  }

  async function openShell() {
    const k = key();
    if (!k) return;
    try {
      shells.set(slot(k, id), (await post('/api/shell', { key: k, ...which })).shell);
      hash = '';
      sized = '';
      show(k);
      fitShell();
    } catch (err) {
      showClosed(err.message);
    } finally {
      opening = false;
    }
  }

  async function poll() {
    clearTimeout(timer);
    timer = null;
    const s = shell();
    if (!running || !s || !root.isConnected) return;
    try {
      const out = await get('/api/term', hash ? { shell: s, since: hash } : { shell: s });
      if (shell() !== s) return; // the front chat changed meanwhile
      if (!out.same) {
        measure();
        hash = out.hash;
        if (out.bg) root.style.setProperty('--tv-bg', out.bg);
        if (out.fg) root.style.setProperty('--tv-fg', out.fg);
        const cur = out.cursor?.visible ? out.cursor : null;
        grid.replaceChildren(...(out.lines ?? []).map((runs, i) => row(runs, out.cols, cur && cur.row === i ? cur.col : null)));
      }
    } catch (err) {
      // No answer (the engine restarting): keep the shell and try again soon.
      if (err.status !== 404 && err.status !== 409) {
        if (running) timer = setTimeout(poll, RETRY_MS);
        return;
      }
      // Its pane was closed (in Rex or here): the panel moves on (onEnded).
      shells.delete(slot(shown, id));
      showClosed(`The terminal is gone (${err.message}).`);
      onEnded();
      return;
    }
    // A hidden tab polls not at all; it picks up again when shown.
    if (running && !document.hidden) timer = setTimeout(poll, nextDelay());
  }

  // Draw chat k's shell, or offer to open one. Never another chat's.
  function show(k) {
    shown = k;
    hash = '';
    clearTimeout(timer);
    if (!shell()) {
      if (opening) { grid.replaceChildren(h('div', { class: 'tv-closed' }, h('p', {}, 'Opening a terminal…'))); return; }
      if (k && !looked.has(slot(k, id))) { find(k); return; }
      // No terminal and none asked for (its pane was closed, or there never was
      // one): the panel shows another view instead of an empty one.
      showClosed(k ? 'No terminal for this chat yet.' : 'Open a chat first.');
      if (k) onEnded();
      return;
    }
    closeBtn.hidden = false;
    grid.replaceChildren();
    if (running) { poll(); fitSoon(); }
  }

  // Ask the engine for chat k's shell (it never opens one here), then draw
  // what there is.
  async function find(k) {
    looked.add(slot(k, id));
    grid.replaceChildren();
    try {
      shells.set(slot(k, id), (await get('/api/shell', { key: k, ...which })).shell);
    } catch (err) {
      // None open (404), or an engine without the lookup: no terminal, as before.
      if (err.status !== 404 && err.status !== 405) toast(err.message, 'error');
    }
    if (shown === k) show(k);
  }

  async function closeShell() {
    const s = shell();
    clearTimeout(timer);
    try { await post('/api/shell/close', { key: shown, ...which }); } catch (err) { toast(err.message, 'error'); }
    if (shells.get(slot(shown, id)) === s) shells.delete(slot(shown, id));
    showClosed('Terminal closed.');
    onEnded();
  }

  function flush() {
    sendTimer = null;
    const text = outbox;
    const s = shell();
    outbox = '';
    if (!text || !s) return;
    post('/api/term/type', { shell: s, text }).then(() => poll()).catch((err) => toast(err.message, 'error'));
  }

  function send(text) {
    lastKeyAt = Date.now();
    outbox += text;
    if (!sendTimer) sendTimer = setTimeout(flush, SEND_MS);
  }

  root.addEventListener('keydown', (e) => {
    if (!shell() || e.target !== root) return; // only keys typed into the terminal itself
    // Keys here belong to the shell: no composer, no prompt answers, no
    // closing of panels. Cmd shortcuts stay with the app (cmd+v pastes,
    // cmd + and - zoom everything, the terminal too).
    e.stopPropagation();
    if (e.metaKey) return;
    e.preventDefault();
    if (e.key === 'Escape') {
      if (Date.now() - escAt < DOUBLE_ESC_MS) { clearTimeout(escTimer); escAt = 0; root.blur(); return; }
      escAt = Date.now();
      escTimer = setTimeout(() => send('\x1b'), DOUBLE_ESC_MS);
      return;
    }
    const bytes = bytesFor(e);
    if (bytes) send(bytes);
  });
  root.addEventListener('paste', (e) => {
    if (!shell()) return;
    e.preventDefault();
    e.stopPropagation();
    const text = e.clipboardData?.getData('text') ?? '';
    if (text) send(`\x1b[200~${text}\x1b[201~`);
  });
  scroll.addEventListener('mousedown', () => { if (shell()) root.focus(); });
  new ResizeObserver(() => { if (running) fitSoon(); }).observe(scroll);
  window.addEventListener('resize', () => { if (running) fitSoon(); });
  document.addEventListener('visibilitychange', () => { if (running && !document.hidden) poll(); });

  return {
    root,
    actions: closeBtn,
    // The front chat changed or the tab came into view.
    start: () => {
      running = true;
      if (key() !== shown) show(key()); else { poll(); fitSoon(); }
    },
    stop: () => { running = false; clearTimeout(timer); timer = null; },
    reset: () => { shown = null; hash = ''; grid.replaceChildren(); },
    // The user asked for the Terminal view: it shows "Opening" until the
    // shell is there, rather than moving on (call before it is drawn).
    willOpen: () => { opening = Boolean(key() && !hasShell(key())); },
    // Open the front chat's shell when the user asks for the Terminal tab.
    open: () => { if (key() && !hasShell(key())) openShell(); else opening = false; },
    // Close its shell pane in Rex (the panel closed this view).
    close: () => (shell() ? closeShell() : Promise.resolve()),
  };
}
