// A run of tool calls, the way Claude Desktop shows one: a sentence that
// counts them by kind ("Read 2 files, ran 2 commands") with the lines added
// and removed, opening to a list with one row per tool. A row shows what the
// tool did, thumbnails of images it returned, and opens to its details.
import { openImage } from './attach.js';
import { h, icon } from './dom.js';
import { collapseFromBottom, smooth } from './disclose.js';

// Only names the engine hands out, so an image URL is never built from text.
const IMAGE = /^[0-9a-f]{32}\.(png|jpg|gif|webp)$/;
const MINUS = '−';

const plural = (n, one, many = `${one}s`) => (n === 1 ? one : many);
const base = (path) => String(path ?? '').split('/').filter(Boolean).pop() ?? '';

// Per kind: the row's verb, and how the header counts n of them (first, the
// tool when there is just one). Covers Claude Code, Grok, and Antigravity (agy).
const READ_FILE = { verb: 'Read', count: 'read', noun: 'file' };
const WRITE_FILE = { verb: 'Created', count: 'created', noun: 'file' };
const EDIT_FILE = { verb: 'Edited', count: 'edited', noun: 'file' };
const FILE_KINDS = {
  Read: READ_FILE,
  read_file: READ_FILE,
  view_file: READ_FILE,
  view_file_outline: READ_FILE,
  view_code_item: READ_FILE,
  Write: WRITE_FILE,
  write_file: WRITE_FILE,
  write_to_file: WRITE_FILE,
  Edit: EDIT_FILE,
  MultiEdit: EDIT_FILE,
  edit_file: EDIT_FILE,
  replace_file_content: EDIT_FILE,
  multi_replace_file_content: EDIT_FILE,
};
const RUN_CMD = { verb: 'Ran', group: 'Bash', count: (n) => `ran ${n === 1 ? 'a command' : `${n} commands`}` };
const SEARCH_CODE = { verb: 'Searched', group: 'search', count: (n) => `searched for ${n} ${plural(n, 'pattern')}` };
const FETCH_WEB = { verb: 'Fetched', group: 'WebFetch', count: (n) => `fetched ${n} ${plural(n, 'page')}` };
const SEARCH_WEB = { verb: 'Searched the web', group: 'WebSearch', count: (n) => `searched the web${n > 1 ? ` ${n} times` : ''}` };
const RUN_AGENT = { verb: 'Ran agent', group: 'agent', count: (n) => `ran ${n} ${plural(n, 'agent')}` };
const OTHER_KINDS = {
  Bash: RUN_CMD,
  run_command: RUN_CMD,
  Grep: SEARCH_CODE,
  Glob: SEARCH_CODE,
  grep_search: SEARCH_CODE,
  find_by_name: SEARCH_CODE,
  find_files: SEARCH_CODE,
  list_dir: { verb: 'Listed', group: 'list', count: (n) => `listed ${n} ${plural(n, 'folder')}` },
  WebFetch: FETCH_WEB,
  read_url_content: FETCH_WEB,
  WebSearch: SEARCH_WEB,
  search_web: SEARCH_WEB,
  Agent: RUN_AGENT,
  Task: RUN_AGENT,
  invoke_subagent: RUN_AGENT,
  manage_subagents: RUN_AGENT,
  send_message: RUN_AGENT,
  update_steps: { verb: 'Updated steps', group: 'steps', count: (n) => `updated steps${n > 1 ? ` ${n} times` : ''}` },
  manage_task: { verb: 'Checked task', group: 'task', count: (n) => `checked ${n} ${plural(n, 'task')}` },
};

const COMMAND_TOOLS = new Set(['Bash', 'run_command']);

function kindOf(t) {
  const file = FILE_KINDS[t.name];
  if (file) {
    return { verb: file.verb, group: file.count, count: (n, only) => `${file.count} ${n === 1 ? base(only.summary) || `1 ${file.noun}` : `${n} ${file.noun}s`}` };
  }
  if (OTHER_KINDS[t.name]) return OTHER_KINDS[t.name];
  const mcp = mcpServer(t.name);
  if (mcp) return { verb: `Used ${mcp}`, group: `mcp:${mcp}`, count: (n) => (n > 1 ? `used ${mcp} ${n} times` : `used ${mcp}`) };
  return { verb: t.name, group: `tool:${t.name}`, count: (n) => (n > 1 ? `${t.name} ${n} times` : t.name) };
}

// The engine counts the whole edit (the diff it sends is clipped).
// MCP tools are named mcp__<server>__<tool>, where a plugin's server reads
// plugin_<plugin>_<server> and a claude.ai connector claude_ai_<Name>.
// "mcp__plugin_playwright_playwright__browser_click" -> "playwright".
function mcpServer(name) {
  const m = /^mcp__(.+?)__/.exec(name ?? '');
  if (!m) return '';
  const server = m[1].replace(/^plugin_[^_]+_/, '').replace(/^claude_ai_/, '');
  return server.replace(/_/g, ' ');
}

function lines(t) {
  return { add: t.added ?? 0, del: t.removed ?? 0 };
}

