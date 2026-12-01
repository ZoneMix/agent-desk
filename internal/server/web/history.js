// Up and Down in the message box walk back through the chat's earlier
// prompts, like a shell: its own messages from the transcript, plus ones
// sent from this device that the transcript doesn't have yet. Going past the
// newest (or esc) brings back what you were typing before you started.
import { norm } from './drafts.js';

const MAX = 100;
const IMAGE_LINE = /^\[Image: .+\]$/;
const PASTED = /<pasted_content>[\s\S]*?<\/pasted_content>|\[Pasted text #\d+[^\]]*\]/g;
// Lines Claude Code writes as if you typed them.
const NOT_TYPED = /^(\[Request interrupted|This session is being continued|Caveat:)/;

const sentHere = new Map(); // chat key -> prompts sent from this device, newest first

function clean(text) {
  return String(text ?? '').replace(PASTED, '').split('\n').filter((l) => !IMAGE_LINE.test(l.trim())).join('\n').trim();
}

export function noteSent(chatKey, text) {
  const t = clean(text);
  if (!chatKey || !t) return;
  sentHere.set(chatKey, [t, ...(sentHere.get(chatKey) ?? []).filter((x) => norm(x) !== norm(t))].slice(0, MAX));
}

// input: the box; key(), messages(): the chat and its transcript;
// onShow(): redraw around a recalled prompt; onStart(): save the draft.
export function createHistory({ input, key, messages, onShow, onStart }) {
  let index = -1; // -1: not browsing
  let draft = '';
  let edits = new Map(); // index -> your edit of that prompt, until you send or esc

  function list() {
    const fromTranscript = messages().filter((m) => m.kind === 'user' && !m.from && !NOT_TYPED.test(m.text ?? ''))
      .map((m) => clean(m.text)).reverse();
    // Newest first: this device's prompts lead only until the transcript has
    // them; from then on the transcript's order holds (prompts typed
    // elsewhere may be newer).
    const inTranscript = new Set(fromTranscript.map(norm));
    const notYet = (sentHere.get(key()) ?? []).filter((t) => !inTranscript.has(norm(t)));
    const seen = new Set();
    const out = [];
    for (const t of [...notYet, ...fromTranscript]) {
      const n = norm(t);
      if (!t || seen.has(n)) continue;
      seen.add(n);
      out.push(t);
    }
    return out.slice(0, MAX);
  }

  function put(text) {
    input.value = text;
    input.setSelectionRange(text.length, text.length);
    onShow();
  }
  const at = (all, i) => edits.get(i) ?? all[i];

  const stop = () => { index = -1; draft = ''; edits = new Map(); };

  // Returns true when the key was history's (the caller then stops it).
  function onKey(e) {
    if (e.altKey || e.metaKey || e.ctrlKey || e.shiftKey || e.isComposing) return false;
    if (e.key === 'Escape') {
      if (index < 0) return false;
      put(draft);
      stop();
      return true;
    }
    const before = input.value.slice(0, input.selectionStart);
    const after = input.value.slice(input.selectionEnd);
    if (e.key === 'ArrowUp') {
      if (input.value && before.includes('\n')) return false; // move up a line instead
      const all = list();
      if (index + 1 >= all.length) return true; // nothing older: stay put
      if (index < 0) { draft = input.value; onStart(); }
      index += 1;
      put(at(all, index));
      return true;
    }
    if (e.key === 'ArrowDown') {
      if (index < 0 || after.includes('\n')) return false;
      index -= 1;
      if (index < 0) { put(draft); stop(); } else put(at(list(), index));
      return true;
    }
    return false;
  }

  return {
    onKey,
    // An edit of a recalled prompt stays with it while you browse; history
    // itself is unchanged, and Enter sends the edit as a new message.
    onInput: () => { if (index >= 0) edits.set(index, input.value); },
    browsing: () => index >= 0,
    // Leaving the chat mid-browse: the draft goes back in the box first.
    settle: () => { if (index >= 0) { input.value = draft; stop(); } },
    reset: stop,
  };
}
