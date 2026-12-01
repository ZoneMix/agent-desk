// One conversation as DOM: a divider with the time and model, user bubbles,
// agent text, folded tool runs (toolrun.js), unified thinking, and question cards.
import { bubbleParts } from './attach.js';
import { clip, clock, copyText, h, icon } from './dom.js';
import { markdown } from './markdown.js';
import { smooth } from './disclose.js';
import { doingLabel, toolActivitySummary, toolRun } from './toolrun.js';
import { setToolsHidden, toolsHidden } from './toolprefs.js';

// A message relayed from another agent goes to relayedMessage instead.
function userMessage(m) {
  const extra = m.images ? h('div', { class: 'attach' }, `${m.images} image${m.images > 1 ? 's' : ''}`) : null;
  return h('div', { class: `msg user${m.pending ? ' pending' : ''}` },
    h('div', { class: 'bubble' }, bubbleParts(m.text), extra),
    h('div', { class: 'msg-actions' },
      h('button', { class: 'ghost', type: 'button', title: 'Copy', onclick: () => copyText(m.text) }, icon('copy', 'icon tiny'))));
}

// A message relayed from another agent (a thread reporting to its
// orchestrator, or a peer) is folded to one line by default: who sent it and
// how it starts. Open state survives redraws, like tool runs.
const RELAY_PREVIEW = 140;

function relayedMessage(m, key, opened) {
  const preview = clip((m.text ?? '').split('\n').find((l) => l.trim()), RELAY_PREVIEW);
  const el = h('details', { class: 'msg user relayed' },
    h('summary', {}, h('span', { class: 'from' }, `From ${m.from}`), h('span', { class: 'relay-preview' }, preview)),
    h('div', { class: 'bubble' }, bubbleParts(m.text)),
    h('div', { class: 'msg-actions' },
      h('button', { class: 'ghost', type: 'button', title: 'Copy', onclick: () => copyText(m.text) }, icon('copy', 'icon tiny'))));
  el.open = opened.has(key);
  el.addEventListener('toggle', () => { if (el.open) opened.add(key); else opened.delete(key); });
  return smooth(el);
}

function agentMessage(m) {
  return h('div', { class: 'msg agent' }, h('div', { class: 'prose' }, markdown(m.text)));
}

// A summary of the model's thinking, folded to one line like Claude Desktop's
// "Thought". Multiple thinking steps in one span combine into a single dropdown.
function thinkingMessage(text, key, opened, revealed = false) {
  const el = h('details', { class: `msg thinking${revealed ? ' revealed' : ''}` },
    h('summary', {}, h('span', { class: 'thinking-label' }, 'Thinking'), icon('chev', 'icon tiny tr-chev')),
    h('div', { class: 'prose thinking-text' }, markdown(text)));
  el.open = opened.has(key);
  el.addEventListener('toggle', () => { if (el.open) opened.add(key); else opened.delete(key); });
  return smooth(el);
}

// Which tool runs you opened, per chat. The list is redrawn on every live
// update, so open state is kept here.
const openRuns = new Map(); // chat key -> Set of run keys

function questionMessage(m, who) {
  return h('div', { class: 'msg card ask' },
    h('div', { class: 'card-label' }, `${who} asked`),
    m.questions.map((q) => h('div', { class: 'q' }, h('p', {}, q.question),
      h('div', { class: 'opts static' }, q.options.map((o) => h('div', { class: 'opt' }, o))))));
}

export function divider(chat, first) {
  const label = [clock(first), chat?.model, chat?.effort && `effort ${chat.effort}`].filter(Boolean).join('   ');
  return label ? h('div', { class: 'divider' }, h('span', {}, label)) : null;
}

// opts.hideFrom: omit thinking (and hidden tool runs) at or after this index
// because the Working dropdown holds the active turn.
// opts.revealFrom: thinking merged from at or after this index fades back in.
// opts.hide / opts.reveal: legacy single-index equivalents.
export function renderMessages(messages, chat, { hideFrom = -1, revealFrom = -1, hide = -1, reveal = -1 } = {}) {
  const who = chat?.agent === 'grok' ? 'Grok' : chat?.agent === 'agy' ? 'Antigravity' : 'Claude';
  const chatKey = chat?.key ?? '';
  if (!openRuns.has(chatKey)) openRuns.set(chatKey, new Set());
  const opened = openRuns.get(chatKey);
  const hideTools = toolsHidden(chatKey);
  const seen = new Map();
  const out = [];
  let hiddenTools = 0;
  let thoughtBuf = null; // { texts, revealed }

  const flushThoughts = () => {
    if (!thoughtBuf) return;
    const n = seen.get('thinking') ?? 0;
    seen.set('thinking', n + 1);
    out.push(thinkingMessage(thoughtBuf.texts.join('\n\n'), `thinking#${n}`, opened, thoughtBuf.revealed));
    thoughtBuf = null;
  };

  for (let i = 0; i < messages.length; i += 1) {
    const m = messages[i];
    if (m.kind === 'thinking') {
      if ((hideFrom >= 0 && i >= hideFrom) || i === hide) continue;
      const text = (m.text ?? '').trim();
      if (!text) continue;
      const isRev = (revealFrom >= 0 && i >= revealFrom) || i === reveal;
      if (!thoughtBuf) thoughtBuf = { texts: [text], revealed: isRev };
      else {
        thoughtBuf.texts.push(text);
        thoughtBuf.revealed = thoughtBuf.revealed || isRev;
      }
      continue;
    }
    if (m.kind === 'tool') {
      const sig = `${m.tools[0]?.name ?? ''}|${m.tools[0]?.summary ?? ''}`;
      const n = seen.get(sig) ?? 0;
      seen.set(sig, n + 1);
      if (hideTools) {
        if (hideFrom < 0 || i < hideFrom) hiddenTools += m.tools?.length ?? 1;
        continue; // stays collapsed: adjacent thinking blocks merge cleanly across hidden tools
      }
      flushThoughts();
      out.push(toolRun(m, `${sig}#${n}`, opened));
      continue;
    }
    flushThoughts();
    if (m.kind === 'user' && m.from) {
      const n = seen.get(`from:${m.from}`) ?? 0;
      seen.set(`from:${m.from}`, n + 1);
      out.push(relayedMessage(m, `from:${m.from}#${n}`, opened));
    } else if (m.kind === 'user') {
      out.push(userMessage(m));
    } else if (m.kind === 'assistant') {
      out.push(agentMessage(m));
    } else if (m.kind === 'question') {
      out.push(questionMessage(m, who));
    }
  }
  flushThoughts();
  return hideTools && hiddenTools > 0 ? [...out, hiddenNote(chatKey)] : out;
}

