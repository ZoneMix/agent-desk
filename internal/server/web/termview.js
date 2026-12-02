// Live Rex terminal views: either a chat's own shell (a Rex pane started in
// its folder and sized to fill the panel), or the agent's own live Rex pane
// (streamed in real time and dynamically sized to Agent Desk while active,
// releasing ownership back to Rex.app whenever you switch away).
import { get, post } from './api.js';
import { h, icon, toast } from './dom.js';
import { connectTermStream, createSurface, watchDisplayChange, wireInput } from './termsurface.js';

export { bytesFor, fitSize, rowKey } from './termsurface.js';

const RESIZE_MS = 100; // panel slide and divider drag settle time
const BLUR_DISOWN_MS = 120; // brief settle before releasing Rex width ownership on window blur

// Each chat's shells, by chat key and shell id (none for the first), for
// this page's life.
const shells = new Map();
const slot = (k, id) => (id ? `${k}#${id}` : k);
// Shells asked of the engine once this page life (after a reload, the
// engine still knows the terminals the page showed).
const looked = new Set();

// The terminal's text follows the app's zoom; clean up legacy storage key.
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

// key(): the front chat (null shows nothing). id: which of the chat's
// shells this view shows (none for the first). label: what it is called.
export function createTermView({ key, id = '', label = 'Terminal', onEnded = () => {} }) {
  const which = id ? { id } : {};
  const surface = createSurface(label);
  const closeBtn = h('button', { type: 'button', class: 'icon-btn tv-close', title: 'Close this terminal pane in Rex', 'aria-label': 'Close terminal',
    onclick: () => closeShell() }, icon('power'));
  let running = false;
  let stream = null;
  let shown = null;
  let opening = false;
  let sized = '';
  let inFlightSig = '';
  let resizeTimer = null;

  const shell = () => (shown ? shells.get(slot(shown, id)) ?? null : null);
  const hasShell = (k) => shells.has(slot(k, id));

  const input = wireInput(surface, {
    ready: () => Boolean(shell()),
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

  function stopStream() {
    if (stream) { stream.stop(); stream = null; }
  }

  async function fitShell(forceMeasure = false) {
    const s = shell();
    if (!running || !s || !surface.root.isConnected) return;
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
    stopStream();
    closeBtn.hidden = true;
    surface.notice(text, h('button', { type: 'button', class: 'btn small', onclick: () => openShell() }, icon('terminal', 'icon tiny'), 'Open a terminal'));
  }

  function startStream() {
    stopStream();
    const s = shell();
    if (!running || !s || !surface.root.isConnected) return;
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
  }

  async function openShell() {
    const k = key();
    if (!k) return;
    try {
      shells.set(slot(k, id), (await post('/api/shell', { key: k, ...which })).shell);
      sized = '';
      show(k);
      fitShell(true);
    } catch (err) {
      showClosed(err.message);
    } finally {
      opening = false;
    }
  }

  function show(k) {
    shown = k;
    sized = '';
    stopStream();
    input.clear();
    if (!shell()) {
      if (opening) { surface.grid.replaceChildren(h('div', { class: 'tv-closed' }, h('p', {}, 'Opening a terminal...'))); return; }
      if (k && !looked.has(slot(k, id))) { find(k); return; }
      showClosed(k ? 'No terminal for this chat yet.' : 'Open a chat first.');
      if (k) onEnded();
      return;
    }
    closeBtn.hidden = false;
    surface.clear();
    if (running) {
      startStream();
      fitSoon(false);
    }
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
    stopStream();
    try { await post('/api/shell/close', { key: shown, ...which }); } catch (err) { toast(err.message, 'error'); }
    if (shells.get(slot(shown, id)) === s) shells.delete(slot(shown, id));
    showClosed('Terminal closed.');
    onEnded();
  }

  new ResizeObserver(() => { if (running) fitSoon(false); }).observe(surface.scroll);
  watchDisplayChange((force) => { if (running) fitSoon(force); });
  document.addEventListener('visibilitychange', () => { if (running && !document.hidden) fitSoon(false); });

  return {
    root: surface.root,
    actions: closeBtn,
    start: () => {
      running = true;
      if (key() !== shown) show(key());
      else {
        if (!stream && shell()) startStream();
        fitSoon(false);
      }
    },
    stop: () => {
      running = false;
      clearTimeout(resizeTimer);
      resizeTimer = null;
      stopStream();
    },
    reset: () => {
      shown = null;
      sized = '';
      stopStream();
      input.clear();
      surface.clear();
    },
    willOpen: () => { opening = Boolean(key() && !hasShell(key())); },
    open: () => { if (key() && !hasShell(key())) openShell(); else opening = false; },
    close: () => (shell() ? closeShell() : Promise.resolve()),
  };
}

// The agent's own live Rex pane: streamed in real time over rexstream, fitted
// to Agent Desk's active panel width while focused, and cleanly disowned back
// to Rex.app's own width whenever you switch away or close the panel.
export function createRexView({ key, label = 'Rex', onReveal = null }) {
  const surface = createSurface(label, 'tv-rex');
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

  function clearTimers() {
    clearTimeout(resizeTimer);
    resizeTimer = null;
    clearTimeout(blurTimer);
    blurTimer = null;
  }

  function stopStream() {
    if (stream) { stream.stop(); stream = null; }
  }

  function disown(targetKey, keepalive = false) {
    if (!targetKey) return;
    sized = '';
    if (targetKey === shown) owned = false;
    if (keepalive) {
      disownKeepalive({ key: targetKey });
      return;
    }
    post('/api/term/disown', { key: targetKey }).catch(() => {});
  }

  async function fitNow(forceMeasure = false, explicit = false) {
    const k = shown;
    if (!k || !alive || !running || !surface.root.isConnected) return;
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
    ready: () => Boolean(shown && alive),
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

  function startStream() {
    stopStream();
    const k = shown;
    if (!running || !k || !alive || !surface.root.isConnected) return;
    stream = connectTermStream({ key: k }, {
      onFrame: (out) => {
        if (shown !== k) return;
        surface.draw(out);
        updateSizeBadge(out.cols, out.rows, out.owned);
      },
      onEnded: () => {
        if (shown !== k) return;
        alive = false;
        owned = false;
        fitBtn.hidden = true;
        revealBtn.hidden = true;
        surface.notice('This agent is no longer running in Rex.');
      },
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
            if (shown === k) {
              alive = false;
              owned = false;
              fitBtn.hidden = true;
              revealBtn.hidden = true;
              surface.notice('This agent is no longer running in Rex.');
            }
            return false;
          }
          return true;
        }
      },
    });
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
    stopStream();
    input.clear();
    fitBtn.hidden = true;
    surface.root.classList.remove('tv-fitted');
    if (!k) {
      revealBtn.hidden = true;
      surface.notice('Open a chat first.');
      return;
    }
    revealBtn.hidden = !onReveal;
    surface.clear();
    if (running) {
      startStream();
      if (canOwn()) fitSoon(false);
    }
  }

  new ResizeObserver(() => {
    if (running && alive) fitSoon(false);
  }).observe(surface.scroll);

  watchDisplayChange((force) => {
    if (running && alive) fitSoon(force);
  });

  window.addEventListener('focus', () => {
    clearTimeout(blurTimer);
    blurTimer = null;
    if (running && alive && shown) fitNow(false, false);
  });

  window.addEventListener('blur', () => {
    if (!running || !alive || !shown) return;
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
        if (alive) {
          startStream();
          if (canOwn()) fitSoon(false);
        }
      } else if (alive) {
        if (!stream) startStream();
        if (canOwn()) fitSoon(false);
      }
    },
    stop: () => {
      const target = shown;
      const wasOwned = owned;
      running = false;
      clearTimers();
      stopStream();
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
      stopStream();
      input.clear();
      fitBtn.hidden = true;
      revealBtn.hidden = true;
      surface.root.classList.remove('tv-fitted');
      surface.clear();
      if (target && wasOwned) disown(target);
    },
  };
}
