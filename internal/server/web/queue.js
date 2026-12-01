// Messages waiting for their agent, in a bar over the message box. The
// engine keeps each chat's queue (queue.json in its state folder) and sends
// the messages itself, one at a time once the agent is at its prompt, even
// with no window open. This is only a view of it: the queue arrives with
// each chat in the live state, so every pane and window shows the same
// one, and each change is a request the engine confirms.
//
// The bar is a count over one line per message, cut short with an
// ellipsis, in a list of capped height that scrolls and keeps the newest in
// view. A click on a message takes it back into the box to edit.
import { queueLabel } from './attach.js';
import { h, icon } from './dom.js';

export const MAX_QUEUE = 20; // the engine's limit per chat
const END_PX = 4; // this close to the bottom of the list counts as at its end

const waiting = (q) => q.state === 'waiting';
const onItsWay = (q) => q.state === 'sending' || q.state === 'sent';

// ctx: key(), chat(), call(path, body) -> Promise<object|null> (null when
//   the engine did not take it; the reason has been shown), interrupt(),
//   pending(text, on) (the dim bubble in the transcript),
//   edit(text) (a message taken back: into the box, after what is typed),
//   beforeEdit() (save the draft first, so the engine joins the right one)
export function createQueue(ctx) {
  const items = () => ctx.chat()?.queue ?? [];
  const call = (path, body = {}) => ctx.call(path, { key: ctx.key(), ...body });
  let bubbles = new Map(); // id -> text shown as a dim bubble
  let bubblesFor = null;
  let drawn = ''; // what the bar shows, so live updates redraw only on a change
  let shown = { key: null, ids: new Set() }; // rows drawn before: only new ones slide in

  // The dim bubble follows the engine: on once a message is on its way, off
  // if it goes back to waiting. Once picked up it stays until the
  // transcript has it.
  function sync() {
    const k = ctx.key();
    if (k !== bubblesFor) {
      bubbles = new Map();
      bubblesFor = k;
    }
    const list = items();
    list.forEach((q) => {
      if (onItsWay(q) && !bubbles.has(q.id)) {
        bubbles.set(q.id, q.text);
        ctx.pending(q.text, true);
      } else if (waiting(q) && bubbles.has(q.id)) {
        bubbles.delete(q.id);
        ctx.pending(q.text, false);
      }
    });
    const ids = new Set(list.map((q) => q.id));
    [...bubbles.keys()].filter((id) => !ids.has(id)).forEach((id) => bubbles.delete(id));
  }

  // Send this one next, now: a working agent is interrupted first, and the
  // engine sends it as soon as the agent is back at its prompt.
  async function sendNow(id) {
    if (!(await call('/api/queue/first', { id }))) return;
    if (ctx.chat()?.state === 'working') ctx.interrupt();
  }

  // The engine moves the message into the chat's draft in one step; the box
  // shows it once the engine answers. Nothing typed is lost either way.
  async function takeBack(id) {
    ctx.beforeEdit?.();
    const out = await call('/api/queue/pull', id ? { id } : {});
    if (typeof out?.text === 'string') ctx.edit(out.text);
  }

  function row(q, fresh) {
    const why = q.error ? `\n\nNot sent yet (${q.error}). It tries again shortly.` : '';
    return h('div', { class: `queued${q.error ? ' refused' : ''}${fresh ? ' new' : ''}` },
      h('button', { type: 'button', class: 'queued-text', title: `${q.text}${why}\n\nClick to edit`, onclick: () => takeBack(q.id) }, queueLabel(q.text)),
      h('button', { type: 'button', class: 'ghost', title: 'Send now', 'aria-label': 'Send now', onclick: () => sendNow(q.id) }, icon('up', 'icon tiny')),
      h('button', { type: 'button', class: 'ghost', title: 'Remove', 'aria-label': 'Remove', onclick: () => call('/api/queue/remove', { id: q.id }) }, icon('close', 'icon tiny')));
  }

  const head = (n) => h('div', { class: 'queue-head' },
    h('span', { class: 'queue-label' }, 'Queued'),
    h('span', { class: 'queue-count', 'aria-label': `${n} waiting` }, String(n)),
    h('span', { class: 'spacer' }),
    n > 1 ? h('button', { type: 'button', class: 'queue-combine', title: 'Merge the waiting messages into one, sent next', onclick: () => call('/api/queue/combine') }, 'Combine') : null);

  // The list stays pinned to its newest message unless you scroll up. A
  // browser resets the scroll of a list taken out of the page and put back
  // (a layout change), so a resize puts a pinned list back at its end.
  let pinned = true;
  const atEnd = (el) => el.scrollHeight - el.scrollTop - el.clientHeight < END_PX;
  const toEnd = (el) => { el.scrollTop = el.scrollHeight; };
  const resized = typeof ResizeObserver === 'function'
    ? new ResizeObserver((entries) => entries.forEach((e) => { if (pinned) toEnd(e.target); }))
    : null; // no layout here (tests)

  // Fills root (the bar) with what waits; it is hidden when nothing does.
  // The list keeps its scroll unless new messages arrive or it sat at its
  // end, when the newest come into view.
  function render(root) {
    const k = ctx.key();
    const list = items().filter(waiting);
    root.hidden = !list.length;
    const sig = JSON.stringify([k, list.map((q) => [q.id, q.text, q.error ?? ''])]);
    if (sig === drawn) return;
    drawn = sig;
    const old = root.querySelector?.('.queue-list');
    const before = shown.key === k ? shown.ids : null; // null: a new chat, nothing slides in
    const grew = Boolean(before) && list.some((q) => !before.has(q.id));
    if (!before || grew) pinned = true;
    const rows = h('div', {
      class: 'queue-list',
      onscroll: (e) => {
        pinned = atEnd(e.currentTarget);
        e.currentTarget.classList?.toggle('clipped', e.currentTarget.scrollTop > 0); // a row cut at the top fades out
      },
    },
      list.map((q) => row(q, Boolean(before) && !before.has(q.id))));
    root.replaceChildren(...(list.length ? [head(list.length), rows] : []));
    if (pinned || !old) toEnd(rows);
    else rows.scrollTop = old.scrollTop;
    resized?.disconnect();
    resized?.observe(rows);
    shown = { key: k, ids: new Set(list.map((q) => q.id)) };
  }

  return {
    sync,
    render,
    destroy: () => { resized?.disconnect(); },
    full: () => items().length >= MAX_QUEUE,
    // The engine sends it at once if the agent is at its prompt, or keeps
    // it waiting. Resolves to its answer, or null if it did not take it.
    add: (text) => call('/api/queue/add', { text }),
    // Up in an empty box takes the newest waiting message back to edit.
    // False when there is none to take.
    pullLast: () => {
      const list = items();
      const last = list[list.length - 1];
      if (!last || !waiting(last)) return false;
      takeBack(last.id);
      return true;
    },
  };
}
