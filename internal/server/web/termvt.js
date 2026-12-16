// WebView and browser raw VT terminal backed by MIT-licensed ghostty-web
// (Ghostty's VT100 parser compiled to WebAssembly + HiDPI Canvas renderer)
// over Agent Desk's bidirectional /api/term/ws WebSocket.
import { DOUBLE_ESC_MS, MAX_COLS, MAX_ROWS, MIN_COLS, MIN_ROWS } from './termsurface.js';

const TERM_FONT = '"JetBrainsMono Nerd Font Mono", "JetBrainsMono NFM", "JetBrainsMonoNL Nerd Font Mono", "SF Mono", Menlo, monospace';
const BASE_FONT_PX = 12.75;
const WS_RETRY_MIN_MS = 500;
const WS_RETRY_MAX_MS = 2500;
const PALETTE_KEYS = [
  'black', 'red', 'green', 'yellow', 'blue', 'magenta', 'cyan', 'white',
  'brightBlack', 'brightRed', 'brightGreen', 'brightYellow', 'brightBlue', 'brightMagenta', 'brightCyan', 'brightWhite',
];

const encoder = new TextEncoder();
let ghosttyPromise = null;

async function loadGhostty() {
  if (!ghosttyPromise) {
    ghosttyPromise = (async () => {
      const mod = await import('./vendor/ghostty-web.js');
      const ghostty = await mod.Ghostty.load('/vendor/ghostty-vt.wasm');
      return { mod, ghostty };
    })().catch((err) => {
      ghosttyPromise = null;
      throw err;
    });
  }
  return ghosttyPromise;
}

export function buildGhosttyTheme(msg) {
  const bg = msg.bg || '#16171a';
  const fg = msg.fg || '#e6e6e6';
  const theme = {
    background: bg,
    foreground: fg,
    cursor: fg,
    cursorAccent: bg,
    selectionBackground: 'rgba(130, 170, 255, 0.28)',
  };
  if (Array.isArray(msg.palette)) {
    for (let i = 0; i < PALETTE_KEYS.length && i < msg.palette.length; i += 1) {
      if (msg.palette[i]) theme[PALETTE_KEYS[i]] = msg.palette[i];
    }
  }
  return theme;
}

