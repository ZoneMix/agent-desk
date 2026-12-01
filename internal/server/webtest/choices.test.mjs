// The harness table and the older shapes derived from it.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { EFFORTS, HARNESSES, MODELS, MODES, effortName, effortsFor, harnessFor, modeName, modelName } from '../web/choices.js';

test('each harness has what the picker draws', () => {
  for (const x of HARNESSES) {
    assert.ok(x.id && x.label && x.short && x.logo, x.id);
    assert.match(x.color.light, /^#[0-9a-f]{6}$/, x.id);
    assert.match(x.color.dark, /^#[0-9a-f]{6}$/, x.id);
    assert.ok(x.models.length && x.efforts.length && x.modes.length, x.id);
    assert.equal(new Set(x.models.map((m) => m.id)).size, x.models.length, `${x.id} model ids are unique`);
  }
});

test('the old exports keep their shapes', () => {
  assert.deepEqual(MODELS.claude.at(-1), ['default', 'Default']);
  assert.ok(MODELS.claude.some(([id]) => id === 'claude-mythos-5-2'));
  assert.deepEqual(MODELS.grok[0], ['grok-4.7', 'Grok 4.7']);
  assert.deepEqual(EFFORTS.claude, ['low', 'medium', 'high', 'xhigh', 'max']);
  assert.deepEqual(EFFORTS.grok, ['low', 'medium', 'high', 'xhigh']);
  assert.equal(MODES.claude.length, 4);
  assert.deepEqual(MODES.grok.map(([id]) => id), ['plan']);
});

test('names read as each CLI shows them', () => {
  assert.equal(modelName('claude-mythos-5-2'), 'Mythos 5.2');
  assert.equal(modelName('grok-4.7-build-fast'), 'Grok 4.7 Fast');
  assert.equal(modelName('claude-opus-9-1'), 'Opus 9.1');
  assert.equal(modelName(''), 'Model');
  assert.equal(modeName('default'), 'Manual');
  assert.equal(effortName('xhigh'), 'Xhigh');
});

test('a model can narrow its harness efforts', () => {
  assert.deepEqual(effortsFor('grok', 'grok-4.5'), ['low', 'medium', 'high']);
  assert.deepEqual(effortsFor('grok', 'grok-4.7'), EFFORTS.grok);
  assert.deepEqual(effortsFor('claude', 'claude-mythos-5-2'), EFFORTS.claude);
  assert.equal(harnessFor('something-else').id, 'claude');
  assert.equal(harnessFor('agy').label, 'Antigravity');
  assert.deepEqual(effortsFor('agy', 'gemini-4-neon'), ['low', 'medium', 'high', 'xhigh']);
  assert.deepEqual(effortsFor('agy', 'gemini-4-carbon'), ['low', 'medium', 'high']);
  assert.deepEqual(effortsFor('agy', 'gemini-pro-orchestrator-neon'), []);
  assert.equal(modelName('gemini-4-neon-xhigh'), 'Gemini 4 Neon');
});
