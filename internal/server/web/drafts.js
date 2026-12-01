// What each chat's message box holds besides its queue: the draft and the
// image chips waiting to go. The engine keeps them (drafts.json in its
// state folder), so a reload or a relaunch loses nothing typed. Before the
// engine kept them, this browser's storage did, with the queue;
// migrateLocal moves whatever is still there into the engine, once.
export const LEGACY_KEY = 'agentdesk.drafts';
export const MAX_DRAFT = 20 * 1024; // characters of draft per chat
const DRAFT_MS = 300; // typing settles this long before the draft is saved
const PAGE_ID = /^[0-9A-Za-z_-]{1,64}$/;

// Message text compared with the transcript's, whitespace aside.
export const norm = (s) => String(s ?? '').replace(/\s+/g, ' ').trim();

const chipsOf = (list) => list.map(({ name, path, note }) => ({ name, path, note: note ?? '' }));

// One per pane. key() is the chat shown; load(k) resolves to its saved
// { draft, chips } (null when the engine could not say), save(k, box) to
// whether the engine kept it; filled() runs once the box is filled.
export function createBoxMemory({ input, attachments, key, load, save, filled }) {
  let loading = false; // the chat's saved box is on its way
  let ready = false; // the box holds the saved draft, or what was typed over it
  let typed = false; // the text was changed since the chat was shown
  let unsaved = false; // a change not saved yet
  let filling = false; // the box is being filled, not typed in
  let timer = null;
  let shown = 0; // which show() a late answer belongs to

  function flush() {
    clearTimeout(timer);
    const at = key();
    if (!unsaved || !ready || loading || !at) return;
    unsaved = false;
    save(at, { draft: String(input.value).slice(0, MAX_DRAFT), chips: chipsOf(attachments.ready()) })
      .then((ok) => { if (!ok && key() === at) unsaved = true; }); // tried again on the next change
  }

  // A change to the box. Until the saved box has arrived, nothing is saved:
  // an empty box must never be written over a draft not loaded yet.
  function change(now, text) {
    if (filling) return;
    typed = typed || text;
    unsaved = true;
    clearTimeout(timer);
    if (loading) return; // saved once the saved box has arrived
    ready = true;
    const at = key();
    if (now) flush();
    else timer = setTimeout(() => { if (key() === at) flush(); }, DRAFT_MS);
  }

  function fill(saved) {
    filling = true;
    try {
      if (!typed) input.value = saved.draft ?? '';
      // Images attached meanwhile (taken while the chat was closed) stay too.
      const have = new Set(attachments.ready().map((c) => c.name));
      (saved.chips ?? []).filter((c) => !have.has(c.name)).forEach((c) => attachments.addUploaded(c));
    } finally {
      filling = false;
    }
  }

  return {
    // now: save at once (on send, or after taking a message back).
    draft: (now = false) => change(now, true),
    chips: () => change(true, false),
    // Save what is waiting to be saved, now (before leaving the chat).
    flush,
    destroy: () => { clearTimeout(timer); },
    // Empties the box for chatKey, then fills it from the engine unless it
    // was typed in meanwhile.
    async restore(chatKey) {
      const mine = (shown += 1);
      clearTimeout(timer);
      [typed, unsaved, ready, loading] = [false, false, false, Boolean(chatKey)];
      filling = true;
      try {
        attachments.clear();
        input.value = '';
      } finally {
        filling = false;
      }
      if (!chatKey) return;
      const saved = await load(chatKey);
      if (mine !== shown) return; // another chat is shown now
      loading = false;
      if (saved) fill(saved);
      ready = Boolean(saved) || unsaved; // after a failed load, only a change saves
      if (unsaved) flush();
      filled?.();
    },
  };
}

// What the old storage kept for one chat, in the shape the engine imports.
export function legacyBox(saved) {
  const queue = (Array.isArray(saved?.queue) ? saved.queue : [])
    .filter((q) => typeof q?.text === 'string' && q.text.trim())
    .map((q, i) => ({
      id: PAGE_ID.test(String(q.id ?? '')) ? String(q.id) : `legacy${i}`,
      text: q.text, sending: Boolean(q.sending), seen: Math.max(0, Number(q.seen) || 0),
    }));
  const chips = (Array.isArray(saved?.chips) ? saved.chips : []).filter((c) => c?.name && c?.path);
  return { draft: typeof saved?.draft === 'string' ? saved.draft.slice(0, MAX_DRAFT) : '', chips: chipsOf(chips), queue };
}

const emptyBox = (b) => !b.draft && !b.chips.length && !b.queue.length;

function readLegacy(storage) {
  const raw = storage.getItem(LEGACY_KEY);
  if (raw === null) return {};
  const all = JSON.parse(raw);
  if (!all || typeof all !== 'object' || Array.isArray(all)) throw new Error(`${LEGACY_KEY} is not an object`);
  return all;
}

function writeLegacy(storage, left) {
  if (Object.keys(left).length) storage.setItem(LEGACY_KEY, JSON.stringify(left));
  else storage.removeItem(LEGACY_KEY);
}

// Moves what this browser's storage still keeps into the engine, one chat
// at a time. A chat leaves storage only once importChat(key, box) resolves
// true (the engine saved it); the rest stay to be tried on the next load.
// Damaged storage is left as it is, for a person to look at.
export async function migrateLocal(storage, importChat) {
  let all;
  try {
    all = readLegacy(storage);
  } catch (err) {
    return { moved: 0, left: 0, error: err.message };
  }
  let left = { ...all };
  let moved = 0;
  for (const [chatKey, saved] of Object.entries(all)) {
    const box = legacyBox(saved);
    if (!emptyBox(box) && !(await importChat(chatKey, box))) continue;
    const { [chatKey]: _taken, ...rest } = left;
    left = rest;
    moved += 1;
    try {
      writeLegacy(storage, left);
    } catch (err) {
      return { moved, left: Object.keys(left).length, error: err.message };
    }
  }
  return { moved, left: Object.keys(left).length };
}
