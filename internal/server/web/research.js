// The Deep research toggle beside the model, effort and permission chips.
// It shows in Claude chats whose skills and commands (GET /api/slash)
// include a deep-research skill; while it is on, a message goes as that
// command with the text as its request. On or off is remembered per chat.
import { get } from './api.js';
import { h, svgEl } from './dom.js';

const STORE_KEY = 'agentdesk.research'; // chat key -> true, for chats with it on
const SKILL = /^\/(?:[\w.-]+:)?deep-research$/; // /deep-research, or a plugin's, like /anthropic-skills:deep-research
// Claude reports some skills (deep-research among them) only once the engine
// has read its /context list (a reading it keeps for ten minutes), so a list
// without one is asked again soon, then rarely.
const ABSENT_RETRY_MS = 45 * 1000;
const ABSENT_LATER_MS = 10 * 60 * 1000;
const FAILED_RETRY_MS = 15 * 1000;
// A magnifier over lines of text: research through sources.
const GLYPH = ['M10.5 17a6.5 6.5 0 1 0 0-13 6.5 6.5 0 0 0 0 13z', 'M20 20l-4.8-4.8', 'M7.5 9h6', 'M7.5 12h4'];

// The deep-research command in a slash list, or null.
export const researchCommand = (items) => (items ?? []).map((s) => s.Command).find((c) => SKILL.test(c ?? '')) ?? null;

// text as a request to cmd: the command comes first. Text that already is a
// command goes as typed.
export function withResearch(text, cmd) {
  const body = String(text ?? '').trimStart();
  if (!cmd || !body || body.startsWith('/')) return text;
  return `${cmd} ${body}`;
}

function loadOn() {
  try {
    return JSON.parse(localStorage.getItem(STORE_KEY) ?? '{}') ?? {};
  } catch {
    return {}; // storage blocked or unreadable: every chat starts off
  }
}

export const researchOn = (chatKey) => Boolean(chatKey && loadOn()[chatKey]);

export function setResearchOn(chatKey, on) {
  const all = loadOn();
  if (on) all[chatKey] = true; else delete all[chatKey];
  try { localStorage.setItem(STORE_KEY, JSON.stringify(all)); } catch { /* storage blocked: it lasts this visit only */ }
}

const known = new Map(); // chat key -> { cmd, at, failed, tries }
const asking = new Map(); // chat key -> the request in flight

// The chat's deep-research command, from what is known now; asks the engine
// (once at a time) when it does not know yet, and calls changed() on news.
function commandFor(chatKey, changed) {
  const k = known.get(chatKey);
  const wait = k?.failed ? FAILED_RETRY_MS : (k?.tries ?? 0) < 2 ? ABSENT_RETRY_MS : ABSENT_LATER_MS;
  if ((!k || (!k.cmd && Date.now() - k.at > wait)) && !asking.has(chatKey)) {
    const req = get('/api/slash', { key: chatKey })
      .then((out) => ({ cmd: researchCommand(out.items), at: Date.now(), failed: false, tries: (k?.tries ?? 0) + 1 }))
      .catch(() => ({ cmd: null, at: Date.now(), failed: true, tries: k?.tries ?? 0 })) // the chip stays away; asked again later
      .then((next) => {
        asking.delete(chatKey);
        const had = known.get(chatKey)?.cmd ?? null;
        known.set(chatKey, next);
        if (next.cmd !== had) changed();
      });
    asking.set(chatKey, req);
  }
  return k?.cmd ?? null;
}

const usable = (c) => c?.kind === 'agent' && c.agent === 'claude';

// One pane's toggle. key(): its chat key; changed(): redraw the bar.
export function createResearch({ key, changed }) {
  const cmd = (c) => (usable(c) ? commandFor(c.key, changed) : null);
  return {
    // The chip for the bar, or null when this chat has no deep-research skill.
    chip(c) {
      const command = cmd(c);
      if (!command) return null;
      const on = researchOn(c.key);
      const svg = svgEl('svg', { viewBox: '0 0 24 24', class: 'icon tiny', 'aria-hidden': 'true' });
      for (const d of GLYPH) svg.append(svgEl('path', { d }));
      return h('button', {
        type: 'button', class: `chip small research-chip${on ? ' on' : ''}`, 'aria-pressed': String(on),
        title: on ? `Deep research is on: messages go as ${command}. Click to turn it off` : `Deep research: send messages as ${command}`,
        onclick: () => { setResearchOn(c.key, !on); changed(); },
      }, svg, h('span', {}, 'Research'));
    },
    // The text to send: a request to deep research while the toggle is on.
    apply(c, text) {
      const command = cmd(c);
      return command && researchOn(key()) ? withResearch(text, command) : text;
    },
  };
}
