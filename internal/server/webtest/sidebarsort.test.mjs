// The sidebar's Sort: recent activity first by default, or by name, on
// copies of the lists.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { projectActivity, sortChats, sortId, sortLabel, sortProjects } from '../web/sidebarsort.js';

const chat = (key, title, lastActivity) => ({ key, title, lastActivity });
const chats = [chat('a', 'beta', '2026-01-02T00:00:00Z'), chat('b', 'Alpha', '2026-01-01T00:00:00Z'), chat('c', 'gamma 10', '2026-01-03T00:00:00Z'), chat('d', 'gamma 9', '')];

test('recent activity puts the newest first, and chats with no time last', () => {
  assert.deepEqual(sortChats(chats, 'recent').map((c) => c.key), ['c', 'a', 'b', 'd']);
});

test('name sorts A to Z, ignoring case, numbers in order, by the shown title', () => {
  assert.deepEqual(sortChats(chats, 'name').map((c) => c.key), ['b', 'a', 'd', 'c']);
  const renamed = (c) => (c.key === 'c' ? 'Aardvark' : c.title);
  assert.equal(sortChats(chats, 'name', renamed)[0].key, 'c');
});

test('sorting never changes the list it was given', () => {
  const before = chats.map((c) => c.key);
  sortChats(chats, 'name');
  sortProjects([{ name: 'b', threads: [] }, { name: 'a', threads: [] }], 'name');
  assert.deepEqual(chats.map((c) => c.key), before);
});

test('projects go by their latest thread or orchestrator activity, or by name', () => {
  const projects = [
    { id: 'p1', name: 'Zeta', orchestrator: 'orch1', threads: [{ lastActivity: '2026-01-01T00:00:00Z' }] },
    { id: 'p2', name: 'alpha', orchestrator: '', threads: [{ lastActivity: '', createdAt: '2026-01-05T00:00:00Z' }] },
    { id: 'p3', name: 'Mid', orchestrator: '', threads: [] },
  ];
  const live = [chat('orch1', 'o', '2026-01-09T00:00:00Z')];
  assert.equal(projectActivity(projects[0], live), Date.parse('2026-01-09T00:00:00Z'));
  assert.deepEqual(sortProjects(projects, 'recent', live).map((p) => p.id), ['p1', 'p2', 'p3']);
  assert.deepEqual(sortProjects(projects, 'recent', []).map((p) => p.id), ['p2', 'p1', 'p3']);
  assert.deepEqual(sortProjects(projects, 'name').map((p) => p.id), ['p2', 'p3', 'p1']);
});

test('an unknown choice reads as recent activity', () => {
  assert.equal(sortId('bogus'), 'recent');
  assert.equal(sortLabel(undefined), 'Recent activity');
  assert.equal(sortLabel('name'), 'Name');
});
