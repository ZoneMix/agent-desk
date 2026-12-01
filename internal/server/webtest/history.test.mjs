// Up and Down in the message box: earlier prompts, newest first, like a shell.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createHistory, noteSent } from '../web/history.js';

const box = (value = '') => ({
  value, selectionStart: value.length, selectionEnd: value.length,
  setSelectionRange(a, b) { this.selectionStart = a; this.selectionEnd = b; },
});
const press = (key) => ({ key, altKey: false, metaKey: false, ctrlKey: false, shiftKey: false, isComposing: false });
const user = (text, extra = {}) => ({ kind: 'user', text, ...extra });

function setup(chatKey, messages, draft = '') {
  const input = box(draft);
  const history = createHistory({ input, key: () => chatKey, messages: () => messages, onShow() {}, onStart() {} });
  const up = () => { history.onKey(press('ArrowUp')); return input.value; };
  return { input, history, up };
}

test('Up walks prompts newest first, without repeats, relays or lines Claude Code wrote', () => {
  const { up } = setup('agent:walk', [
    user('first'),
    { kind: 'assistant', text: 'ok' },
    user('second  prompt'),
    user('This session is being continued from a previous conversation.'),
    user('second prompt'),
    user('a report', { from: 'thread' }),
    user('with an image\n[Image: /tmp/uploads/0123456789abcdef.png]'),
  ]);
  assert.deepEqual([up(), up(), up(), up()], ['with an image', 'second prompt', 'first', 'first']);
});

test('a prompt sent here leads only until the transcript has it', () => {
  noteSent('agent:here', 'sent here, arrived');
  noteSent('agent:here', 'sent here, not arrived yet');
  const { up } = setup('agent:here', [user('sent here, arrived'), user('typed in the terminal')]);
  assert.deepEqual([up(), up(), up()], ['sent here, not arrived yet', 'typed in the terminal', 'sent here, arrived']);
});

test('esc, or Down past the newest, brings back the draft', () => {
  const { input, history, up } = setup('agent:draft', [user('older')], 'half typed');
  up();
  assert.equal(history.onKey(press('Escape')), true);
  assert.equal(input.value, 'half typed');
  assert.equal(history.browsing(), false);
  up();
  history.onKey(press('ArrowDown'));
  assert.equal(input.value, 'half typed');
  // Up on the second line of a draft moves the cursor, not through history.
  const multi = setup('agent:draft', [user('older')], 'one\ntwo');
  assert.equal(multi.history.onKey(press('ArrowUp')), false);
  assert.equal(multi.input.value, 'one\ntwo');
});
