// The Requests view's shaping: messages with their parts, the Open filter,
// progress, the header chip and the status menu.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { chipText, progress, sections, signature, statusChoices, tree, visible } from '../web/requestlist.js';

// As the engine sends them: newest first.
const items = [
  { id: 5, text: 'And dark mode', status: 'open' },
  { id: 4, parent: 2, text: 'update the docs', status: 'done' },
  { id: 3, parent: 2, text: 'add a retry flag', status: 'doing' },
  { id: 2, text: 'Two more:\n- add a retry flag\n- update the docs', status: 'doing' },
  { id: 1, text: 'Fix the login redirect', status: 'done' },
  { id: 0, text: 'Asked before tracking', status: 'open', earlier: true },
];

test('messages newest first, each with its parts in the order asked', () => {
  const t = tree(items.filter((it) => !it.earlier));
  assert.deepEqual(t.map((e) => [e.item.id, e.parts.map((p) => p.id)]), [[5, []], [2, [3, 4]], [1, []]]);
  // A carried part without its message stands alone.
  assert.deepEqual(tree([{ id: 9, parent: 7, status: 'open' }]).map((e) => e.item.id), [9]);
});

test('earlier messages are kept apart', () => {
  const s = sections(items);
  assert.deepEqual(s.earlier.map((e) => e.item.id), [0]);
  assert.equal(s.current.length, 3);
});

test('Open shows what is left: unfinished messages and their unfinished parts', () => {
  const open = visible(sections(items).current, 'open');
  assert.deepEqual(open.map((e) => [e.item.id, e.parts.map((p) => p.id)]), [[5, []], [2, [3]]]);
  assert.equal(visible(sections(items).current, 'all').length, 3);
});

test('Open hides a parent row when all of its parts are dropped or done', () => {
  const settledParents = tree([
    { id: 12, parent: 10, text: 'second part', status: 'dropped' },
    { id: 11, parent: 10, text: 'first part', status: 'dropped' },
    { id: 10, text: 'Two dropped parts', status: 'open' },
    { id: 15, parent: 13, text: 'done part', status: 'done' },
    { id: 14, parent: 13, text: 'dropped part', status: 'dropped' },
    { id: 13, text: 'Done and dropped parts', status: 'doing' },
    { id: 16, text: 'Standalone open request', status: 'open' },
  ]);
  const open = visible(settledParents, 'open');
  assert.deepEqual(open.map((e) => e.item.id), [16]);
  assert.deepEqual(visible(settledParents, 'all').map((e) => e.item.id), [10, 13, 16]);
});

test('progress and the header chip', () => {
  assert.deepEqual(progress({ done: 2, total: 4 }), { done: 2, total: 4, share: 0.5, label: '2 of 4 done' });
  assert.equal(progress(null).label, 'No requests yet');
  assert.equal(chipText(null), null);
  assert.equal(chipText({ done: 0, total: 0 }), null);
  assert.deepEqual(chipText({ done: 1, total: 3 }), { text: '1/3', title: '2 requests still open, 1 of 3 done. Show them', allDone: false });
  assert.equal(chipText({ done: 3, total: 3 }).allDone, true);
});

test('the status menu marks the current status and drop is the danger', () => {
  const menu = statusChoices({ status: 'doing' });
  assert.deepEqual(menu.map((m) => [m.value, m.checked, m.danger]), [['open', false, false], ['doing', true, false], ['done', false, false], ['dropped', false, true]]);
});

test('the signature changes with what is shown, not with the order of keys', () => {
  const a = signature({ counts: { done: 1 }, items: [{ id: 1, status: 'open', text: 'x' }] });
  assert.equal(a, signature({ items: [{ text: 'x', status: 'open', id: 1 }], counts: { done: 1 } }));
  assert.notEqual(a, signature({ counts: { done: 1 }, items: [{ id: 1, status: 'done', text: 'x' }] }));
});
