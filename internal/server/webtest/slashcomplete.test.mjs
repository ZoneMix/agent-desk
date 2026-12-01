// Slash completion only requests /api/slash for live agent chats, never for
// stopped threads or desktop chats (which would return 400).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { installFakeDom, FakeElement } from './fakedom.mjs';

installFakeDom();
globalThis.getComputedStyle ??= () => ({});
const { createSlashComplete } = await import('../web/slashcomplete.js');

test('slash completion skips /api/slash for non-agent keys and fetches for agent keys', async () => {
  const calls = [];
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async (url) => {
    calls.push(String(url));
    return { ok: true, json: async () => ({ items: [{ Command: '/plan', Description: 'Plan', Kind: 'command' }] }) };
  };
  try {
    const input = new FakeElement('textarea');
    input.value = '';
    input.selectionStart = 0;
    input.selectionEnd = 0;
    input.scrollTop = 0;
    let currentKey = 'thread:p1/t1';
    const box = createSlashComplete({ input, key: () => currentKey, changed: () => {} });

    box.sync();
    currentKey = 'desktop:d1';
    box.sync();
    currentKey = null;
    box.sync();
    await new Promise((r) => setTimeout(r, 10));
    assert.deepEqual(calls, [], 'non-agent keys must not hit /api/slash');

    currentKey = 'agent:block:a1';
    box.sync();
    await new Promise((r) => setTimeout(r, 10));
    assert.equal(calls.length, 1);
    assert.match(calls[0], /^\/api\/slash\?key=agent%3Ablock%3Aa1$/);
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('slash completion ignores late responses after switching chats', async () => {
  const prevFetch = globalThis.fetch;
  let resolveSlow;
  let count = 0;
  globalThis.fetch = () => {
    count += 1;
    if (count === 1) {
      return new Promise((r) => {
        resolveSlow = () => r({ ok: true, json: async () => ({ items: [{ Command: '/stale', Description: 'Old', Kind: 'command' }] }) });
      });
    }
    return Promise.resolve({ ok: true, json: async () => ({ items: [{ Command: '/fresh', Description: 'New', Kind: 'command' }] }) });
  };
  try {
    const input = new FakeElement('textarea');
    input.value = '/';
    input.selectionStart = 1;
    input.selectionEnd = 1;
    input.scrollTop = 0;
    let currentKey = 'agent:block:slow';
    const box = createSlashComplete({ input, key: () => currentKey, changed: () => {} });

    box.sync(); // in-flight for slow chat
    currentKey = 'agent:block:fast';
    box.sync(); // resolves immediately with /fresh
    await new Promise((r) => setTimeout(r, 10));
    resolveSlow(); // late response for slow chat arrives after switch
    await new Promise((r) => setTimeout(r, 10));

    for (const fn of input.listeners.get('click') ?? []) fn();
    assert.ok(box.root.textContent.includes('/fresh'), `expected /fresh in ${box.root.textContent}`);
    assert.ok(!box.root.textContent.includes('/stale'), `unexpected /stale in ${box.root.textContent}`);
  } finally {
    globalThis.fetch = prevFetch;
  }
});
