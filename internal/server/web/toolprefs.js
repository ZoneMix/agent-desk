// Which chats show or hide their tool activity, remembered per chat in this
// browser. Tool activity is hidden by default so long turns stay compact;
// clicking "Show" saves an override for that chat and redraws open panes.

const STORE_KEY = 'agentdesk.toolPrefs';
const MAX_CHATS = 200; // forget the oldest overrides beyond this
export const TOOLPREFS_EVENT = 'agentdesk-toolprefs';

function load() {
  try {
    return JSON.parse(localStorage.getItem(STORE_KEY) ?? '{}') ?? {};
  } catch {
    return {}; // a damaged entry falls back to the default (hidden)
  }
}

// Hidden by default; returns false only when explicitly shown for this chat.
export const toolsHidden = (chatKey) => Boolean(chatKey) && load()[chatKey] !== false;

export function setToolsHidden(chatKey, hidden) {
  if (!chatKey) return;
  const all = { ...load() };
  delete all[chatKey];
  if (!hidden) all[chatKey] = false; // store only explicit "show" overrides, newest last
  const keys = Object.keys(all);
  for (const k of keys.slice(0, Math.max(0, keys.length - MAX_CHATS))) delete all[k];
  try {
    localStorage.setItem(STORE_KEY, JSON.stringify(all));
  } catch {
    // storage full or blocked: the choice still applies until the page reloads
  }
  if (typeof window?.dispatchEvent === 'function' && typeof CustomEvent === 'function') {
    window.dispatchEvent(new CustomEvent(TOOLPREFS_EVENT, { detail: { chatKey } }));
  }
}
