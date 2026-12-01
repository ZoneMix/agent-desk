// Reports errors to the engine (POST /api/errors), which may set an agent to
// look into them. A report carries the error's message, its stack, the page
// route and the endpoint: never text the user typed, tokens or cookies.
import { markInvestigating, toast } from './dom.js';

const SAME_MS = 60 * 1000; // the same message at most once a minute
const WINDOW_MS = 60 * 1000;
const MAX_PER_WINDOW = 20; // and at most this many a minute overall
const MAX_MESSAGE = 500;
const MAX_STACK = 4000;
// Browser noise that is not a fault in Agent Desk.
const IGNORE = /ResizeObserver loop|Script error\.?$/i;

const lastSent = new Map();
let recent = [];
let build = ''; // the engine drops reports from an older build than its own

// app.js passes the build from each live state update.
export const setBuild = (b) => { build = b ?? build; };

// shownAs: the text of the error toast to mark when an agent takes it on.
export function reportError({ message, stack = '', endpoint = '', status = 0 }, shownAs = '') {
  const text = String(message ?? '').slice(0, MAX_MESSAGE);
  const now = Date.now();
  if (!text || IGNORE.test(text) || now - (lastSent.get(text) ?? 0) < SAME_MS) return;
  recent = recent.filter((t) => now - t < WINDOW_MS);
  if (recent.length >= MAX_PER_WINDOW) return;
  lastSent.set(text, now);
  recent.push(now);
  const body = {
    source: 'page', message: text, stack: String(stack ?? '').slice(0, MAX_STACK),
    route: location.hash, detail: { endpoint, status }, build,
  };
  // Plain fetch, so a failed report never reports itself.
  fetch('/api/errors', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
    .then((res) => (res.ok ? res.json() : null))
    .then((out) => { if (out?.investigating && shownAs) markInvestigating(shownAs); })
    .catch(() => {}); // the engine may not take reports yet: nothing to do
}

// Uncaught errors and rejected promises: a toast, and a report.
export function installErrorReports() {
  const fail = (message, stack) => {
    if (!message || IGNORE.test(message)) return;
    const shown = `Something went wrong: ${message}`;
    toast(shown, 'error');
    reportError({ message, stack }, shown);
  };
  window.addEventListener('error', (e) => fail(e.message, e.error?.stack ?? `${e.filename}:${e.lineno}:${e.colno}`));
  window.addEventListener('unhandledrejection', (e) => fail(e.reason?.message ?? String(e.reason), e.reason?.stack ?? ''));
}
