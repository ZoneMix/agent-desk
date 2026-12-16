// Live Rex terminal views: either a chat's own shell (a Rex pane started in
// its folder and sized to fill the panel), or the agent's own live Rex pane.
// Tier 1 (Mac app): native SwiftTerm NSView overlaid on the slot over /api/term/ws.
// Tier 2 (Browsers): Ghostty WASM VT emulator (ghostty-web) over /api/term/ws.
// Tier 3 (Fallback): row-diffed DOM surface over /api/term/stream SSE.
import { get, post } from './api.js';
import { h, icon, toast } from './dom.js';
import { createNativeTerminalSlot, hasNativeTerminal, scheduleTerminals } from './termnative.js';
import { connectTermStream, createSurface, watchDisplayChange, wireInput } from './termsurface.js';
import { createVTTerminal } from './termvt.js';

export { bytesFor, fitSize, rowKey } from './termsurface.js';
export { scheduleTerminals };

const RESIZE_MS = 100;
const BLUR_DISOWN_MS = 120;

const shells = new Map();
const slot = (k, id) => (id ? `${k}#${id}` : k);
const looked = new Set();

const OLD_FONT_KEY = 'agentdesk.termfont';
try {
  localStorage.removeItem(OLD_FONT_KEY);
} catch {
  // storage blocked
}

function disownKeepalive(body) {
  try {
    fetch('/api/term/disown', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
      keepalive: true,
    }).catch(() => {});
  } catch {
    // page unloading
  }
}

let nativeSlotSeq = 0;

