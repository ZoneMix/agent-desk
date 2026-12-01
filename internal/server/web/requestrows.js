// One request as a row: its status chip (a menu to change it), its words
// (clamped, the rest a click away), when it was asked and the agent's note.
// A message sent as a list shows its parts beneath it.
import { heightOf, slideFrom } from './disclose.js';
import { ago, h, icon } from './dom.js';
import { STATUS } from './requestlist.js';

const CLAMP_CHARS = 220; // longer words show clamped, with "More"

function when(it) {
  const asked = ago(it.asked);
  const parts = [asked === 'now' ? 'just now' : `${asked} ago`];
  if (it.status === 'done' && it.updated) parts.push(`done ${ago(it.updated) === 'now' ? 'just now' : `${ago(it.updated)} ago`}`);
  return parts.join(', ');
}

function meta(it) {
  return h('div', { class: 'rq-meta' },
    h('span', { class: 'rq-id' }, `#${it.id}`),
    h('span', {}, when(it)),
    it.from === 'agent' ? h('span', { class: 'rq-tag' }, 'added by the agent') : null,
    it.carried ? h('span', { class: 'rq-tag' }, 'from the earlier session') : null,
    it.by === 'you' && it.status === 'dropped' ? h('span', {}, 'dropped by you') : null);
}

function words(it) {
  const long = (it.text ?? '').length > CLAMP_CHARS || (it.text ?? '').split('\n').length > 3;
  const text = h('div', { class: `rq-text${long ? ' clamped' : ''}` }, it.text);
  if (!long) return text;
  const more = h('button', { type: 'button', class: 'rq-more' }, 'More');
  more.addEventListener('click', () => {
    const from = heightOf(text);
    const open = text.classList.toggle('clamped');
    more.textContent = open ? 'More' : 'Less';
    slideFrom(text, from);
  });
  return h('div', {}, text, more);
}

function editor(it, ctx) {
  const box = h('textarea', { class: 'rq-editbox', rows: 3, 'aria-label': `Edit request ${it.id}`, spellcheck: 'true' });
  box.value = it.text ?? '';
  const save = () => ctx.saveEdit(it, box.value);
  box.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); save(); }
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); ctx.cancelEdit(); }
  });
  return h('div', { class: 'rq-editing' }, box,
    h('div', { class: 'rq-edit-actions' },
      h('button', { type: 'button', class: 'btn', onclick: () => ctx.cancelEdit() }, 'Cancel'),
      h('button', { type: 'button', class: 'btn primary', onclick: save }, 'Save')));
}

function row(it, ctx, part = false) {
  const chip = h('button', {
    type: 'button', class: `rq-status st-${it.status}`, title: 'Change its status', 'aria-label': `Status: ${STATUS[it.status] ?? it.status}. Change it`,
    onclick: (e) => ctx.pickStatus(it, e.currentTarget),
  }, h('span', { class: 'rq-dot' }), STATUS[it.status] ?? it.status);
  const editing = ctx.editing() === it.id;
  return h('div', { class: `rq-row${part ? ' rq-part' : ''} is-${it.status}`, 'data-id': String(it.id) },
    chip,
    h('div', { class: 'rq-main' },
      editing ? editor(it, ctx) : words(it),
      meta(it),
      it.note ? h('div', { class: 'rq-note' }, h('span', { class: 'rq-note-by' }, 'Agent'), it.note) : null),
    editing ? null : h('button', { type: 'button', class: 'icon-btn rq-edit', title: 'Edit its words', 'aria-label': `Edit request ${it.id}`, onclick: () => ctx.edit(it) }, icon('compose', 'icon tiny')));
}

// entries: [{ item, parts }] from requestlist.js.
export function renderEntries(entries, ctx) {
  return entries.map(({ item, parts }) => (parts.length
    ? h('div', { class: 'rq-entry' }, row(item, ctx), h('div', { class: 'rq-parts' }, parts.map((p) => row(p, ctx, true))))
    : row(item, ctx)));
}