function changeCount({ add, del }) {
  return [add ? h('span', { class: 'tr-add' }, `+${add}`) : null, del ? h('span', { class: 'tr-del' }, `${MINUS}${del}`) : null];
}

// "Read 2 files, created p12-edge.py, ran 2 commands", in order of first use.
export function toolActivitySummary(tools) {
  if (!tools?.length) return '';
  const groups = new Map();
  for (const t of tools) {
    const k = kindOf(t);
    const g = groups.get(k.group) ?? { kind: k, list: [] };
    groups.set(k.group, { ...g, list: [...g.list, t] });
  }
  const text = [...groups.values()].map((g) => g.kind.count(g.list.length, g.list[0])).join(', ');
  return text.charAt(0).toUpperCase() + text.slice(1);
}

// One-line human label for the Working bar, e.g. "Read slash.go" or "Run tests".
export function doingLabel(t) {
  if (!t) return '';
  if (COMMAND_TOOLS.has(t.name)) return t.summary || 'Ran a command';
  const k = kindOf(t);
  const target = FILE_KINDS[t.name] ? base(t.summary) : t.summary;
  return target ? `${k.verb} ${target}` : k.verb;
}

// Keeps a <details> open across redraws, keyed in the chat's opened set.
function remember(el, key, opened) {
  el.open = opened.has(key);
  el.addEventListener('toggle', () => { if (el.open) opened.add(key); else opened.delete(key); });
  return smooth(el);
}

function thumbs(t) {
  const names = (t.images ?? []).filter((n) => IMAGE.test(n));
  if (!names.length) return null;
  return h('span', { class: 'tr-thumbs' }, names.map((n) => h('button', {
    type: 'button', class: 'tr-thumb', title: 'Open the image', 'aria-label': 'Open the image',
    onclick: (e) => { e.preventDefault(); e.stopPropagation(); openImage(`/api/toolimages/${n}`, t.summary ?? ''); },
  }, h('img', { src: `/api/toolimages/${n}`, alt: '', loading: 'lazy' }))));
}

// What a tool was given and what it returned (folded), and its diff.
function details(t, key, opened) {
  const parts = [];
  if (t.diff?.length) {
    parts.push(h('pre', { class: 'diff' }, t.diff.map((d) => h('div', { class: d.op === '+' ? 'add' : d.op === '-' ? 'del' : 'ctx' }, `${d.op} ${d.text}`))));
  } else if (t.input) parts.push(h('pre', { class: 'tool-input' }, t.input));
  if (t.output) {
    parts.push(remember(h('details', { class: `tool-output${t.failed ? ' failed' : ''}` },
      h('summary', {}, t.failed ? 'Error' : 'Output'), h('pre', {}, t.output)), key, opened));
  }
  return parts.length ? h('div', { class: 'tool-io' }, parts) : null;
}

function row(t, key, opened) {
  const k = kindOf(t);
  const file = Boolean(FILE_KINDS[t.name]);
  // Commands read as their description; files as their name.
  const label = COMMAND_TOOLS.has(t.name)
    ? [h('span', { class: 'tr-text' }, t.summary || 'Ran a command')]
    : [h('span', { class: 'tr-verb' }, k.verb), h('span', { class: 'tr-target' }, (file ? base(t.summary) : t.summary) ?? '')];
  const more = details(t, `${key}/out`, opened);
  const line = [h('span', { class: 'tr-label' }, label, changeCount(lines(t)), more ? icon('chev', 'icon tiny tr-chev') : null), thumbs(t)];
  const cls = `tr-row${t.failed ? ' failed' : ''}`;
  if (!more) return h('div', { class: cls }, h('div', { class: 'tr-line' }, line));
  const el = h('details', { class: cls }, h('summary', { class: 'tr-line' }, line), h('div', { class: 'tr-more' }, more));
  el.querySelector('.tr-more').append(collapseButton(el));
  return remember(el, key, opened);
}

export function toolRun(m, runKey, opened) {
  const total = m.tools.reduce((sum, t) => { const l = lines(t); return { add: sum.add + l.add, del: sum.del + l.del }; }, { add: 0, del: 0 });
  const failed = m.tools.filter((t) => t.failed).length;
  const el = h('details', { class: 'msg tools' },
    h('summary', { class: 'tr-head' }, h('span', { class: 'tr-sentence' }, toolActivitySummary(m.tools)), changeCount(total),
      failed ? h('span', { class: 'tr-del' }, `${failed} failed`) : null, icon('chev', 'icon tiny tr-chev')),
    h('div', { class: 'tr-list' }, m.tools.map((t, i) => row(t, `${runKey}/${i}`, opened))));
  el.append(collapseButton(el));
  return remember(el, runKey, opened);
}

// At the bottom of an open run or row: closes it without scrolling back up.
function collapseButton(d) {
  return h('button', {
    type: 'button', class: 'tr-collapse', title: 'Collapse',
    onclick: (e) => { e.preventDefault(); e.stopPropagation(); collapseFromBottom(d); },
  }, icon('chev', 'icon tiny'), 'Collapse');
}