// key(): the front chat (null shows nothing). id: which of the chat's
// shells this view shows (none for the first). label: what it is called.
export function createTermView({ key, id = '', label = 'Terminal', onEnded = () => {} }) {
  const which = id ? { id } : {};
  const nativeId = `term:${id || '1'}:${++nativeSlotSeq}`;
  const surface = createSurface(label);
  const vtHost = h('div', { class: 'tv-vt-host' });
  const closeBtn = h('button', { type: 'button', class: 'icon-btn tv-close', title: 'Close this terminal pane in Rex', 'aria-label': 'Close terminal',
    onclick: () => closeShell() }, icon('power'));
  let running = false;
  let stream = null;
  let vt = null;
  let mode = 'idle'; // 'native' | 'vt' | 'sse' | 'idle'
  let allowNative = hasNativeTerminal();
  let allowVT = true;
  let shown = null;
  let opening = false;
  let sized = '';
  let inFlightSig = '';
  let resizeTimer = null;

  const shell = () => (shown ? shells.get(slot(shown, id)) ?? null : null);
  const hasShell = (k) => shells.has(slot(k, id));

  const nativeSlot = createNativeTerminalSlot({
    id: nativeId,
    root: surface.root,
    getTarget: () => {
      const s = shell();
      return s ? { kind: 'shell', target: s } : null;
    },
    onEnded: (reason) => {
      const s = shell();
      if (!s) return;
      shells.delete(slot(shown, id));
      showClosed(reason ? `The terminal is gone (${reason}).` : 'The terminal is gone.');
      onEnded();
    },
    onFallback: () => {
      allowNative = false;
      if (running && shell()) startRenderer();
    },
  });

  const input = wireInput(surface, {
    ready: () => mode === 'sse' && Boolean(shell()),
    onSend: async (text) => {
      const s = shell();
      if (!s) return;
      try {
        await post('/api/term/type', { shell: s, text });
      } catch (err) {
        toast(err.message, 'error');
      }
    },
  });

  function stopTransport() {
    if (stream) { stream.stop(); stream = null; }
    if (vt) { vt.dispose(); vt = null; }
    nativeSlot.stop();
    mode = 'idle';
  }

  async function fitShell(forceMeasure = false) {
    const s = shell();
    if (!running || !s || !surface.root.isConnected) return;
    if (mode === 'native') {
      nativeSlot.schedule();
      if (forceMeasure) nativeSlot.fit();
      return;
    }
    if (mode === 'vt') {
      vt?.fit(forceMeasure, false);
      return;
    }
    if (surface.scroll.closest('.panel-sliding')) { fitSoon(forceMeasure); return; }
    const dims = surface.fitMetrics(forceMeasure);
    if (!dims) return;
    const sig = `${s} ${dims.cols}x${dims.rows}`;
    if (sig === inFlightSig || (!forceMeasure && sig === sized)) return;
    inFlightSig = sig;
    try {
      await post('/api/term/resize', { shell: s, cols: dims.cols, rows: dims.rows, own: true });
      sized = sig;
    } catch (err) {
      sized = '';
      if (err.status !== 404 && err.status !== 409) toast(err.message, 'error');
    } finally {
      if (inFlightSig === sig) inFlightSig = '';
    }
  }

  function fitSoon(forceMeasure = false) {
    clearTimeout(resizeTimer);
    resizeTimer = setTimeout(() => fitShell(forceMeasure), RESIZE_MS);
  }

  function showClosed(text) {
    stopTransport();
    nativeSlot.close();
    closeBtn.hidden = true;
    surface.root.replaceChildren(surface.scroll);
    surface.notice(text, h('button', { type: 'button', class: 'btn small', onclick: () => openShell() }, icon('terminal', 'icon tiny'), 'Open a terminal'));
  }

  function startSSE(s) {
    mode = 'sse';
    surface.root.replaceChildren(surface.scroll);
    surface.clear();
    stream = connectTermStream({ shell: s }, {
      onFrame: (out) => {
        if (shell() !== s) return;
        surface.draw(out);
      },
      onEnded: (reason) => {
        if (shell() !== s) return;
        shells.delete(slot(shown, id));
        showClosed(reason ? `The terminal is gone (${reason}).` : 'The terminal is gone.');
        onEnded();
      },
      probe: async () => {
        if (shell() !== s) return false;
        try {
          const out = await get('/api/term', { shell: s });
          if (shell() === s && !out.same) surface.draw(out);
          return true;
        } catch (err) {
          if (err.status === 404 || err.status === 409) {
            if (shell() === s) {
              shells.delete(slot(shown, id));
              showClosed(`The terminal is gone (${err.message}).`);
              onEnded();
            }
            return false;
          }
          return true;
        }
      },
    });
    fitSoon(false);
  }

  function startRenderer() {
    stopTransport();
    const s = shell();
    if (!running || !s || !surface.root.isConnected) return;
    if (allowNative && hasNativeTerminal()) {
      mode = 'native';
      surface.root.replaceChildren(h('div', { class: 'tv-native-slot' }));
      nativeSlot.start();
      return;
    }
    if (allowVT && typeof WebSocket !== 'undefined') {
      mode = 'vt';
      surface.root.replaceChildren(vtHost);
      vt = createVTTerminal({
        host: vtHost,
        params: { shell: s },
        isShell: true,
        onEnded: (reason) => {
          if (shell() !== s) return;
          shells.delete(slot(shown, id));
          showClosed(reason ? `The terminal is gone (${reason}).` : 'The terminal is gone.');
          onEnded();
        },
        onFallback: () => {
          allowVT = false;
          if (running && shell() === s) startSSE(s);
        },
      });
      return;
    }
    startSSE(s);
  }

  async function openShell() {
    const k = key();
    if (!k) return;
    try {
      shells.set(slot(k, id), (await post('/api/shell', { key: k, ...which })).shell);
      sized = '';
      show(k);
    } catch (err) {
      showClosed(err.message);
    } finally {
      opening = false;
    }
  }

  function show(k) {
    shown = k;
    sized = '';
    stopTransport();
    input.clear();
    if (!shell()) {
      surface.root.replaceChildren(surface.scroll);
      if (opening) { surface.grid.replaceChildren(h('div', { class: 'tv-closed' }, h('p', {}, 'Opening a terminal...'))); return; }
      if (k && !looked.has(slot(k, id))) { find(k); return; }
      showClosed(k ? 'No terminal for this chat yet.' : 'Open a chat first.');
      if (k) onEnded();
      return;
    }
    closeBtn.hidden = false;
    if (running) startRenderer();
  }

  async function find(k) {
    looked.add(slot(k, id));
    surface.clear();
    try {
      shells.set(slot(k, id), (await get('/api/shell', { key: k, ...which })).shell);
    } catch (err) {
      if (err.status !== 404 && err.status !== 405) toast(err.message, 'error');
    }
    if (shown === k) show(k);
  }

  async function closeShell() {
    const s = shell();
    stopTransport();
    nativeSlot.close();
    try { await post('/api/shell/close', { key: shown, ...which }); } catch (err) { toast(err.message, 'error'); }
    if (shells.get(slot(shown, id)) === s) shells.delete(slot(shown, id));
    showClosed('Terminal closed.');
    onEnded();
  }

  new ResizeObserver(() => { if (running) fitSoon(false); }).observe(surface.root);
  watchDisplayChange((force) => { if (running) fitSoon(force); });
  window.addEventListener('agentdesk:screen-change', () => { if (running) fitSoon(true); });
  window.addEventListener('agentdesk:term-fit', () => { if (running) fitShell(true); });
  document.addEventListener('visibilitychange', () => { if (running && !document.hidden) fitSoon(false); });

  return {
    root: surface.root,
    actions: closeBtn,
    start: () => {
      running = true;
      if (key() !== shown) show(key());
      else if (mode === 'idle' && shell()) startRenderer();
      else fitSoon(false);
    },
    stop: () => {
      running = false;
      clearTimeout(resizeTimer);
      resizeTimer = null;
      stopTransport();
    },
    reset: () => {
      shown = null;
      sized = '';
      stopTransport();
      nativeSlot.close();
      input.clear();
      surface.root.replaceChildren(surface.scroll);
      surface.clear();
    },
    willOpen: () => { opening = Boolean(key() && !hasShell(key())); },
    open: () => { if (key() && !hasShell(key())) openShell(); else opening = false; },
    close: () => (shell() ? closeShell() : Promise.resolve()),
  };
}

