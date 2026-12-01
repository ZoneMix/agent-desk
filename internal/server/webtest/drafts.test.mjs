// The message box kept by the engine, and the one-time move of what this
// window kept in its own storage before the engine kept queues.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createBoxMemory, LEGACY_KEY, legacyBox, migrateLocal } from '../web/drafts.js';

const later = () => {
  let resolve;
  const promise = new Promise((r) => { resolve = r; });
  return { promise, resolve };
};

// A pane's box: the input, its image chips (whose changes reach memory as
// the pane wires them), and an engine whose load answers when told.
function box(chatKey) {
  const env = { key: chatKey, saves: [], load: later() };
  env.input = { value: '' };
  env.attachments = {
    items: [],
    ready() { return this.items; },
    clear() { this.items = []; env.memory?.chips(); },
    addUploaded(c) { this.items = [...this.items, c]; env.memory?.chips(); },
  };
  env.memory = createBoxMemory({
    input: env.input, attachments: env.attachments, key: () => env.key,
    load: () => env.load.promise,
    save: async (k, b) => { env.saves.push([k, b]); return true; },
  });
  return env;
}

const chip = { name: '0123456789abcdef.png', path: '/u/0123456789abcdef.png', note: '' };

test('a reload fills the box from the engine; an empty box never saves over a draft still loading', async () => {
  const env = box('agent:block:d1');
  const shown = env.memory.restore('agent:block:d1');
  env.memory.flush(); // leaving at once
  env.attachments.addUploaded(chip); // an image taken while the chat was closed
  assert.deepEqual(env.saves, []);
  env.load.resolve({ draft: 'half typed', chips: [] });
  await shown;
  assert.equal(env.input.value, 'half typed');
  assert.deepEqual(env.saves, [['agent:block:d1', { draft: 'half typed', chips: [chip] }]]);
});

test('typing before the saved draft arrives wins, and is saved once it has', async () => {
  const env = box('agent:block:d2');
  const shown = env.memory.restore('agent:block:d2');
  env.input.value = 'new words';
  env.memory.draft(true);
  assert.deepEqual(env.saves, []);
  env.load.resolve({ draft: 'older draft', chips: [] });
  await shown;
  assert.equal(env.input.value, 'new words');
  assert.deepEqual(env.saves.map(([, b]) => b.draft), ['new words']);
});

test('after a failed load only a change saves', async () => {
  const env = box('agent:block:d3');
  const shown = env.memory.restore('agent:block:d3');
  env.load.resolve(null);
  await shown;
  env.memory.flush();
  assert.deepEqual(env.saves, []);
  env.input.value = 'typed after';
  env.memory.draft(true);
  assert.deepEqual(env.saves.map(([, b]) => b.draft), ['typed after']);
});

test('an answer for a chat no longer shown is dropped', async () => {
  const env = box('agent:block:old');
  const first = env.memory.restore('agent:block:old');
  const firstLoad = env.load;
  env.key = 'agent:block:new';
  env.load = later();
  const second = env.memory.restore('agent:block:new');
  firstLoad.resolve({ draft: 'for the old chat', chips: [] });
  await first;
  assert.equal(env.input.value, '');
  env.load.resolve({ draft: 'for the new chat', chips: [] });
  await second;
  assert.equal(env.input.value, 'for the new chat');
});

// localStorage as a Map.
function storage(initial) {
  const m = new Map(initial === undefined ? [] : [[LEGACY_KEY, typeof initial === 'string' ? initial : JSON.stringify(initial)]]);
  return { getItem: (k) => m.get(k) ?? null, setItem: (k, v) => { m.set(k, String(v)); }, removeItem: (k) => { m.delete(k); }, raw: () => m.get(LEGACY_KEY) };
}

// What lost queued messages on 2026-11-29: the queue lived in this storage.
// Now it moves to the engine, and leaves only once the engine saved it.
test('what this window kept moves to the engine, each chat leaving storage only once saved', async () => {
  const kept = {
    'agent:block:m1': { draft: '', queue: [{ id: 'x1', text: 'kept one' }, { id: 'x2', text: 'caught', sending: true, seen: 1 }], chips: [] },
    'agent:block:m2': { draft: 'half typed', queue: [], chips: [chip] },
  };
  const s = storage(kept);
  const sent = [];
  const refuse = new Set(['agent:block:m2']);
  const importChat = async (key, b) => { sent.push([key, b]); return !refuse.has(key); };
  assert.deepEqual(await migrateLocal(s, importChat), { moved: 1, left: 1 });
  assert.deepEqual(sent[0], ['agent:block:m1', { draft: '', chips: [], queue: [{ id: 'x1', text: 'kept one', sending: false, seen: 0 }, { id: 'x2', text: 'caught', sending: true, seen: 1 }] }]);
  assert.deepEqual(Object.keys(JSON.parse(s.raw())), ['agent:block:m2']); // the refused chat stays
  refuse.clear();
  assert.deepEqual(await migrateLocal(s, importChat), { moved: 1, left: 0 });
  assert.equal(s.raw(), undefined);
  assert.deepEqual(await migrateLocal(s, importChat), { moved: 0, left: 0 }); // nothing left to move
});

test('damaged storage is left as it is', async () => {
  const s = storage('{not json');
  const out = await migrateLocal(s, async () => true);
  assert.equal(out.moved, 0);
  assert.ok(out.error);
  assert.equal(s.raw(), '{not json');
});

test('an old message keeps the same id on every try, so the engine takes it once', () => {
  const saved = { queue: [{ id: 'ok1', text: 'a' }, { text: 'no id' }, { id: 'bad id!', text: 'b' }, { id: 'e', text: '   ' }] };
  const ids = (b) => b.queue.map((q) => q.id);
  assert.deepEqual(ids(legacyBox(saved)), ['ok1', 'legacy1', 'legacy2']);
  assert.deepEqual(ids(legacyBox(saved)), ids(legacyBox(saved)));
});
