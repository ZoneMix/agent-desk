// How a thread's state reads in the Threads list, the graph and the sidebar.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { counts, orchestratorInfo, stateInfo } from '../web/threadstate.js';

test('each thread reads as its group, label and tone', () => {
  const cases = [
    [{ state: 'blocked' }, 'needs', 'Needs you', 'needs'],
    [{ state: 'waiting', depsDone: 1, depsTotal: 3 }, 'waiting', 'Waiting 1/3', 'waiting'],
    [{ state: 'waiting', depsTotal: 0 }, 'waiting', 'Waiting', 'waiting'],
    [{ state: 'working', closed: true }, 'done', 'Closed', 'stopped'],
    [{ state: 'resolved', closed: true }, 'resolved', 'Resolved', 'resolved'],
    [{ state: 'rebooting' }, 'done', 'rebooting', 'idle'],
  ];
  for (const [t, group, label, tone] of cases) {
    assert.deepEqual(stateInfo(t), { group, label, tone }, JSON.stringify(t));
  }
  assert.deepEqual(counts({ threads: cases.map(([t]) => t) }), { needs: 1, working: 0, waiting: 2, done: 2, resolved: 1 });
});

test('the orchestrator needs you while its chat shows a prompt', () => {
  assert.equal(orchestratorInfo({ orchestratorState: 'working' }, { prompt: { question: 'Go on?' } }).label, 'Needs you');
  assert.equal(orchestratorInfo({ orchestratorState: 'needs_trust' }, null).label, 'Trust folder');
  assert.equal(orchestratorInfo({ orchestratorState: 'needs_trust' }, null).tone, 'needs');
  assert.equal(orchestratorInfo({ orchestratorState: 'working' }, {}).label, 'Working');
  assert.equal(orchestratorInfo({ orchestratorState: '' }, null).tone, 'stopped');
});