// The agent's own live Rex pane: native SwiftTerm in Mac app, Ghostty WASM VT
// in web browsers, row-diffed SSE fallback elsewhere, with focus-aware width
// ownership that snaps cleanly between Agent Desk and Rex.app.
export function createRexView({ key, label = 'Rex', onReveal = null }) {
  const nativeId = `rex:${++nativeSlotSeq}`;
  const surface = createSurface(label, 'tv-rex');
  const vtHost = h('div', { class: 'tv-vt-host' });
  const sizeLabel = h('span', { class: 'tv-size-label' }, '');
  const fitBtn = h('button', { type: 'button', class: 'tv-size-btn', title: 'Fit Rex terminal to this panel',
    'aria-label': 'Fit Rex terminal to this panel', onclick: () => fitNow(true, true) }, icon('fit', 'icon tiny'), sizeLabel);
  fitBtn.hidden = true;
  const revealBtn = h('button', { type: 'button', class: 'icon-btn tv-reveal', title: 'Show in Rex', 'aria-label': 'Show in Rex',
    onclick: () => {
      if (shown) disown(shown);
      onReveal?.();
    } }, icon('panel'));
  revealBtn.hidden = true;
  const actions = h('span', { class: 'tv-actions' }, fitBtn, revealBtn);

  let running = false;
  let stream = null;
  let vt = null;
  let mode = 'idle'; // 'native' | 'vt' | 'sse' | 'idle'
  let allowNative = hasNativeTerminal();
  let allowVT = true;
  let shown = null;
  let alive = false;
  let owned = false;
  let lastCols = 0;
  let lastRows = 0;
  let sized = '';
  let inFlightSig = '';
  let resizeTimer = null;
  let blurTimer = null;

  const canOwn = () => Boolean(running && alive && shown && !document.hidden && document.hasFocus() && surface.root.isConnected);

  function updateSizeBadge(cols, rows, isOwned) {
    lastCols = cols || 0;
    lastRows = rows || 0;
    owned = Boolean(isOwned);
    const hasDims = lastCols > 0 && lastRows > 0;
    fitBtn.hidden = !alive || !hasDims;
    surface.root.classList.toggle('tv-fitted', owned);
    if (!hasDims) return;
    const dims = `${lastCols}x${lastRows}`;
    sizeLabel.textContent = owned ? dims : `Rex ${dims}`;
    fitBtn.classList.toggle('external', !owned);
    fitBtn.title = owned ? `Fitted to panel (${dims}). Click to re-fit.` : `Sized to Rex (${dims}). Click to fit to this panel.`;
    fitBtn.setAttribute('aria-label', owned ? `Terminal ${dims}, fitted to panel` : `Terminal ${dims} in Rex, click to fit to panel`);
  }

  function showEnded() {
    alive = false;
    owned = false;
    stopTransport();
    nativeSlot.close();
    fitBtn.hidden = true;
    revealBtn.hidden = true;
    surface.root.replaceChildren(surface.scroll);
    surface.notice('This agent is no longer running in Rex.');
  }

  const nativeSlot = createNativeTerminalSlot({
    id: nativeId,
    root: surface.root,
    getTarget: () => (shown && alive ? { kind: 'key', target: shown } : null),
    onMeta: (m) => updateSizeBadge(m.cols, m.rows, m.owned),
    onEnded: () => showEnded(),
    onFallback: () => {
      allowNative = false;
      if (running && shown && alive) startRenderer();
    },
  });

  function clearTimers() {
    clearTimeout(resizeTimer);
    resizeTimer = null;
    clearTimeout(blurTimer);
    blurTimer = null;
  }

  function stopTransport() {
    if (stream) { stream.stop(); stream = null; }
    if (vt) { vt.dispose(); vt = null; }
    nativeSlot.stop();
    mode = 'idle';
  }

  function disown(targetKey, keepalive = false) {
    if (!targetKey) return;
    sized = '';
    if (targetKey === shown) owned = false;
    if (mode === 'native' && targetKey === shown && !keepalive) {
      nativeSlot.disown();
      return;
    }
    if (mode === 'vt' && vt && targetKey === shown) {
      vt.disown(keepalive);
      return;
    }
    if (keepalive) {
      disownKeepalive({ key: targetKey });
      return;
    }
    post('/api/term/disown', { key: targetKey }).catch(() => {});
  }

  async function fitNow(forceMeasure = false, explicit = false) {
    const k = shown;
    if (!k || !alive || !running || !surface.root.isConnected) return;
    if (mode === 'native') {
      nativeSlot.schedule();
      if (explicit || canOwn()) nativeSlot.fit();
      return;
    }
    if (mode === 'vt') {
      vt?.fit(forceMeasure, explicit);
      return;
    }
    if (!explicit && !canOwn()) return;
    if (!explicit && surface.scroll.closest('.panel-sliding')) { fitSoon(forceMeasure); return; }
    const dims = surface.fitMetrics(forceMeasure);
    if (!dims) return;
    const sig = `${k} ${dims.cols}x${dims.rows}`;
    if (sig === inFlightSig) return;
    if (!explicit && !forceMeasure && owned && sig === sized) return;
    inFlightSig = sig;
    try {
      const res = await post('/api/term/resize', { key: k, cols: dims.cols, rows: dims.rows, own: true });
      sized = sig;
      if (shown === k) updateSizeBadge(res.cols ?? dims.cols, res.rows ?? dims.rows, res.owned ?? true);
    } catch (err) {
      sized = '';
      if (err.status !== 404 && err.status !== 409) toast(err.message, 'error');
    } finally {
      if (inFlightSig === sig) inFlightSig = '';
    }
  }

  function fitSoon(forceMeasure = false) {
    clearTimeout(resizeTimer);
    resizeTimer = setTimeout(() => fitNow(forceMeasure, false), RESIZE_MS);
  }

  const input = wireInput(surface, {
    ready: () => mode === 'sse' && Boolean(shown && alive),
    onInteract: () => {
      clearTimeout(blurTimer);
      blurTimer = null;
      if (!owned) fitNow(false, true);
    },
    onSend: async (text) => {
      const k = shown;
      if (!k) return;
      try {
        await post('/api/term/type', { key: k, text });
      } catch (err) {
        toast(err.message, 'error');
      }
    },
  });

  function startSSE(k) {
    mode = 'sse';
    surface.root.replaceChildren(surface.scroll);
    surface.clear();
    stream = connectTermStream({ key: k }, {
      onFrame: (out) => {
        if (shown !== k) return;
        surface.draw(out);
        updateSizeBadge(out.cols, out.rows, out.owned);
      },
      onEnded: () => { if (shown === k) showEnded(); },
      probe: async () => {
        if (shown !== k) return false;
        try {
          const out = await get('/api/term', { key: k });
          if (shown === k && !out.same) {
            surface.draw(out);
            updateSizeBadge(out.cols, out.rows, out.owned);
          }
          return true;
        } catch (err) {
          if (err.status === 404 || err.status === 409) {
            if (shown === k) showEnded();
            return false;
          }
          return true;
        }
      },
    });
    if (canOwn()) fitSoon(false);
  }

  function startRenderer() {
    stopTransport();
    const k = shown;
    if (!running || !k || !alive || !surface.root.isConnected) return;
    if (allowNative && hasNativeTerminal()) {
      mode = 'native';
      surface.root.replaceChildren(h('div', { class: 'tv-native-slot' }));
      nativeSlot.start();
      return;
    }
    if (allowVT && typeof WebSocket !== 'undefined') {
      mode = 'vt';
      surface.root.replaceChildren(vtHost);
      vt = createVTTerminal({
        host: vtHost,
        params: { key: k },
        isShell: false,
        canOwn,
        onMeta: (m) => { if (shown === k) updateSizeBadge(m.cols, m.rows, m.owned); },
        onEnded: () => { if (shown === k) showEnded(); },
        onInteract: () => {
          clearTimeout(blurTimer);
          blurTimer = null;
          if (!owned) fitNow(false, true);
        },
        onFallback: () => {
          allowVT = false;
          if (running && shown === k && alive) startSSE(k);
        },
      });
      return;
    }
    startSSE(k);
  }

  function show(k) {
    const prev = shown;
    if (prev && prev !== k && owned) disown(prev);
    shown = k;
    alive = Boolean(k);
    owned = false;
    sized = '';
    lastCols = 0;
    lastRows = 0;
    clearTimers();
    stopTransport();
    input.clear();
    fitBtn.hidden = true;
    surface.root.classList.remove('tv-fitted');
    if (!k) {
      nativeSlot.close();
      revealBtn.hidden = true;
      surface.root.replaceChildren(surface.scroll);
      surface.notice('Open a chat first.');
      return;
    }
    revealBtn.hidden = !onReveal;
    if (running) startRenderer();
  }

  new ResizeObserver(() => {
    if (running && alive) fitSoon(false);
  }).observe(surface.root);

  watchDisplayChange((force) => {
    if (running && alive) fitSoon(force);
  });

  window.addEventListener('agentdesk:screen-change', () => {
    if (running && alive) fitSoon(true);
  });

  window.addEventListener('agentdesk:term-fit', () => {
    if (running && alive) fitNow(true, true);
  });

  // Instant AppKit key-window notification (zero 120ms blur settle lag in Mac app).
  window.addEventListener('agentdesk:window-focus', (e) => {
    if (!running || !alive || !shown || mode === 'native') return;
    clearTimeout(blurTimer);
    blurTimer = null;
    if (e.detail?.focused) fitNow(false, false);
    else disown(shown);
  });

  window.addEventListener('focus', () => {
    if (mode === 'native') return; // Swift windowDidBecomeKey handles it at 0ms
    clearTimeout(blurTimer);
    blurTimer = null;
    if (running && alive && shown) fitNow(false, false);
  });

  window.addEventListener('blur', () => {
    if (mode === 'native' || !running || !alive || !shown) return;
    clearTimeout(blurTimer);
    const target = shown;
    blurTimer = setTimeout(() => {
      blurTimer = null;
      if (!document.hasFocus() && shown === target) disown(target);
    }, BLUR_DISOWN_MS);
  });

  document.addEventListener('visibilitychange', () => {
    if (!running || !alive || !shown) return;
    if (document.hidden) disown(shown);
    else if (document.hasFocus()) fitNow(false, false);
  });

  window.addEventListener('pagehide', () => {
    if (shown && owned) disown(shown, true);
  });

  return {
    root: surface.root,
    actions,
    start: () => {
      const was = running;
      running = true;
      const k = key();
      if (k !== shown) show(k);
      else if (!was) {
        alive = Boolean(k);
        revealBtn.hidden = !alive || !onReveal;
        if (alive) startRenderer();
      } else if (alive && mode === 'idle') {
        startRenderer();
      } else if (alive && canOwn()) {
        fitSoon(false);
      }
    },
    stop: () => {
      const target = shown;
      const wasOwned = owned;
      running = false;
      clearTimers();
      stopTransport();
      if (target && wasOwned) disown(target);
    },
    reset: () => {
      const target = shown;
      const wasOwned = owned;
      shown = null;
      alive = false;
      owned = false;
      sized = '';
      lastCols = 0;
      lastRows = 0;
      clearTimers();
      stopTransport();
      nativeSlot.close();
      input.clear();
      fitBtn.hidden = true;
      revealBtn.hidden = true;
      surface.root.classList.remove('tv-fitted');
      surface.root.replaceChildren(surface.scroll);
      surface.clear();
      if (target && wasOwned) disown(target);
    },
  };
}
