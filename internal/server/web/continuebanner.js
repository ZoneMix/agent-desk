// The bar under a Claude Desktop chat: Continue in Rex, and what came of it.
// The copy opens in a new Rex tab and shows in Agent Desk once Claude is at
// its prompt; Claude may first ask a question in that tab (trust the folder,
// allow CLAUDE.md imports), so the bar says where to look. The engine starts
// one copy per chat at a time; a second click reports the first.
import { clock, h, icon } from './dom.js';

const HOLD_MS = 5 * 60 * 1000; // as long as the engine holds a second copy back
const states = new Map(); // chat key -> { busy } or { session, since }

const QUESTION_NOTE = 'If Claude asks something there first, such as whether to trust the folder, answer it in Rex. The copy shows here once it is at its prompt.';

function startedText(s) {
  const when = clock(s.since);
  return `Started a copy in Rex${when ? ` at ${when}` : ''}, in the session “${s.session}”.`;
}

// act(path, body) posts for this chat and resolves to the answer, or null
// (it shows the error). changed() redraws the bar.
export function continueBanner(c, act, changed) {
  const s = states.get(c.key);
  const fresh = s?.since && Date.now() - Date.parse(s.since) < HOLD_MS;
  const start = async () => {
    states.set(c.key, { busy: true });
    changed();
    const out = await act('/api/continue', {});
    if (out?.session) states.set(c.key, { session: out.session, since: out.since });
    else states.delete(c.key);
    changed();
  };
  if (fresh) {
    return h('div', { class: 'banner continued', role: 'status' },
      h('span', { class: 'banner-text' }, h('strong', {}, startedText(s)), ' ', QUESTION_NOTE),
      h('span', { class: 'btn done', 'aria-hidden': 'true' }, icon('check', 'icon tiny'), 'In Rex'));
  }
  return h('div', { class: 'banner' }, h('span', {}, 'This conversation lives in Claude Desktop.'),
    h('button', { type: 'button', class: 'btn primary', disabled: Boolean(s?.busy), onclick: start }, s?.busy ? 'Starting in Rex…' : 'Continue in Rex'));
}
