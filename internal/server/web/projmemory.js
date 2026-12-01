// Auto memory in Project settings: the notes Claude Code writes itself as it
// works in the project's folder. MEMORY.md (the index every session reads),
// then each memory file with its description and date. A row opens in place
// to view and edit it; the box at the foot adds a note.
import { get, post } from './api.js';
import { confirmDialog } from './dialogs.js';
import { heightOf, slideFrom } from './disclose.js';
import { h, icon, toast } from './dom.js';

const MEMORY_HINT = 'Notes Claude writes itself as it works in this folder. Claude Code keeps them with your own Claude settings, so every session here reads them, in Agent Desk or not.';
const OFF_NOTE = 'Your Claude settings turn auto memory off, so sessions do not read these.';
const EMPTY_NOTE = 'No memories yet. Claude adds them as it learns about this project, or add one below.';
const NOTE_PLACEHOLDER = 'Note that releases go out on Tuesdays';

// "Updated Nov 28", with the year when it isn't this one.
function updated(iso) {
  const d = new Date(iso ?? '');
  if (Number.isNaN(d.getTime())) return '';
  const now = new Date();
  if (d.toDateString() === now.toDateString()) return 'Updated today';
  const opts = { month: 'short', day: 'numeric', ...(d.getFullYear() === now.getFullYear() ? {} : { year: 'numeric' }) };
  return `Updated ${d.toLocaleDateString([], opts)}`;
}

// projectId: whose folder. load() reads the list (again).
export function createAutoMemory(projectId) {
  const list = h('div', { class: 'ps-mem', 'aria-live': 'polite' }, h('p', { class: 'ps-mem-empty' }, 'Loading…'));
  const off = h('p', { class: 'ps-off', hidden: true }, OFF_NOTE);
  const where = h('p', { class: 'ps-path' });
  const input = h('input', { class: 'ps-note-input', placeholder: NOTE_PLACEHOLDER, spellcheck: 'true', autocomplete: 'off', 'aria-label': 'Add a memory' });
  const send = h('button', { type: 'submit', class: 'send', title: 'Add to memory (enter)', 'aria-label': 'Add to memory', disabled: true }, icon('up', 'icon'));
  const note = h('form', { class: 'ps-note' }, input, send);
  const root = h('section', { class: 'ps-section' },
    h('div', { class: 'ps-section-head' }, h('h3', {}, 'Auto memory'), h('span', { class: 'ps-tag' }, 'Claude Code')),
    h('p', { class: 'ps-desc' }, MEMORY_HINT), off, list, note, where);
  let view = null;
  let openName = null; // the file open in the editor
  let fresh = null; // a note just added, to bring in gently

  input.addEventListener('input', () => { send.disabled = !input.value.trim() || [...input.value].length > (view?.noteMax ?? Infinity); });

  function row(f, label) {
    const r = h('button', { type: 'button', class: `ps-mem-row${f.name === fresh ? ' fresh' : ''}`, 'aria-expanded': String(openName === f.name), 'data-file': f.name, onclick: () => toggle(f) },
      h('span', { class: 'ps-mem-name' }, f.name),
      h('span', { class: 'ps-mem-desc' }, label ?? (f.description || f.title || 'No description')),
      h('span', { class: 'ps-mem-date' }, updated(f.updated)));
    return r;
  }

  function render() {
    const v = view;
    const groups = [];
    if (v.index) groups.push(h('div', { class: 'ps-mem-label' }, 'Read every session'), row(v.index, 'Memory index'));
    if (v.files.length) groups.push(h('div', { class: 'ps-mem-label' }, 'Memory files'), v.files.map((f) => row(f)));
    if (!v.index && !v.files.length) groups.push(h('p', { class: 'ps-mem-empty' }, EMPTY_NOTE));
    if (v.skipped) groups.push(h('p', { class: 'ps-mem-skipped' }, `${v.skipped} other item${v.skipped === 1 ? '' : 's'} in the folder ${v.skipped === 1 ? 'is' : 'are'} not shown.`));
    list.replaceChildren(...groups.flat());
    off.hidden = v.enabled;
    where.textContent = v.dir;
    where.title = v.dir;
    fresh = null;
  }

  async function load() {
    try {
      view = await get('/api/projects/memory', { project: projectId });
      openName = null;
      render();
    } catch (err) {
      list.replaceChildren(h('p', { class: 'ps-mem-empty' }, err.message));
    }
  }

  // Read the list again, its height gliding to the new one.
  async function reload() {
    const from = heightOf(list);
    await load();
    slideFrom(list, from);
  }

  // Swap the list's content while its height glides to the new one.
  function glide(change) {
    const from = heightOf(list);
    change();
    slideFrom(list, from);
  }

  function closeEditor() {
    glide(() => { list.querySelector('.ps-mem-edit')?.remove(); openName = null; list.querySelectorAll('.ps-mem-row').forEach((r) => r.setAttribute('aria-expanded', 'false')); });
  }

  async function toggle(f) {
    if (openName === f.name) { closeEditor(); return; }
    let file;
    try {
      file = await get('/api/projects/memory/file', { project: projectId, file: f.name });
    } catch (err) {
      toast(err.message, 'error');
      return;
    }
    glide(() => {
      list.querySelector('.ps-mem-edit')?.remove();
      list.querySelectorAll('.ps-mem-row').forEach((r) => r.setAttribute('aria-expanded', String(r.dataset.file === f.name)));
      openName = f.name;
      list.querySelector(`.ps-mem-row[data-file="${CSS.escape(f.name)}"]`)?.after(editor(f, file.content));
    });
  }

  function editor(f, content) {
    const area = h('textarea', { class: 'ps-mem-text', rows: 12, spellcheck: 'false', 'aria-label': f.name });
    area.value = content;
    const save = h('button', { type: 'button', class: 'btn primary', disabled: true }, 'Save file');
    area.addEventListener('input', () => { save.disabled = area.value === content; });
    save.addEventListener('click', async () => {
      save.disabled = true;
      try {
        await post('/api/projects/memory/file', { project: projectId, file: f.name, content: area.value });
        await reload();
      } catch (err) {
        toast(err.message, 'error');
        save.disabled = false;
      }
    });
    const del = f.name === 'MEMORY.md' ? null : h('button', { type: 'button', class: 'btn ps-delete', onclick: () => remove(f) }, icon('trash', 'icon tiny'), 'Delete');
    const box = h('div', { class: 'ps-mem-edit' }, area,
      h('div', { class: 'ps-mem-actions' }, del, h('span', { class: 'spacer' }),
        h('button', { type: 'button', class: 'btn', onclick: closeEditor }, 'Close'), save));
    requestAnimationFrame(() => area.focus());
    return box;
  }

  async function remove(f) {
    const yes = await confirmDialog({
      title: `Delete ${f.name}?`, confirm: 'Delete', danger: true,
      body: 'It goes for good, with its line in MEMORY.md. Sessions in this folder stop reading it.',
    });
    if (!yes) return;
    try {
      await post('/api/projects/memory/delete', { project: projectId, file: f.name });
      await reload();
    } catch (err) {
      toast(err.message, 'error');
    }
  }

  note.addEventListener('submit', async (e) => {
    e.preventDefault();
    const text = input.value.trim();
    if (!text) return;
    send.disabled = true;
    try {
      const out = await post('/api/projects/memory/note', { project: projectId, text });
      input.value = '';
      fresh = out.file;
      await reload();
    } catch (err) {
      toast(err.message, 'error');
      send.disabled = false;
    }
  });

  let loaded = false;
  return { root, load: () => { if (!loaded) { loaded = true; load(); } } };
}
