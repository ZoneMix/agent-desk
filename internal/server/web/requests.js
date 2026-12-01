// Requests: every message the person sends in a chat, kept by the engine
// as a request with its progress, so none is lost (not after a compaction,
// not over time). A count chip in the chat's header, the side panel's
// Requests view for a chat, and the project's roll-up of its chats.
import { get, post } from './api.js';
import { h, icon, toast } from './dom.js';
import { heightOf, slideFrom, smooth } from './disclose.js';
import { popover } from './menus.js';
import { fadeIn } from './panelmotion.js';
import { chipText, progress, sections, signature, statusChoices, visible } from './requestlist.js';
import { renderEntries } from './requestrows.js';

const REFRESH_MS = 4000;
const FILTER_KEY = 'agentdesk.requests.filter';

const muted = (text) => h('p', { class: 'panel-empty' }, text);

function savedFilter() {
  try { return localStorage.getItem(FILTER_KEY) === 'all' ? 'all' : 'open'; } catch { return 'open'; }
}
function saveFilter(f) {
  try { localStorage.setItem(FILTER_KEY, f); } catch { /* storage blocked: lasts this visit */ }
}

// The header chip: done of total, opening the Requests view.
export function requestsChip(c, onOpen) {
  const t = c?.kind === 'agent' ? chipText(c.requests) : null;
  if (!t) return null;
  return h('button', { type: 'button', class: `chip requests-chip${t.allDone ? ' all-done' : ''}`, title: t.title, 'aria-label': t.title, onclick: onOpen },
    icon('todo', 'icon tiny'), t.text);
}

function progressBar(counts) {
  const p = progress(counts);
  const fill = h('span', { class: 'rq-fill' });
  fill.style.setProperty('--share', String(p.share));
  return h('div', { class: 'rq-progress' }, h('span', { class: 'rq-count' }, p.label), h('span', { class: 'rq-bar', 'aria-hidden': 'true' }, fill));
}

function filterButtons(filter, onPick) {
  return h('div', { class: 'rq-filter', role: 'group', 'aria-label': 'Show' }, ['open', 'all'].map((f) => h('button', {
    type: 'button', class: `rq-filter-btn${filter === f ? ' on' : ''}`, 'aria-pressed': String(filter === f), onclick: () => onPick(f),
  }, f === 'open' ? 'Open' : 'All')));
}

// The shared list machinery: rows, the status menu, editing in place.
// load(): resolves to the data to draw; draw(data, ctx): the view's nodes.
function createList({ load, draw, empty }) {
  const body = h('div', { class: 'rq-body' });
  const root = h('div', { class: 'rq' }, body);
  let timer = null;
  let running = false;
  let drawn = null;
  let data = null;
  let filter = savedFilter();
  let editing = null; // the id being edited
  const seen = new Set();

  async function write(path, payload) {
    try {
      await post(path, payload);
    } catch (err) {
      toast(err.message, 'error');
      return false;
    }
    refresh(true);
    return true;
  }

  const ctx = {
    filter: () => filter,
    setFilter: (f) => { filter = f; saveFilter(f); paint(true); },
    editing: () => editing,
    pickStatus: (it, anchor) => popover(anchor, statusChoices(it), (c) => {
      if (c.value !== it.status) write('/api/todos/edit', { chat: it.chat, id: it.id, status: c.value });
    }, { title: `#${it.id}`, align: 'left' }),
    edit: (it) => { editing = it.id; paint(true); body.querySelector('.rq-editbox')?.focus(); },
    cancelEdit: () => { editing = null; paint(true); },
    saveEdit: async (it, text) => {
      if (!text.trim() || text.trim() === it.text) { ctx.cancelEdit(); return; }
      if (await write('/api/todos/edit', { chat: it.chat, id: it.id, text })) editing = null;
    },
    write,
  };

  // Redraw when something shown changed; rows new since the last draw fade in.
  function paint(force = false) {
    if (!data) return;
    const sig = `${signature(data)}|${filter}|${editing}`;
    if (!force && sig === drawn) return;
    if (editing && !force) return; // keep the words being typed
    drawn = sig;
    const from = heightOf(body);
    const nodes = draw(data, ctx);
    body.replaceChildren(...(nodes.length ? nodes : [muted(empty)]));
    if (force) slideFrom(body, from);
    for (const row of body.querySelectorAll('.rq-row')) {
      if (seen.size && !seen.has(row.dataset.id)) fadeIn(row);
    }
    body.querySelectorAll('.rq-row').forEach((row) => seen.add(row.dataset.id));
    body.querySelectorAll('details.rq-earlier').forEach(smooth);
  }

  async function refresh(force = false) {
    clearTimeout(timer);
    timer = null;
    if (!running) return;
    try {
      data = await load();
      paint(force);
    } catch (err) {
      data = null;
      drawn = null;
      body.replaceChildren(muted(err.message));
    }
    if (running) timer = setTimeout(() => refresh(), REFRESH_MS);
  }

  return {
    root, ctx,
    start: () => { if (!running) { running = true; refresh(); } },
    stop: () => { running = false; clearTimeout(timer); },
    reset: () => { data = null; drawn = null; editing = null; seen.clear(); body.replaceChildren(); },
  };
}

