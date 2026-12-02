// Shared terminal surface primitives: row-diffed DOM rendering, display-aware
// cell measurement, zero-delay coalesced keyboard input, and SSE streaming.
import { h } from './dom.js';

export const MIN_COLS = 20;
export const MAX_COLS = 400;
export const MIN_ROWS = 5;
export const MAX_ROWS = 200;
export const DOUBLE_ESC_MS = 220; // esc twice within this lets go of the keyboard
const STREAM_RETRY_MIN_MS = 500;
const STREAM_RETRY_MAX_MS = 2500;
const MARGIN_PX = 2;

const KEYS = {
  Enter: '\r', Backspace: '\x7f', Tab: '\t', ArrowUp: '\x1b[A', ArrowDown: '\x1b[B', ArrowRight: '\x1b[C',
  ArrowLeft: '\x1b[D', Home: '\x1b[H', End: '\x1b[F', Delete: '\x1b[3~', PageUp: '\x1b[5~', PageDown: '\x1b[6~',
};

// The bytes a key sends, or null for keys the terminal does not receive.
export function bytesFor(e) {
  if (e.metaKey) return null;
  if (e.ctrlKey && /^[a-z]$/i.test(e.key)) return String.fromCharCode(e.key.toUpperCase().charCodeAt(0) - 64);
  if (KEYS[e.key]) return e.shiftKey && e.key === 'Tab' ? '\x1b[Z' : KEYS[e.key];
  if (e.key.length === 1 && !e.ctrlKey) return e.key;
  return null;
}

// Compute clamped terminal columns and rows for an inner scroll box and cell size.
export function fitSize(clientW, clientH, padX, padY, cellW, cellH) {
  if (!Number.isFinite(clientW) || !Number.isFinite(clientH) || !cellW || !cellH) return null;
  const innerW = clientW - padX - MARGIN_PX;
  const innerH = clientH - padY - MARGIN_PX;
  if (innerW <= 0 || innerH <= 0) return null;
  const cols = Math.min(MAX_COLS, Math.max(MIN_COLS, Math.floor(innerW / cellW)));
  const rows = Math.min(MAX_ROWS, Math.max(MIN_ROWS, Math.floor(innerH / cellH)));
  return { cols, rows };
}

// Deterministic per-row signature so unchanged rows keep their existing DOM nodes.
export function rowKey(runs, cols, cursorCol) {
  let out = `${cols}:${cursorCol === null ? -1 : cursorCol}`;
  for (const r of runs) {
    const flags = (r.b ? 1 : 0) | (r.i ? 2 : 0) | (r.u ? 4 : 0) | (r.d ? 8 : 0);
    out += `|${r.t.length}:${r.t}|${r.fg ?? ''}|${r.bg ?? ''}|${flags}`;
  }
  return out;
}

function span(r, text, cls) {
  const s = document.createElement('span');
  s.textContent = text;
  if (cls) s.className = cls;
  if (r.fg) s.style.color = r.fg;
  if (r.bg) s.style.backgroundColor = r.bg;
  if (r.b) s.style.fontWeight = '700';
  if (r.i) s.style.fontStyle = 'italic';
  if (r.u) s.style.textDecoration = 'underline';
  if (r.d) s.style.opacity = '0.6';
  return s;
}

