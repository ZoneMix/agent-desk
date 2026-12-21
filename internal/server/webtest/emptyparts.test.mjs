// Views built from optional parts leave a missing part out. The browser's own
// append and replaceChildren would write it as the word "null".
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fakeDocument, FakeElement, installFakeDom } from './fakedom.mjs';

installFakeDom();
Object.assign(globalThis, { innerWidth: 800, innerHeight: 600 });
FakeElement.prototype.focus = () => {};
FakeElement.prototype.getBoundingClientRect = () => ({ left: 0, right: 0, top: 0, bottom: 0, width: 0, height: 0 });
const { initFixes } = await import('../web/fixes.js');
const { createTasksView } = await import('../web/tasks.js');

const answer = (body) => { globalThis.fetch = async () => ({ ok: true, status: 200, json: async () => body }); };
const settled = () => new Promise((done) => { setImmediate(done); });

test('a fix still being looked into shows its title and status only', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] }); // the next poll
  answer({ enabled: true, fixes: [{ id: 'f1', title: 'Queue stalls', status: 'investigating', summary: '', files: null }] });
  const popovers = new FakeElement('div');
  t.mock.method(fakeDocument, 'getElementById', () => popovers);
  let badge = null;
  initFixes({ after: (el) => { badge = el; } });
  await settled();
  badge.listeners.get('click')[0]();
  assert.equal(popovers.querySelector('.fix-row').textContent, 'Queue stallsLooking into it');
});

test('the Tasks view heads only the groups it has', async () => {
  const running = { id: 'a', kind: 'shell', state: 'running', description: 'Build', started: '2026-01-01T00:00:00Z' };
  const finished = { id: 'b', kind: 'shell', state: 'done', description: 'Lint', started: '2026-01-01T00:00:00Z', ended: '2026-01-01T00:01:00Z' };
  for (const [tasks, heads] of [[[running], ['Running (1)']], [[finished], ['Finished']], [[running, finished], ['Running (1)', 'Finished']]]) {
    answer({ tasks });
    const view = createTasksView({ key: () => 'agent:a' });
    view.start();
    await settled();
    view.stop();
    const body = view.root.children[0];
    assert.deepEqual(body.children.filter((c) => c.tagName === 'h3').map((c) => c.textContent), heads);
    assert.ok(!body.textContent.includes('null'), body.textContent);
  }
});
