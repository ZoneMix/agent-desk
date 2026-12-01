// What fills a Claude chat's context, by kind, as Claude's /context shows
// it: a stacked bar and a line per kind, with the MCP tools, memory files
// and skills behind it one click away. Used by the usage pop-over.
import { get } from './api.js';
import { h, icon } from './dom.js';

// Messages, skills and MCP tools get their own colours; the rest are grey.
const TONE = { Messages: 'msgs', Skills: 'skills', 'MCP tools': 'mcp' };
const FIRST = ['Messages', 'Skills', 'MCP tools'];
const LISTS = [['mcp', 'MCP tools'], ['memory', 'Memory files'], ['skills', 'Skills']];

// MCP tools are named mcp__<server>__<tool>; the server shows beside it.
const shortName = (e) => (e.source ? e.name.replace(`mcp__${e.source}__`, '') : e.name);
const share = (n, of) => (of > 0 ? `${(Math.round((n / of) * 1000) / 10).toFixed(1)}%` : '');
const note = (text) => h('p', { class: 'usage-muted' }, text);

function rowsOf(v) {
  const kinds = [{ name: 'Messages', tokens: v.messages }, ...v.categories]
    .map((c) => ({ ...c, tone: TONE[c.name] ?? 'other' }))
    .sort((a, b) => {
      const ia = FIRST.indexOf(a.name);
      const ib = FIRST.indexOf(b.name);
      if (ia !== -1 || ib !== -1) return (ia === -1 ? FIRST.length : ia) - (ib === -1 ? FIRST.length : ib);
      return b.tokens - a.tokens;
    });
  return [...kinds, { name: 'Autocompact buffer', tokens: v.buffer, tone: 'buffer' }, { name: 'Free space', tokens: v.free, tone: 'free' }];
}

function stackedBar(rows, windowSize) {
  return h('span', { class: 'ctx-bar' }, rows.filter((r) => r.tone !== 'free' && r.tokens > 0).map((r) => {
    const seg = h('span', { class: `ctx-seg tone-${r.tone}`, title: r.name });
    seg.style.width = `${Math.min(100, (r.tokens / windowSize) * 100)}%`;
    return seg;
  }));
}

function line(name, tone, tokens, pctText, fmt) {
  return h('div', { class: 'ctx-row' }, h('span', { class: `ctx-swatch tone-${tone}` }), h('span', { class: 'ctx-name' }, name),
    h('span', { class: 'usage-num' }, fmt(tokens)), h('span', { class: 'usage-num ctx-pct' }, pctText));
}

// A closed list that fills itself when first opened (MCP tools can run to hundreds).
function list(title, entries, fmt, opened) {
  const body = h('div', { class: 'ctx-list' });
  const det = h('details', { class: 'ctx-more', open: opened.has(title) },
    h('summary', {}, icon('chev', 'icon tiny chev'), h('span', { class: 'ctx-name' }, title), h('span', { class: 'usage-num' }, String(entries.length))), body);
  const fill = () => {
    if (body.firstChild) return;
    body.append(...entries.map((e) => h('div', { class: 'ctx-entry', title: e.source ? `${e.name} (${e.source})` : e.name },
      h('span', { class: 'ctx-name' }, shortName(e)), e.source ? h('span', { class: 'ctx-source' }, e.source) : null, h('span', { class: 'usage-num' }, fmt(e.tokens)))));
  };
  if (det.open) fill();
  det.addEventListener('toggle', () => {
    if (det.open) { opened.add(title); fill(); } else opened.delete(title);
  });
  return det;
}

// The section for chat key; fmt formats token counts. refresh() reloads it.
export function createContextSection(key, fmt) {
  const root = h('section', { class: 'ctx' }, h('div', { class: 'ctx-title' }, 'Context'), note('Reading what fills the context'));
  const opened = new Set();

  function render(v) {
    const rows = rowsOf(v);
    const parts = [
      h('div', { class: 'ctx-title' }, 'Context'),
      h('div', { class: 'usage-line' }, h('span', { class: 'usage-label' }, `${share(v.used, v.window).replace(/\.\d%$/, '%')} used`),
        h('span', { class: 'usage-num' }, `${fmt(v.used)} / ${fmt(v.window)}`)),
      stackedBar(rows, v.window),
      ...rows.map((r) => line(r.name, r.tone, r.tokens, share(r.tokens, v.window), fmt)),
      ...v.deferred.map((d) => line(`${d.name} (deferred)`, 'deferred', d.tokens, '', fmt)),
    ];
    if (v.estimated) parts.push(note('Messages show after the chat next replies.'));
    for (const [field, title] of LISTS) {
      if (v[field]?.length) parts.push(list(title, v[field], fmt, opened));
    }
    root.replaceChildren(...parts);
  }

  async function refresh() {
    try {
      render(await get('/api/context', { key }));
    } catch (err) {
      root.replaceChildren(h('div', { class: 'ctx-title' }, 'Context'), note(err.message));
    }
  }
  refresh();
  return { el: root, refresh };
}