// One screen row, padded to cols cells, with the cursor drawn into cursorCol.
function buildRow(runs, cols, cursorCol) {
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

// Shared terminal screen DOM with row-level diffing and display-aware cell sizing.
export function createSurface(label, cls = '') {
  const grid = h('div', { class: 'tv-grid' });
  const scroll = h('div', { class: 'tv-scroll' }, grid);
  const root = h('div', { class: cls ? `tv ${cls}` : 'tv', tabindex: '0', 'aria-label': `${label}. Click to type` }, scroll);
  let cell = null;
  let cellKey = '';
  let prevKeys = [];
  let prevBg = '';
  let prevFg = '';

  function metricKey() {
    const z = window.agentdeskZoom || 1;
    const dpr = window.devicePixelRatio || 1;
    const docStyle = getComputedStyle(document.documentElement);
    const macZoom = docStyle.getPropertyValue('--mac-pz').trim();
    const fontSize = getComputedStyle(grid).fontSize;
    return `${z}|${dpr}|${macZoom}|${fontSize}`;
  }

  function measure(force = false) {
    if (!scroll.clientWidth) return cell;
    const key = metricKey();
    if (!force && cell && cellKey === key) return cell;
    const probe = h('div', { class: 'tv-row tv-probe' }, 'M'.repeat(100));
    grid.append(probe);
    const r = probe.getBoundingClientRect();
    const z = window.agentdeskZoom || 1;
    probe.remove();
    if (r.width) {
      cell = { w: r.width / z / 100, h: r.height / z };
      cellKey = key;
      root.style.setProperty('--tv-line', `${cell.h}px`);
    }
    return cell;
  }

  function fitMetrics(force = false) {
    const c = measure(force);
    if (!c || !scroll.clientWidth || !scroll.clientHeight) return null;
    const style = getComputedStyle(scroll);
    const padX = (parseFloat(style.paddingLeft) || 0) + (parseFloat(style.paddingRight) || 0);
    const padY = (parseFloat(style.paddingTop) || 0) + (parseFloat(style.paddingBottom) || 0);
    return fitSize(scroll.clientWidth, scroll.clientHeight, padX, padY, c.w, c.h);
  }

  function draw(out) {
    const hadNotice = prevKeys.length === 0 && grid.childElementCount > 0;
    const atBottom = prevKeys.length === 0 || hadNotice || scroll.scrollHeight - scroll.scrollTop - scroll.clientHeight <= 24;
    measure();
    if (out.bg && out.bg !== prevBg) { prevBg = out.bg; root.style.setProperty('--tv-bg', out.bg); }
    if (out.fg && out.fg !== prevFg) { prevFg = out.fg; root.style.setProperty('--tv-fg', out.fg); }
    if (hadNotice) grid.replaceChildren();

    const lines = out.lines ?? [];
    const cols = out.cols || 0;
    const cur = out.cursor?.visible ? out.cursor : null;
    const nextKeys = new Array(lines.length);

    for (let i = 0; i < lines.length; i += 1) {
      const cursorCol = cur && cur.row === i ? cur.col : null;
      const sig = rowKey(lines[i], cols, cursorCol);
      nextKeys[i] = sig;
      const existing = grid.children[i];
      if (existing && prevKeys[i] === sig) continue;
      const next = buildRow(lines[i], cols, cursorCol);
      if (existing) existing.replaceWith(next);
      else grid.append(next);
    }
    while (grid.children.length > lines.length) {
      grid.lastElementChild.remove();
    }
    prevKeys = nextKeys;
    if (atBottom) scroll.scrollTop = scroll.scrollHeight;
  }

  function notice(text, extra = null) {
    prevKeys = [];
    prevBg = '';
    prevFg = '';
    root.style.removeProperty('--tv-bg');
    root.style.removeProperty('--tv-fg');
    grid.replaceChildren(h('div', { class: 'tv-closed' }, h('p', {}, text), extra));
  }

  function clear() {
    prevKeys = [];
    grid.replaceChildren();
  }

  return { root, scroll, grid, measure, fitMetrics, draw, notice, clear };
}

// Keyboard, double-Esc blur, bracketed paste, and selection-safe focus.
// The first keystroke goes immediately; keys typed while a POST is in flight
// coalesce into the next request so typing stays ordered and low-latency.
export function wireInput(surface, { ready, onSend, onInteract = null }) {
  let outbox = '';
  let inFlight = false;
  let escAt = 0;
  let escTimer = null;

  async function pump() {
    if (inFlight) return;
    while (outbox && ready()) {
      const text = outbox;
      outbox = '';
      inFlight = true;
      try {
        await onSend(text);
      } finally {
        inFlight = false;
      }
    }
  }

  function send(text) {
    outbox += text;
    pump();
  }

  function clear() {
    clearTimeout(escTimer);
    escTimer = null;
    escAt = 0;
    outbox = '';
  }

  surface.root.addEventListener('keydown', (e) => {
    if (!ready() || e.target !== surface.root) return;
    e.stopPropagation();
    if (e.metaKey) return;
    e.preventDefault();
    if (e.key === 'Escape') {
      if (Date.now() - escAt < DOUBLE_ESC_MS) { clearTimeout(escTimer); escAt = 0; surface.root.blur(); return; }
      escAt = Date.now();
      escTimer = setTimeout(() => send('\x1b'), DOUBLE_ESC_MS);
      return;
    }
    const bytes = bytesFor(e);
    if (bytes) {
      onInteract?.();
      send(bytes);
    }
  });
  surface.root.addEventListener('paste', (e) => {
    if (!ready()) return;
    e.preventDefault();
    e.stopPropagation();
    const text = e.clipboardData?.getData('text') ?? '';
    if (text) {
      onInteract?.();
      send(`\x1b[200~${text}\x1b[201~`);
    }
  });
  surface.scroll.addEventListener('mousedown', () => {
    if (ready()) onInteract?.();
  });
  surface.scroll.addEventListener('click', () => {
    if (!ready()) return;
    const sel = window.getSelection?.();
    if (!sel || sel.isCollapsed) surface.root.focus({ preventScroll: true });
  });

  return { clear };
}

// Watch window resizes, app zoom changes, and display DPR changes (moving
// between laptop and external screens) so terminal cells re-measure accurately.
export function watchDisplayChange(onChange) {
  let dprMedia = null;
  const armDPR = () => {
    if (dprMedia) dprMedia.removeEventListener('change', onDPR);
    if (typeof window.matchMedia !== 'function') return;
    dprMedia = window.matchMedia(`(resolution: ${window.devicePixelRatio || 1}dppx)`);
    dprMedia.addEventListener('change', onDPR);
  };
  const onDPR = () => {
    armDPR();
    onChange(true);
  };
  armDPR();
  window.addEventListener('resize', () => onChange(false));
  window.addEventListener('agentdesk:zoom', () => onChange(true));
}

// Maintain an SSE connection to /api/term/stream with automatic backoff on
// transient drops and a liveness probe when the stream terminates unexpectedly.
export function connectTermStream(params, { onFrame, onEnded, probe }) {
  let es = null;
  let retryTimer = null;
  let closed = false;
  let delay = STREAM_RETRY_MIN_MS;
  const query = new URLSearchParams(params).toString();

  function stop() {
    closed = true;
    clearTimeout(retryTimer);
    retryTimer = null;
    if (es) { es.close(); es = null; }
  }

  function scheduleRetry() {
    if (closed) return;
    clearTimeout(retryTimer);
    const wait = delay;
    delay = Math.min(STREAM_RETRY_MAX_MS, Math.round(delay * 1.6));
    retryTimer = setTimeout(open, wait);
  }

  function open() {
    if (closed) return;
    if (es) { es.close(); es = null; }
    es = new EventSource(`/api/term/stream?${query}`);
    es.addEventListener('frame', (ev) => {
      if (closed) return;
      delay = STREAM_RETRY_MIN_MS;
      try {
        onFrame(JSON.parse(ev.data));
      } catch {
        // ignore malformed frames
      }
    });
    es.addEventListener('ended', (ev) => {
      if (closed) return;
      let reason = '';
      try { reason = JSON.parse(ev.data)?.reason ?? ''; } catch { /* ignore */ }
      stop();
      onEnded(reason);
    });
    es.onerror = () => {
      if (closed) return;
      if (es) { es.close(); es = null; }
      if (!probe) { scheduleRetry(); return; }
      probe().then((alive) => {
        if (!closed && alive) scheduleRetry();
      }, () => {
        if (!closed) scheduleRetry();
      });
    };
  }

  open();
  return { stop };
}
