// Markdown to DOM nodes. Agent output can contain anything, so no HTML is
// parsed: text becomes text nodes and links must be http(s).
import { copyText, h, icon } from './dom.js';

const INLINE = /(`[^`\n]+`)|(\*\*[^*\n]+\*\*)|(\[([^\]\n]+)\]\((https?:\/\/[^\s)]+)\))|(https?:\/\/[^\s<>()\]]+[^\s<>()\].,;:!?'"])|(\*[^*\s\n][^*\n]*\*)|(_[^_\s\n][^_\n]*_)/g;
const FENCE = /^\s*```(\S*)/;
const HEADING = /^(#{1,6})\s+(.*)$/;
const LIST = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/;
const QUOTE = /^\s*>\s?(.*)$/;
const RULE = /^\s*([-*_])(\s*\1){2,}\s*$/;
const TABLE_SEP = /^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)*\|?\s*$/;

// Inline code up to this many characters never breaks inside (npm run deploy);
// longer spans (paths, hashes) may wrap anywhere rather than overflow.
const SHORT_CODE = 32;

const link = (href, label) => h('a', { href, target: '_blank', rel: 'noopener noreferrer' }, label);

function inline(text) {
  const out = [];
  let last = 0;
  for (const m of text.matchAll(INLINE)) {
    if (m.index > last) out.push(text.slice(last, m.index));
    const [whole, code, bold, , label, href, bare, star, under] = m;
    if (code) out.push(h('code', { class: code.length - 2 <= SHORT_CODE ? 'nb' : 'long' }, code.slice(1, -1)));
    else if (bold) out.push(h('strong', {}, inline(bold.slice(2, -2))));
    else if (href) out.push(link(href, label));
    else if (bare) out.push(link(bare, bare));
    else if (star || under) out.push(h('em', {}, (star || under).slice(1, -1)));
    else out.push(whole);
    last = m.index + whole.length;
  }
  if (last < text.length) out.push(text.slice(last));
  return out;
}

const cells = (l) => l.trim().replace(/^\|/, '').replace(/\|$/, '').split('|').map((c) => c.trim());

const COPIED_MS = 1500;

// A fenced block: its language, a Copy button that says when it worked, and
// the text, wrapped to the column (nothing hides past the right edge).
function codeBlock(lang, body) {
  const text = body.join('\n');
  const label = h('span', { class: 'copy-label' }, 'Copy');
  const copy = h('button', { class: 'ghost copy-btn', type: 'button', title: 'Copy' }, icon('copy', 'icon tiny'), label);
  copy.addEventListener('click', async () => {
    await copyText(text);
    label.textContent = 'Copied';
    setTimeout(() => { label.textContent = 'Copy'; }, COPIED_MS);
  });
  return h('div', { class: 'code' },
    h('div', { class: 'code-bar' }, h('span', {}, lang || 'code'), copy),
    h('pre', {}, h('code', {}, text)));
}

function list(lines, i) {
  const ordered = /\d/.test(LIST.exec(lines[i])[2]);
  const baseIndent = LIST.exec(lines[i])[1].length;
  const items = [];
  let j = i;
  while (j < lines.length) {
    const m = LIST.exec(lines[j]);
    if (!m || m[1].length < baseIndent) break;
    if (m[1].length > baseIndent) {
      const nested = list(lines, j);
      items[items.length - 1]?.append(nested.node);
      j = nested.next;
      continue;
    }
    items.push(h('li', {}, inline(m[3])));
    j += 1;
  }
  return { node: h(ordered ? 'ol' : 'ul', {}, items), next: j };
}

function startsBlock(lines, i) {
  const l = lines[i];
  return FENCE.test(l) || HEADING.test(l) || LIST.test(l) || QUOTE.test(l) || RULE.test(l)
    || (l.includes('|') && TABLE_SEP.test(lines[i + 1] ?? ''));
}

function block(lines, i) {
  const l = lines[i];
  const fence = FENCE.exec(l);
  if (fence) {
    const body = [];
    let j = i + 1;
    while (j < lines.length && !/^\s*```/.test(lines[j])) body.push(lines[j++]);
    return { node: codeBlock(fence[1], body), next: j + 1 };
  }
  const hd = HEADING.exec(l);
  if (hd) return { node: h(`h${Math.min(hd[1].length + 2, 6)}`, {}, inline(hd[2])), next: i + 1 };
  if (RULE.test(l)) return { node: h('hr'), next: i + 1 };
  if (l.includes('|') && TABLE_SEP.test(lines[i + 1] ?? '')) {
    const rows = [];
    let j = i + 2;
    while (j < lines.length && lines[j].includes('|')) rows.push(cells(lines[j++]));
    return {
      node: h('div', { class: 'table' }, h('table', {},
        h('thead', {}, h('tr', {}, cells(l).map((c) => h('th', {}, inline(c))))),
        h('tbody', {}, rows.map((r) => h('tr', {}, r.map((c) => h('td', {}, inline(c)))))))),
      next: j,
    };
  }
  if (LIST.test(l)) return list(lines, i);
  if (QUOTE.test(l)) {
    const body = [];
    let j = i;
    while (j < lines.length && QUOTE.test(lines[j])) body.push(QUOTE.exec(lines[j++])[1]);
    return { node: h('blockquote', {}, inline(body.join(' '))), next: j };
  }
  const body = [];
  let j = i;
  while (j < lines.length && lines[j].trim() && !startsBlock(lines, j)) body.push(lines[j++].trim());
  return { node: h('p', {}, inline(body.join(' '))), next: j };
}

export function markdown(text) {
  const lines = String(text ?? '').replace(/\r\n?/g, '\n').split('\n');
  const frag = document.createDocumentFragment();
  let i = 0;
  while (i < lines.length) {
    if (!lines[i].trim()) { i += 1; continue; }
    const { node, next } = block(lines, i);
    frag.append(node);
    i = Math.max(next, i + 1);
  }
  return frag;
}
