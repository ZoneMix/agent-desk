// Notifications in the Mac app. When an agent starts needing you, or
// finishes a turn, while Agent Desk is in the background, ask the native
// app (window.webkit.messageHandlers.agentdesk) to post one. Clicking it
// opens that chat. In a browser there is no native app, so this does nothing.
import { clip } from './dom.js';
import { shownState } from './chatstate.js';

const COOLDOWN_MS = 15000; // at most one notification per chat in this time
const TITLE_CHARS = 80;
const BODY_CHARS = 140;

let previous = null; // chat key -> state at the last update
const sentAt = new Map();

const shell = () => window.webkit?.messageHandlers?.agentdesk ?? null;

// Waiting on helpers counts as still working, so "finished" comes when they do.
const stateOf = (c) => (c.prompt ? 'blocked' : shownState(c) === 'waiting' ? 'working' : c.state);

function messageFor(c, before) {
  const now = stateOf(c);
  if (now === 'blocked' && before !== 'blocked') {
    return { title: `${c.title} needs you`, body: clip(c.prompt?.question || c.preview, BODY_CHARS) || 'It is waiting for your answer.' };
  }
  if (before === 'working' && (now === 'done' || now === 'idle')) {
    return { title: `${c.title} finished`, body: clip(c.preview, BODY_CHARS) };
  }
  return null;
}

// noteState compares each agent with the last update and notifies on change.
export function noteState(chats) {
  const agents = chats.filter((c) => c.kind === 'agent' && !c.archived);
  const before = previous;
  previous = new Map(agents.map((c) => [c.key, stateOf(c)]));
  const native = shell();
  if (!before || !native || document.hasFocus()) return; // the first update only sets the baseline
  for (const c of agents) {
    const msg = messageFor(c, before.get(c.key));
    if (!msg || Date.now() - (sentAt.get(c.key) ?? 0) < COOLDOWN_MS) continue;
    sentAt.set(c.key, Date.now());
    native.postMessage({ type: 'notify', key: c.key, title: clip(msg.title, TITLE_CHARS), body: msg.body });
  }
}

// The native app calls this when a notification is clicked.
window.agentDeskOpenChat = (key) => {
  if (typeof key !== 'string' || !/^(?:agent|acp):[\w:.-]+$/.test(key)) return;
  location.hash = encodeURIComponent(key);
  window.dispatchEvent(new CustomEvent('agentdesk:open-chat', { detail: key }));
};