// Create a live Ghostty WASM terminal bound to host element and WS params ({key} or {shell}).
export function createVTTerminal({ host, params, isShell = false, canOwn = () => true, onMeta = () => {}, onEnded = () => {}, onInteract = () => {}, onFallback = () => {} }) {
  let term = null;
  let fitAddon = null;
  let ws = null;
  let retryTimer = null;
  let delay = WS_RETRY_MIN_MS;
  let disposed = false;
  let ready = false;
  let gotInit = false;
  let owned = false;
  let lastResizeSig = '';
  let escAt = 0;
  let escTimer = null;

  const wsURL = () => {
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    return `${proto}//${location.host}/api/term/ws?${new URLSearchParams(params).toString()}`;
  };

  function sendJSON(obj) {
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify(obj));
      return true;
    }
    return false;
  }

  function applyTheme(msg) {
    if (!term) return;
    const theme = buildGhosttyTheme(msg);
    term.options.theme = theme;
    if (msg.bg) host.style.setProperty('--tv-bg', msg.bg);
    if (msg.fg) host.style.setProperty('--tv-fg', msg.fg);
  }

  function currentDims(forceMeasure = false) {
    if (!term || !fitAddon || !host.clientWidth || !host.clientHeight) return null;
    if (forceMeasure) term.renderer?.remeasureFont?.();
    const proposed = fitAddon.proposeDimensions?.();
    if (!proposed || !Number.isFinite(proposed.cols) || !Number.isFinite(proposed.rows)) return null;
    return {
      cols: Math.min(MAX_COLS, Math.max(MIN_COLS, proposed.cols)),
      rows: Math.min(MAX_ROWS, Math.max(MIN_ROWS, proposed.rows)),
    };
  }

  function fit(forceMeasure = false, explicit = false) {
    if (disposed || !ready) return;
    if (!explicit && !isShell && !canOwn()) return;
    if (!explicit && host.closest('.panel-sliding')) return;
    const dims = currentDims(forceMeasure);
    if (!dims) return;
    const sig = `${dims.cols}x${dims.rows}`;
    if (!explicit && !forceMeasure && owned && sig === lastResizeSig) return;
    lastResizeSig = sig;
    term.resize(dims.cols, dims.rows);
    sendJSON({ type: 'resize', cols: dims.cols, rows: dims.rows, own: true });
  }

  function disown(keepalive = false) {
    owned = false;
    lastResizeSig = '';
    if (!keepalive && sendJSON({ type: 'disown' })) return;
    try {
      fetch('/api/term/disown', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(params),
        keepalive: true,
      }).catch(() => {});
    } catch {
      // page unloading
    }
  }

  function scheduleRetry() {
    if (disposed) return;
    clearTimeout(retryTimer);
    const wait = delay;
    delay = Math.min(WS_RETRY_MAX_MS, Math.round(delay * 1.6));
    retryTimer = setTimeout(connectWS, wait);
  }

  function connectWS() {
    if (disposed || !term) return;
    if (ws) { try { ws.close(); } catch { /* ignore */ } ws = null; }
    const sock = new WebSocket(wsURL());
    sock.binaryType = 'arraybuffer';
    ws = sock;

    sock.onopen = () => {
      if (disposed || ws !== sock) { sock.close(); return; }
      delay = WS_RETRY_MIN_MS;
    };

    sock.onmessage = (ev) => {
      if (disposed || ws !== sock) return;
      if (ev.data instanceof ArrayBuffer) {
        term.write(new Uint8Array(ev.data));
        return;
      }
      let msg;
      try { msg = JSON.parse(ev.data); } catch { return; }
      if (msg.type === 'init') {
        gotInit = true;
        ready = true;
        owned = Boolean(msg.owned);
        applyTheme(msg);
        term.reset();
        if (msg.cols > 0 && msg.rows > 0) term.resize(msg.cols, msg.rows);
        onMeta({ cols: msg.cols, rows: msg.rows, owned });
        if (isShell || canOwn()) requestAnimationFrame(() => fit(false, false));
      } else if (msg.type === 'resize') {
        owned = Boolean(msg.owned);
        if (msg.cols > 0 && msg.rows > 0) {
          term.resize(msg.cols, msg.rows);
          if (owned) lastResizeSig = `${msg.cols}x${msg.rows}`;
        }
        onMeta({ cols: msg.cols, rows: msg.rows, owned });
      } else if (msg.type === 'theme') {
        applyTheme(msg);
      } else if (msg.type === 'ended') {
        dispose();
        onEnded(msg.reason ?? '');
      } else if (msg.type === 'error' && !gotInit) {
        dispose();
        onFallback();
      }
    };

    sock.onclose = () => {
      if (disposed || ws !== sock) return;
      ws = null;
      if (!gotInit) {
        dispose();
        onFallback();
        return;
      }
      scheduleRetry();
    };
  }

  function dispose() {
    if (disposed) return;
    disposed = true;
    ready = false;
    clearTimeout(retryTimer);
    clearTimeout(escTimer);
    if (ws) { try { ws.close(); } catch { /* ignore */ } ws = null; }
    if (fitAddon) { try { fitAddon.dispose(); } catch { /* ignore */ } fitAddon = null; }
    if (term) { try { term.dispose(); } catch { /* ignore */ } term = null; }
    host.replaceChildren();
  }

  loadGhostty().then(({ mod, ghostty }) => {
    if (disposed) return;
    term = new mod.Terminal({
      cols: 80,
      rows: 24,
      fontFamily: TERM_FONT,
      fontSize: BASE_FONT_PX,
      cursorBlink: false,
      cursorStyle: 'block',
      scrollback: 10000,
      theme: buildGhosttyTheme({}),
      ghostty,
    });
    fitAddon = new mod.FitAddon();
    term.loadAddon(fitAddon);
    host.replaceChildren();
    term.open(host);

    term.attachCustomKeyEventHandler((e) => {
      if (e.type !== 'keydown') return true;
      if (e.metaKey) {
        if (e.key.toLowerCase() === 'c' && term.hasSelection?.()) {
          const sel = term.getSelection?.() ?? '';
          if (sel) navigator.clipboard?.writeText?.(sel).catch(() => {});
          return false;
        }
        return false; // keep Cmd shortcuts with Agent Desk
      }
      if (e.key === 'Escape') {
        if (Date.now() - escAt < DOUBLE_ESC_MS) {
          clearTimeout(escTimer);
          escAt = 0;
          term.blur();
          return false;
        }
        escAt = Date.now();
        escTimer = setTimeout(() => {
          if (ws && ws.readyState === WebSocket.OPEN) ws.send(encoder.encode('\x1b'));
        }, DOUBLE_ESC_MS);
        return false;
      }
      return true;
    });

    term.onData((data) => {
      if (disposed || !data) return;
      onInteract();
      if (ws && ws.readyState === WebSocket.OPEN) ws.send(encoder.encode(data));
    });

    host.addEventListener('mousedown', () => onInteract());
    connectWS();
  }).catch(() => {
    if (!disposed) {
      dispose();
      onFallback();
    }
  });

  return {
    fit,
    disown,
    focus: () => term?.focus?.(),
    dispose,
    isOwned: () => owned,
  };
}