function gateSwitches(data, ctx, key) {
  if (!data.known) return null;
  const chatBox = h('input', { type: 'checkbox', checked: data.gateOn && data.gateAllOn, disabled: !data.gateAllOn });
  chatBox.addEventListener('change', () => ctx.write('/api/todos/settings', { key, on: chatBox.checked }));
  const allBox = h('input', { type: 'checkbox', checked: data.gateAllOn });
  allBox.addEventListener('change', () => ctx.write('/api/todos/settings', { all: true, on: allBox.checked }));
  return h('div', { class: 'rq-switches' },
    h('label', { class: 'rq-switch', title: 'When the agent stops with requests it has not finished or explained, Agent Desk sends it back to them once.' },
      chatBox, h('span', {}, 'Keep the agent working until these are done')),
    h('label', { class: 'rq-switch sub' }, allBox, h('span', {}, 'In every chat')));
}

// A box to add a request by hand. Made once per view, so a redraw while
// you type keeps your words and the focus.
function createAddBox(write, key) {
  const input = h('input', { type: 'text', class: 'rq-add-input', placeholder: 'Add a request', 'aria-label': 'Add a request', spellcheck: 'true' });
  input.addEventListener('keydown', async (e) => {
    if (e.key !== 'Enter' || !input.value.trim()) return;
    e.preventDefault();
    if (await write('/api/todos/add', { key: key(), text: input.value.trim() })) input.value = '';
  });
  return h('div', { class: 'rq-add' }, icon('plus', 'icon tiny'), input);
}

function earlierSection(entries, ctx) {
  if (!entries.length) return null;
  return h('details', { class: 'rq-earlier' },
    h('summary', {}, icon('chev', 'icon tiny'), `${entries.length} message${entries.length === 1 ? '' : 's'} from before tracking began`),
    h('div', { class: 'rq-list' }, renderEntries(entries, ctx)));
}

// The side panel's Requests view for one chat. key(): the chat's key.
export function createRequestsView({ key }) {
  let adder = null;
  const list = createList({
    load: () => get('/api/todos', { key: key() }),
    empty: 'No requests yet. Each message you send in this chat shows here, with its progress.',
    draw: (data, ctx) => {
      const { current, earlier } = sections(data.items);
      const shown = visible(current, ctx.filter());
      const head = h('div', { class: 'rq-head' }, progressBar(data.counts), filterButtons(ctx.filter(), ctx.setFilter));
      const rows = shown.length ? h('div', { class: 'rq-list' }, renderEntries(shown, ctx))
        : muted(current.length ? 'Everything you asked for here is done.' : 'No requests yet. Each message you send in this chat shows here, with its progress.');
      return [head, data.error ? h('p', { class: 'rq-error' }, data.error) : null, rows,
        ctx.filter() === 'all' ? earlierSection(earlier, ctx) : null,
        data.known ? (adder ??= createAddBox(ctx.write, key)) : null, gateSwitches(data, ctx, key())].filter(Boolean);
    },
  });
  return { root: list.root, start: list.start, stop: list.stop, reset: list.reset };
}

// A project's Requests tab: every chat in its folder, grouped. project(): its id.
export function createProjectRequestsView({ project }) {
  const list = createList({
    load: () => get('/api/todos/project', { project: project() }),
    empty: 'No requests yet. Messages sent in this project\'s chats show here, with their progress.',
    draw: (data, ctx) => {
      const groups = (data.chats ?? []).map((c) => {
        const shown = visible(sections(c.items).current, ctx.filter());
        if (!shown.length) return null;
        return h('section', { class: 'rq-group' },
          h('header', { class: 'rq-group-head' }, h('span', { class: 'rq-group-title', title: c.cwd }, c.title || 'Chat'),
            c.live ? null : h('span', { class: 'rq-tag' }, 'ended'), h('span', { class: 'rq-group-count' }, progress(c.counts).label)),
          h('div', { class: 'rq-list' }, renderEntries(shown, ctx)));
      }).filter(Boolean);
      const head = h('div', { class: 'rq-head' }, progressBar(data.counts), filterButtons(ctx.filter(), ctx.setFilter));
      if (!groups.length) return (data.chats ?? []).length ? [head, muted('Everything asked for in this project is done.')] : [];
      return [head, ...groups];
    },
  });
  return { root: list.root, start: list.start, stop: list.stop, reset: list.reset };
}
