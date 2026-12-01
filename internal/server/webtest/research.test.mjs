// The Deep research toggle: which command it uses, how it shapes a message,
// and that on or off is kept per chat.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { installFakeDom } from './fakedom.mjs';

installFakeDom();
const { researchCommand, researchOn, setResearchOn, withResearch } = await import('../web/research.js');

const item = (Command) => ({ Command, Description: '', Kind: 'skill' });

test('the deep-research skill is found by name, a plugin\'s too, and nothing else', () => {
  assert.equal(researchCommand([item('/review'), item('/anthropic-skills:deep-research')]), '/anthropic-skills:deep-research');
  assert.equal(researchCommand([item('/deep-research')]), '/deep-research');
  assert.equal(researchCommand([item('/design:user-research'), item('/deep-research-notes'), item('/research')]), null);
  assert.equal(researchCommand(undefined), null);
});

test('the command goes first, and text that is a command goes as typed', () => {
  const cmd = '/anthropic-skills:deep-research';
  assert.equal(withResearch('compare the options', cmd), `${cmd} compare the options`);
  assert.equal(withResearch('  leading space', cmd), `${cmd} leading space`);
  assert.equal(withResearch('look\n\n[Image: /tmp/uploads/0123456789abcdef.png]', cmd), `${cmd} look\n\n[Image: /tmp/uploads/0123456789abcdef.png]`);
  assert.equal(withResearch('/compact now', cmd), '/compact now');
  assert.equal(withResearch('   ', cmd), '   ');
  assert.equal(withResearch('plain', null), 'plain');
});

test('on or off is remembered per chat', () => {
  setResearchOn('agent:a', true);
  assert.equal(researchOn('agent:a'), true);
  assert.equal(researchOn('agent:b'), false);
  setResearchOn('agent:a', false);
  assert.equal(researchOn('agent:a'), false);
  assert.equal(localStorage.getItem('agentdesk.research'), '{}');
});
