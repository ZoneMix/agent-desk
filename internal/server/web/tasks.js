// Background tasks a Claude chat runs (shells, monitors, workflows): a chip
// in the pane header while any run, and the panel's Tasks view, read only.
// Agent Desk never stops them; the agent does, or they finish. Background
// helpers are under Helpers.
import { get } from './api.js';
import { ago, h } from './dom.js';

const LIST_MS = 4000;
const KIND = { shell: 'Shell', monitor: 'Monitor', workflow: 'Workflow' };
const TONE = { running: 'working', done: 'done', failed: 'failed', stopped: 'stopped' };
const ENDED = { done: 'finished', failed: 'failed', stopped: 'stopped' };

export const tasksLabel = (n) => `${n} task${n === 1 ? '' : 's'}`;

function when(t) {
  if (t.state === 'running') return ago(t.started) === 'now' ? 'just started' : `running ${ago(t.started)}`;
  const at = ago(t.ended || t.started);
  return `${ENDED[t.state] ?? t.state} ${at === 'now' ? 'just now' : `${at} ago`}`;
}

// The header chip while tasks run; onOpen() shows the Tasks view.
export function taskChip(c, onOpen) {
  const n = c?.kind === 'agent' && c.agent === 'claude' ? c.tasks ?? 0 : 0;
  if (!n) return null;
  return h('button', { type: 'button', class: 'chip helpers-chip tasks-chip', title: `${tasksLabel(n)} running in the background. Show them`, onclick: onOpen },
    h('span', { class: 'status-dot tone-working' }), tasksLabel(n));
}

const muted = (text) => h('p', { class: 'panel-empty' }, text);

function rowFor(t) {
  const title = t.description || t.command || KIND[t.kind] || 'Task';
  return h('div', { class: 'tk-row', title: t.command || title },
    h('span', { class: `status-dot tone-${TONE[t.state] ?? 'stopped'}` }),
    h('span', { class: 'hv-main' },
      h('span', { class: 'hv-desc' }, title),
      t.command && t.command !== title ? h('code', { class: 'tk-cmd' }, t.command) : null,
      h('span', { class: 'hv-meta' }, h('span', { class: 'hp-type' }, KIND[t.kind] ?? t.kind), h('span', {}, when(t)))));
}

// key(): the chat's key.
export function createTasksView({ key }) {
  const body = h('div', { class: 'hv-body tk-body' });
  const root = h('div', { class: 'hv tk', 'aria-label': 'Background tasks' }, body);
  let timer = null;
  let running = false;

  async function load() {
    clearTimeout(timer);
    timer = null;
    const k = key();
    if (!running || !k) return;
    try {
      const list = (await get('/api/tasks', { key: k })).tasks ?? [];
      if (key() !== k) return; // the chat changed meanwhile
      const live = list.filter((t) => t.state === 'running');
      const past = list.filter((t) => t.state !== 'running');
      body.replaceChildren(...(list.length ? [
        live.length ? h('h3', { class: 'tk-head' }, `Running (${live.length})`) : null, ...live.map(rowFor),
        past.length ? h('h3', { class: 'tk-head' }, 'Finished') : null, ...past.map(rowFor),
      ].filter(Boolean) : [muted('No background tasks. When this chat runs a command or a watcher in the background, it shows here. Background helpers are under Helpers.')]));
    } catch (err) {
      body.replaceChildren(muted(err.status === 404 ? 'This engine does not list background tasks yet.' : err.message));
    }
    if (running) timer = setTimeout(load, LIST_MS);
  }

  return {
    root,
    start: () => { if (!running) { running = true; load(); } },
    stop: () => { running = false; clearTimeout(timer); },
    reset: () => { body.replaceChildren(); },
  };
}
