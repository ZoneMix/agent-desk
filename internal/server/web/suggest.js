// Claude Code's suggested next prompt, shown over an empty message box:
// send it as it is, put it in the box to edit first, or dismiss it with x.
// The engine sets it only for an agent at rest with no open prompt. A
// dismissed suggestion stays hidden until Claude suggests something else.
import { h, icon } from './dom.js';

const DISMISSED_KEY = 'agentdesk.suggest.dismissed';
const MAX_REMEMBERED = 50;

function loadDismissed() {
  try {
    const saved = JSON.parse(localStorage.getItem(DISMISSED_KEY) ?? '{}');
    return saved && typeof saved === 'object' ? saved : {};
  } catch {
    return {}; // unreadable storage only means dismissed suggestions may show again
  }
}

// chat key -> the suggestion text that was dismissed for it
let dismissed = loadDismissed();

function saveDismissed() {
  const keys = Object.keys(dismissed);
  if (keys.length > MAX_REMEMBERED) dismissed = Object.fromEntries(keys.slice(-MAX_REMEMBERED).map((k) => [k, dismissed[k]]));
  try {
    localStorage.setItem(DISMISSED_KEY, JSON.stringify(dismissed));
  } catch {
    // storage full or blocked: the dismissal still holds until a reload
  }
}

// send(text) goes through the pane's normal send; edit(text) fills the box.
export function createSuggestion({ send, edit }) {
  let current = '';
  let chatKey = '';
  const text = h('span', { class: 'sg-text' });
  const root = h('div', { class: 'suggest', hidden: true },
    h('span', { class: 'sg-label' }, 'Suggested'), text,
    h('button', { type: 'button', class: 'btn small', title: 'Put it in the message box to edit', onclick: () => edit(current) }, 'Edit'),
    h('button', { type: 'button', class: 'btn small primary', title: 'Send it now', onclick: () => send(current) }, 'Send'),
    h('button', {
      type: 'button', class: 'icon-btn sg-dismiss', title: 'Dismiss', 'aria-label': 'Dismiss suggestion',
      onclick: () => {
        if (!chatKey || !current) return;
        dismissed = { ...dismissed, [chatKey]: current };
        saveDismissed();
        root.hidden = true;
      },
    }, icon('close', 'icon tiny')));

  return {
    root,
    current: () => (dismissed[chatKey] === current ? '' : current),
    // Shown only while the box is empty; hidden as soon as you type.
    render(c, boxEmpty) {
      const at = c?.suggestion && !c.prompt && (c.state === 'idle' || c.state === 'done') ? c.suggestion : '';
      chatKey = c?.key ?? '';
      current = at;
      text.textContent = at;
      root.title = at;
      root.hidden = !at || !boxEmpty || dismissed[chatKey] === at;
    },
  };
}