// Shown after the last message of a chat whose completed turns have hidden tools.
function hiddenNote(chatKey) {
  return h('div', { class: 'tools-hidden-note' }, icon('eye-off', 'icon tiny'), h('span', {}, 'Tool activity hidden'),
    h('button', { type: 'button', class: 'link', onclick: () => setToolsHidden(chatKey, false) }, 'Show'));
}

// The Working line. Folds the active turn's continuous thinking and (when tool
// activity is hidden) its tool calls into one expandable dropdown.
export function workingCard(onStop, { doing = '', thought = '', thoughts = [], tools = [], chatKey = '' } = {}) {
  const stop = h('button', {
    type: 'button', class: 'link working-stop',
    onclick: (e) => { e.preventDefault(); e.stopPropagation(); onStop(); }, // inside the summary, so it must not also fold the card
  }, 'Stop (esc)');
  const allThoughts = (thoughts.length ? thoughts : [thought]).map((t) => String(t ?? '').trim()).filter(Boolean);
  const label = doing || (tools.length ? toolActivitySummary(tools) : '');
  const line = [h('span', { class: 'spinner' }), h('span', {}, 'Working'), label ? h('span', { class: 'working-doing' }, label) : null];
  if (!allThoughts.length && !tools.length) return h('div', { class: 'msg working' }, ...line, stop);
  if (!openRuns.has(chatKey)) openRuns.set(chatKey, new Set());
  const opened = openRuns.get(chatKey);
  const body = [];
  if (allThoughts.length) body.push(h('div', { class: 'prose thinking-text' }, markdown(allThoughts.join('\n\n'))));
  if (tools.length) body.push(toolRun({ tools }, WORKING_TOOLS_KEY, opened));
  const el = h('details', { class: 'msg working-thought' },
    h('summary', { class: 'msg working', title: 'Show thinking and activity' }, ...line, icon('chev', 'icon tiny tr-chev'), stop),
    h('div', { class: 'working-body' }, ...body));
  el.open = opened.has(WORKING_KEY);
  el.addEventListener('toggle', () => { if (el.open) opened.add(WORKING_KEY); else opened.delete(WORKING_KEY); });
  return smooth(el);
}
const WORKING_KEY = 'working-thought';
const WORKING_TOOLS_KEY = 'working-tools';

// Start index of the trailing thinking/tool work tail in messages, or -1 if none.
export function activeWorkStart(messages) {
  let start = -1;
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    const k = messages[i].kind;
    if (k === 'thinking' || k === 'tool') start = i;
    else break;
  }
  return start;
}

// Everything produced during the active trailing work span: start index, all
// thinking paragraphs in order, all tool calls, and the latest human action label.
export function activeWork(messages) {
  const start = activeWorkStart(messages);
  if (start < 0) return { start: -1, thoughts: [], tools: [], doing: '' };
  const thoughts = [];
  const tools = [];
  for (let i = start; i < messages.length; i += 1) {
    const m = messages[i];
    if (m.kind === 'thinking' && m.text?.trim()) thoughts.push(m.text.trim());
    else if (m.kind === 'tool' && m.tools?.length) tools.push(...m.tools);
  }
  const latest = tools.length ? doingLabel(tools[tools.length - 1]) : '';
  return { start, thoughts, tools, doing: clip(latest, DOING_CHARS) };
}

// Where the model's newest thinking since the last thing the person sent is, or -1.
export function latestThoughtAt(messages) {
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    if (messages[i].kind === 'thinking') return i;
    if (messages[i].kind === 'user') return -1;
  }
  return -1;
}

// That thinking's text, or ''.
export const latestThought = (messages) => messages[latestThoughtAt(messages)]?.text ?? '';

// What the agent is doing now, when its latest step is a tool, e.g. "Read slash.go".
const DOING_CHARS = 90;
export function doingNow(messages) {
  const last = messages[messages.length - 1];
  const t = last?.kind === 'tool' ? last.tools[last.tools.length - 1] : null;
  if (!t) return '';
  return clip(doingLabel(t), DOING_CHARS);
}

// The line under the chat while its helpers (subagents) still run after the
// agent finished its turn; onShow opens the Helpers view.
export function waitingCard(c, onShow) {
  const n = c.helpers ?? 0;
  return h('div', { class: 'msg working waiting' }, h('span', { class: 'spinner' }),
    h('span', {}, `Waiting on ${n} helper${n === 1 ? '' : 's'}`),
    h('button', { type: 'button', class: 'link', onclick: onShow }, 'Show helpers'));
}
