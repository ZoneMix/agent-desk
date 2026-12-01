// Renaming a chat: the request, a name shown at once while the engine
// catches up, and editing a title in place (Enter saves, esc cancels, and
// an empty name goes back to the automatic one).
import { post } from './api.js';
import { h, toast } from './dom.js';

const MAX = 80; // the engine caps names at this too
const OVERRIDE_MS = 4000; // by then the engine's own state has the name

const overrides = new Map(); // chat key -> the name just given
let editing = null; // the open input, if any
let listener = null;

// app.js redraws what shows titles when a name changes.
export const onRename = (fn) => { listener = fn; };

// A redraw must not replace an element that holds the open input.
export const editingIn = (el) => Boolean(editing && el?.contains(editing));

export function titleOf(c) {
  if (!c) return '';
  return overrides.get(c.key) ?? c.title;
}

export async function renameChat(key, title) {
  const name = String(title ?? '').trim().slice(0, MAX);
  if (name) overrides.set(key, name); else overrides.delete(key);
  listener?.();
  try {
    await post('/api/rename', { key, title: name });
    toast(name ? 'Renamed.' : 'Name reset to automatic.');
  } catch (err) {
    overrides.delete(key);
    listener?.();
    toast(err.message, 'error');
    return;
  }
  setTimeout(() => { overrides.delete(key); listener?.(); }, OVERRIDE_MS);
}

// Swap el's contents for an input holding `current`. onSave(value) runs on
// Enter when the value changed; esc or clicking away puts el back.
export function editInline(el, current, onSave) {
  if (editing || !el) return;
  const before = [...el.childNodes];
  const input = h('input', { class: 'inline-edit', value: current, maxlength: String(MAX), spellcheck: 'false', autocomplete: 'off', 'aria-label': 'Name' });
  const finish = (save) => {
    if (editing !== input) return;
    editing = null;
    el.replaceChildren(...before);
    const value = input.value.trim();
    if (save && value !== current) onSave(value);
  };
  input.addEventListener('keydown', (e) => {
    e.stopPropagation(); // typing here is never a shortcut
    if (e.key === 'Enter') { e.preventDefault(); finish(true); }
    if (e.key === 'Escape') { e.preventDefault(); finish(false); }
  });
  input.addEventListener('blur', () => finish(false));
  // Clicks in the box must not open the row or card around it.
  ['click', 'dblclick', 'pointerdown', 'mousedown'].forEach((t) => input.addEventListener(t, (e) => e.stopPropagation()));
  el.replaceChildren(input);
  editing = input;
  input.focus();
  input.select();
}
