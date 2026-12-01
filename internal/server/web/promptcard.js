// The live card for a question or permission prompt waiting on an agent's
// screen: the question, then numbered rows. A number key or a click answers.
import { h } from './dom.js';

// Claude's own "type your answer" row: it opens a one-line box instead of
// answering at once.
const FREE = /^(type something|other|something else)\.?$/i;
const FILLER = new Set(['pick', 'choose', 'select', 'use', 'go', 'with', 'the', 'option', 'a', 'an', 'this']);

export const isFreeText = (label) => FREE.test(String(label ?? '').trim());

const words = (s) => s.toLowerCase().replace(/[^\p{L}\p{N}\s]/gu, ' ').split(/\s+/).filter(Boolean);

// The screen joins an option's label and its description ("Red Pick Red.").
// known: labels from the agent's own question, when the transcript has it.
// The description shows only when it adds something to the label.
function splitOption(label, known = []) {
  const text = String(label ?? '').trim();
  // Claude puts a hint after a middle dot (U+00B7), as in its auto mode option.
  const dot = text.indexOf(' \u00b7 ');
  if (dot > 0) return { label: text.slice(0, dot), desc: text.slice(dot + 3).trim() };
  let head = known.find((k) => text === k || text.startsWith(`${k} `));
  if (!head) {
    const first = text.split(/\s+/)[0] ?? '';
    const rest = text.slice(first.length).trim();
    head = rest && words(rest).includes(first.toLowerCase()) ? first : text;
  }
  const desc = text.slice(head.length).trim();
  const own = new Set(words(head));
  const adds = words(desc).some((w) => !own.has(w) && !FILLER.has(w));
  return { label: head, desc: adds ? desc : '' };
}

const MAX_ANSWER = 2000; // the engine takes one line under this

// The free-text row opened into a one-line box: Enter answers, esc closes.
function freeBox(o, free) {
  const input = h('input', { class: 'pc-free-input', value: free.draft.text, placeholder: 'Type your answer…', maxlength: String(MAX_ANSWER), spellcheck: 'true', autocomplete: 'off', 'aria-label': 'Your answer' });
  input.addEventListener('input', () => free.onInput(input.value));
  input.addEventListener('keydown', (e) => {
    e.stopPropagation(); // typing here is never a shortcut
    if (e.key === 'Enter' && !e.isComposing) { e.preventDefault(); free.onSubmit(o.n, input.value); }
    if (e.key === 'Escape') { e.preventDefault(); free.onClose(); }
  });
  return h('div', { class: 'pc-opt free open' }, h('span', { class: 'pc-num', 'aria-hidden': 'true' }, String(o.n)), input);
}

// ctx: onAnswer(n), free ({ draft, onOpen(n), onInput, onSubmit(n, text),
// onClose }), known (labels), kind ('Question', 'Permission' or '').
export function promptCard(chat, ctx) {
  const p = chat.prompt;
  const max = p.options.length;
  const row = (o) => {
    const isFree = isFreeText(o.label);
    if (isFree && ctx.free.draft?.n === o.n) return freeBox(o, ctx.free);
    const { label, desc } = isFree ? { label: o.label.replace(/\.$/, ''), desc: '' } : splitOption(o.label, ctx.known);
    const hint = isFree ? `Press ${o.n} or click to type your own answer` : `Press ${o.n}${max > 1 ? ` (1 to ${max})` : ''}, or click`;
    return h('button', { type: 'button', class: `pc-opt${isFree ? ' free' : ''}`, title: hint, onclick: () => (isFree ? ctx.free.onOpen(o.n) : ctx.onAnswer(o.n)) },
      h('span', { class: 'pc-num', 'aria-hidden': 'true' }, String(o.n)),
      h('span', { class: 'pc-text' }, h('span', { class: 'pc-label' }, label), desc ? h('span', { class: 'pc-desc' }, desc) : null));
  };
  return h('div', { class: 'msg pcard', role: 'group', 'aria-label': p.question || ctx.kind || 'Prompt' },
    h('div', { class: 'pc-head' },
      h('p', { class: 'pc-q' }, p.question || (ctx.kind === 'Permission' ? 'Allow this?' : 'Choose an option')),
      ctx.kind ? h('span', { class: 'pc-kind' }, ctx.kind) : null),
    h('div', { class: 'pc-opts' }, p.options.map(row)));
}

// The agent's own option labels (to split off descriptions) and whether
// the prompt is a question or a permission prompt.
export function promptContext(c, messages) {
  const asked = messages.filter((m) => m.kind === 'question').flatMap((m) => m.questions ?? []);
  const match = [...asked].reverse().find((q) => q.question === c.prompt.question);
  const kind = match ? 'Question' : /^(do you want|allow)\b/i.test(c.prompt.question ?? '') ? 'Permission' : '';
  return { known: match?.options ?? [], kind };
}
