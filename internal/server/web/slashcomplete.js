// Slash commands as you type, as in Claude Code, for any agent: "/" goes
// into the box like any other character, and the chat's commands and skills
// open above it, narrowing as you type. Up and Down move, Tab (or Enter on a
// partial name) completes, Esc closes. When the first word names a real
// command it is highlighted in the box, so you can see it will run; anything
// else stays plain. The list comes from the engine (GET /api/slash), per
// agent: its CLI's commands plus, for Claude, skills, custom commands and
// plugins.
import { get } from './api.js';
import { h } from './dom.js';

const MAX_SHOWN = 200;
const STALE_MS = 60 * 1000; // a chat's list is fetched again after this

const cache = new Map(); // chat key -> { items, at }

async function itemsFor(key) {
  const hit = cache.get(key);
  if (hit && Date.now() - hit.at < STALE_MS) return hit.items;
  try {
    const items = (await get('/api/slash', { key })).items ?? [];
    cache.set(key, { items, at: Date.now() });
    return items;
  } catch {
    return hit?.items ?? []; // offline or a chat that isn't an agent: no list, typing still works
  }
}

// The command word being typed: the text from a leading "/" to the first space.
const tokenOf = (text) => (text.startsWith('/') ? text.split(/\s/, 1)[0] : '');

function rank(items, token) {
  const q = token.slice(1).toLowerCase();
  const name = (s) => s.Command.slice(1).toLowerCase();
  // The part after a plugin's "name:" counts as a start too, so "/deep" finds
  // "/anthropic-skills:deep-research" near the top.
  const bare = (s) => name(s).slice(name(s).lastIndexOf(':') + 1);
  const starts = items.filter((s) => name(s).startsWith(q) || bare(s).startsWith(q));
  const within = q ? items.filter((s) => !starts.includes(s) && name(s).includes(q)) : [];
  return [...starts, ...within];
}

// input: the message box. key(): the chat shown. changed(): the box's text
// was replaced (resize, save the draft).
export function createSlashComplete({ input, key, changed }) {
  const backdrop = h('div', { class: 'input-backdrop', 'aria-hidden': 'true' });
  const pop = h('div', { class: 'slash-pop', role: 'listbox', hidden: true });
  const wrap = h('div', { class: 'input-wrap' }, backdrop, input, pop);
  let items = [];
  let shown = [];
  let active = 0;
  let loadedFor = null;

  const isCommand = (token) => token.length > 1 && items.some((s) => s.Command.toLowerCase() === token.toLowerCase());

  // The backdrop must lay text out exactly as the box does.
  const MIRROR = ['fontFamily', 'fontSize', 'fontWeight', 'lineHeight', 'letterSpacing', 'wordSpacing', 'tabSize',
    'paddingTop', 'paddingRight', 'paddingBottom', 'paddingLeft', 'borderTopWidth', 'borderLeftWidth'];
  function matchBox() {
    const cs = getComputedStyle(input);
    for (const p of MIRROR) backdrop.style[p] = cs[p];
  }

  // The highlight: the same text behind the box, the command word marked.
  function paintBackdrop() {
    matchBox();
    const text = input.value;
    const token = tokenOf(text);
    const parts = isCommand(token) ? [h('mark', { class: 'slash-hit' }, token), text.slice(token.length)] : [text];
    backdrop.replaceChildren(...parts, '\n'); // the newline keeps a last empty line the same height
    backdrop.scrollTop = input.scrollTop;
  }

  function close() {
    pop.hidden = true;
    shown = [];
  }

  function renderList() {
    pop.replaceChildren(...shown.slice(0, MAX_SHOWN).map((s, i) => h('div', {
      class: `slash-row${i === active ? ' active' : ''}`, role: 'option', 'aria-selected': String(i === active),
      onmousedown: (e) => { e.preventDefault(); complete(s); }, // before the box loses focus
      onmouseenter: () => setActive(i),
    }, h('span', { class: `slash-name ${s.Kind === 'skill' ? 'skill' : ''}` }, s.Command), h('span', { class: 'slash-desc' }, s.Description ?? ''))));
    pop.hidden = !shown.length;
    pop.querySelector('.slash-row.active')?.scrollIntoView({ block: 'nearest' });
  }

  function setActive(i) {
    active = i;
    pop.querySelectorAll('.slash-row').forEach((r, j) => { r.classList.toggle('active', j === i); r.setAttribute('aria-selected', String(j === i)); });
    pop.querySelector('.slash-row.active')?.scrollIntoView({ block: 'nearest' });
  }

  // Show the list while the caret is in a leading command word.
  function update() {
    paintBackdrop();
    const token = tokenOf(input.value);
    const inWord = token && input.selectionStart <= token.length && input.selectionEnd <= token.length;
    if (!inWord) { close(); return; }
    shown = rank(items, token);
    active = Math.min(active, Math.max(0, shown.length - 1));
    renderList();
  }

  function complete(s) {
    const token = tokenOf(input.value);
    const rest = input.value.slice(token.length).replace(/^\s*/, '');
    input.value = `${s.Command} ${rest}`;
    const at = s.Command.length + 1;
    input.setSelectionRange(at, at);
    close();
    paintBackdrop();
    changed();
    input.focus();
  }

  async function load() {
    const k = key();
    if (!k || (!k.startsWith('agent:') && !k.startsWith('acp:'))) {
      items = [];
      loadedFor = k ?? null;
      return;
    }
    const next = await itemsFor(k);
    if (k !== key()) return;
    items = next;
    loadedFor = k;
    update();
  }

  input.addEventListener('input', () => {
    if (key() !== loadedFor || input.value === '/') load(); // a fresh "/" refreshes a stale list
    active = 0;
    update();
  });
  input.addEventListener('scroll', () => { backdrop.scrollTop = input.scrollTop; });
  input.addEventListener('click', update);
  input.addEventListener('keyup', (e) => { if (e.key === 'ArrowLeft' || e.key === 'ArrowRight' || e.key === 'Home' || e.key === 'End') update(); });
  input.addEventListener('blur', () => setTimeout(close, 0));
  // Registered before the box's other keys, so these never reach history or send.
  input.addEventListener('keydown', (e) => {
    if (pop.hidden || !shown.length || e.isComposing) return;
    const stop = () => { e.preventDefault(); e.stopImmediatePropagation(); };
    if (e.key === 'ArrowDown') { stop(); setActive((active + 1) % shown.length); return; }
    if (e.key === 'ArrowUp') { stop(); setActive((active - 1 + shown.length) % shown.length); return; }
    if (e.key === 'Escape') { stop(); close(); return; }
    if (e.key === 'Tab' && !e.shiftKey) { stop(); complete(shown[active]); return; }
    // Enter on a name not yet typed in full completes it; a full name sends.
    if (e.key === 'Enter' && !e.shiftKey && shown[active].Command.toLowerCase() !== tokenOf(input.value).toLowerCase()) {
      stop();
      complete(shown[active]);
    }
  });

  return {
    root: wrap,
    // The box's text changed from code (history, a pick from the + menu).
    sync: () => { if (key() !== loadedFor) load(); update(); },
    close,
  };
}
