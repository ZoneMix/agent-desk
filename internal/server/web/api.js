// Calls to the Agent Desk engine. Errors carry the engine's message and the
// HTTP status. Failures that point at a fault (no answer, a 5xx, a 4xx that
// isn't an expected refusal) are reported so an agent can look into them.
import { reportError } from './errors.js';

// Refusals that are part of normal use, not faults: a lookup that finds
// nothing (404), an agent busy or not at its prompt (409), and bypass
// refused over the token (403 on the bypass routes).
const BYPASS_ROUTES = new Set(['/api/bypass', '/api/new', '/api/threads/new']);
const expected = (path, status) => status === 404 || status === 409 || (status === 403 && BYPASS_ROUTES.has(path));

const parse = (method, path) => async (res) => {
  const body = await res.json().catch(() => ({}));
  if (res.ok) return body;
  const message = body.error ?? `request failed (${res.status})`;
  if (!expected(path, res.status)) {
    reportError({ message: `${method} ${path} ${res.status}: ${message}`, endpoint: path, status: res.status }, message);
  }
  const err = new Error(message);
  err.status = res.status;
  throw err;
};

// The engine didn't answer at all.
const unreachable = (method, path) => (err) => {
  const message = 'Agent Desk did not answer. It may be restarting.';
  reportError({ message: `${method} ${path}: no answer (${err.message})`, stack: err.stack, endpoint: path }, message);
  throw new Error(message);
};

export const get = (path, params = {}) =>
  fetch(`${path}?${new URLSearchParams(params)}`, { credentials: 'same-origin' })
    .then(parse('GET', path), unreachable('GET', path));

export const post = (path, body = {}) =>
  fetch(path, {
    method: 'POST', credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  }).then(parse('POST', path), unreachable('POST', path));

// One image as the raw request body; resolves to { name, path }.
export const upload = (blob) =>
  fetch('/api/upload', {
    method: 'POST', credentials: 'same-origin',
    headers: { 'Content-Type': blob.type || 'application/octet-stream' }, body: blob,
  }).then(parse('POST', '/api/upload'), unreachable('POST', '/api/upload'));
