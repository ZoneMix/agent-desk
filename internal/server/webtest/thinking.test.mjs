// Unified thinking, default-hidden tool activity, active Working dropdown,
// and human-readable tool labels for Claude and Antigravity (agy).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { installFakeDom } from './fakedom.mjs';

installFakeDom();
const { activeWork, doingNow, latestThought, latestThoughtAt, renderMessages, workingCard } = await import('../web/messages.js');
const { setToolsHidden, toolsHidden } = await import('../web/toolprefs.js');
const { toolActivitySummary } = await import('../web/toolrun.js');

const msgs = [
  { kind: 'user', text: 'first' },
  { kind: 'thinking', text: 'old thought' },
  { kind: 'assistant', text: 'done' },
  { kind: 'user', text: 'second' },
  { kind: 'thinking', text: 'step 1 thought' },
  { kind: 'tool', tools: [{ name: 'read_file', summary: '/tmp/a.go' }] },
  { kind: 'thinking', text: 'step 2 thought' },
  { kind: 'tool', tools: [{ name: 'run_command', summary: 'Run tests' }] },
];
const chat = { key: 'agent:thinking-test', agent: 'agy' };
const thoughts = (nodes) => nodes.filter((n) => n.classList.contains('thinking'));

test('tool activity is hidden by default and toggles cleanly per chat', () => {
  const k = 'agent:default-hidden-check';
  assert.equal(toolsHidden(k), true);
  setToolsHidden(k, false);
  assert.equal(toolsHidden(k), false);
  setToolsHidden(k, true);
  assert.equal(toolsHidden(k), true);
});

test('the newest thinking and active work span collect all steps since the last reply', () => {
  assert.equal(latestThoughtAt(msgs), 6);
  assert.equal(latestThought(msgs), 'step 2 thought');
  assert.equal(latestThoughtAt(msgs.slice(0, 4)), -1, 'none since the last message');
  assert.equal(latestThought([]), '');

  const work = activeWork(msgs);
  assert.equal(work.start, 4);
  assert.deepEqual(work.thoughts, ['step 1 thought', 'step 2 thought']);
  assert.equal(work.tools.length, 2);
  assert.equal(work.doing, 'Run tests');
});

test('multi-step thinking across hidden tools merges into one Thinking dropdown and folds under Working', () => {
  // Default hidden tools: steps 1 and 2 merge into ONE Thinking dropdown, not two.
  const settled = renderMessages(msgs, chat);
  const settledThoughts = thoughts(settled);
  assert.equal(settledThoughts.length, 2, 'one for turn 1, one combined for turn 2');
  assert.ok(settledThoughts[1].textContent.includes('step 1 thought'));
  assert.ok(settledThoughts[1].textContent.includes('step 2 thought'));
  assert.ok(settled.some((n) => n.classList.contains('tools-hidden-note')));

  // While working: hideFrom omits the entire active turn from chat above Working.
  const during = renderMessages(msgs, chat, { hideFrom: 4 });
  assert.equal(thoughts(during).length, 1);
  assert.ok(thoughts(during)[0].textContent.includes('old thought'));
  assert.ok(!during.some((n) => n.classList.contains('tools-hidden-note')), 'no redundant hidden note when only active turn has tools');

  // Working dropdown holds both combined thinking and the active turn tool run.
  const work = activeWork(msgs);
  const card = workingCard(() => {}, { doing: work.doing, thoughts: work.thoughts, tools: work.tools, chatKey: chat.key });
  assert.equal(card.tagName, 'details');
  assert.ok(card.textContent.includes('Run tests'));
  assert.ok(card.textContent.includes('step 1 thought'));
  assert.ok(card.textContent.includes('step 2 thought'));
  assert.ok(card.textContent.includes('Read a.go, ran a command'));

  // After turn finishes: revealFrom marks the unified turn thinking as revealed.
  const revealed = thoughts(renderMessages(msgs, chat, { revealFrom: 4 }));
  assert.deepEqual(revealed.map((n) => n.classList.contains('revealed')), [false, true]);
});

test('Antigravity snake_case tools format with human verbs', () => {
  const sum = toolActivitySummary([
    { name: 'read_file', summary: '/a/foo.go' },
    { name: 'read_file', summary: '/a/bar.go' },
    { name: 'run_command', summary: 'go test' },
    { name: 'search_web', summary: 'docs' },
  ]);
  assert.equal(sum, 'Read 2 files, ran a command, searched the web');
  assert.equal(doingNow([{ kind: 'tool', tools: [{ name: 'read_file', summary: '/x/slash.go' }] }]), 'Read slash.go');
});
