// Subagents ("helpers") a chat runs: a chip in the pane header, and the
// panel's Helpers tab: the list, then one helper's conversation, read only
// (helpers take messages only from their parent, so there's no composer).
import { get } from './api.js';
import { ago, h, icon } from './dom.js';
import { renderMessages } from './messages.js';

const LIST_MS = 5000;
const DETAIL_MS = 3000;
const STICK_PX = 120;
const TONE = { running: 'working', done: 'done', stopped: 'stopped' };

const plural = (n) => `${n} helper${n === 1 ? '' : 's'}`;
const muted = (text) => h('p', { class: 'panel-empty' }, text);

function when(x) {
  if (x.state === 'running') return ago(x.started) === 'now' ? 'just started' : `running ${ago(x.started)}`;
  if (x.state === 'done') return ago(x.active) === 'now' ? 'done just now' : `done ${ago(x.active)} ago`;
  return 'stopped';
}

const list = async (key) => (await get('/api/helpers', { key })).helpers ?? [];

// One per pane. It remembers whether the chat has had helpers, so a muted
// button stays after the running ones finish. onChange() redraws the header;
// onOpen() opens the panel on its Helpers tab.
export function createHelperChip(onChange, onOpen) {
  let forKey = null;
  let running = -1;
  let known = 0;

  function check(c) {
    const n = c.helpers ?? 0;
    if (c.key === forKey && n === running) return;
    forKey = c.key;
    running = n;
    list(c.key).then((all) => {
      if (all.length !== known) { known = all.length; onChange(); }
    }).catch(() => {}); // a chat without helper data just shows no button
  }

  return (c) => {
    if (c?.kind !== 'agent' || c.agent !== 'claude') return null;
    check(c);
    const n = c.helpers ?? 0;
    if (n > 0) {
      return h('button', { type: 'button', class: 'chip helpers-chip', title: `${plural(n)} running. Show them`, onclick: onOpen },
        h('span', { class: 'status-dot tone-working' }), plural(n));
    }
    return known ? h('button', { type: 'button', class: 'icon-btn helpers-btn', title: 'Helpers', 'aria-label': 'Helpers', onclick: onOpen }, icon('helpers')) : null;
  };
}

// key(): the parent chat's key.
export function createHelpersView({ key }) {
  const body = h('div', { class: 'hv-body' });
  const root = h('div', { class: 'hv' }, body);
  let open = null; // the helper being read
  let timer = null;
  let running = false;
  let stick = true;

  function rowFor(x) {
    return h('button', { type: 'button', class: 'hv-row', title: x.description, onclick: () => { open = x; stick = true; load(); } },
      h('span', { class: `status-dot tone-${TONE[x.state] ?? 'stopped'}` }),
      h('span', { class: 'hv-main' }, h('span', { class: 'hv-desc' }, x.description || 'Helper'),
        h('span', { class: 'hv-meta' }, x.type ? h('span', { class: 'hp-type' }, x.type) : null, h('span', {}, when(x)), x.background ? h('span', {}, 'in the background') : null)));
  }

  async function showList(k) {
    const all = await list(k);
    const sorted = [...all.filter((x) => x.state === 'running'), ...all.filter((x) => x.state !== 'running')];
    body.replaceChildren(...(sorted.length ? sorted.map(rowFor) : [muted('No helpers yet. When this chat starts subagents, they show here.')]));
    return LIST_MS;
  }

  async function showOne(k) {
    const out = await get('/api/helpers', { key: k, id: open.id });
    const x = out.helper ?? open;
    const scroller = body.querySelector('.hv-scroll');
    if (scroller) stick = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < STICK_PX;
    const messages = h('div', { class: 'messages' }, renderMessages(out.messages ?? [], { key: `helper:${k}:${x.id}`, agent: 'claude' }));
    const next = h('div', { class: 'hv-scroll' }, messages);
    body.replaceChildren(
      h('header', { class: 'hv-head' },
        h('button', { type: 'button', class: 'icon-btn', title: 'Back to helpers', 'aria-label': 'Back to helpers', onclick: () => { open = null; load(); } }, icon('back')),
        h('div', { class: 'hv-main' }, h('span', { class: 'hv-desc' }, x.description || 'Helper'),
          h('span', { class: 'hv-meta' }, x.type ? h('span', { class: 'hp-type' }, x.type) : null, h('span', {}, when(x)), h('span', {}, 'Read only')))),
      next);
    next.scrollTop = stick ? next.scrollHeight : scroller?.scrollTop ?? 0;
    return x.state === 'running' ? DETAIL_MS : 0;
  }

  async function load() {
    clearTimeout(timer);
    timer = null;
    const k = key();
    if (!running || !k) return;
    let again = LIST_MS;
    try {
      again = open ? await showOne(k) : await showList(k);
    } catch (err) {
      body.replaceChildren(muted(err.message));
    }
    if (running && again) timer = setTimeout(load, again);
  }

  return {
    root,
    start: () => { if (!running) { running = true; load(); } },
    stop: () => { running = false; clearTimeout(timer); },
    reset: () => { open = null; body.replaceChildren(); },
  };
}
