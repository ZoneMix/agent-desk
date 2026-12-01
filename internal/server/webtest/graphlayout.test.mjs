// The project graph: HEAD on top, each thread below its parent and below
// every thread it waits for.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { CARD_H, CARD_W, HEAD, layoutGraph } from '../web/graphlayout.js';

const at = (minute) => new Date(Date.UTC(2026, 0, 1, 0, minute)).toISOString();
const byId = (g) => new Map(g.nodes.map((n) => [n.id, n]));
const edgeSet = (g) => new Set(g.edges.map((e) => `${e.from}>${e.to}:${e.kind}`));

test('a thread that waits for others sits below all of them and hangs from them, not from HEAD', () => {
  const g = layoutGraph([
    { id: 'a', createdAt: at(1) },
    { id: 'b', createdAt: at(2) },
    { id: 'c', after: ['a', 'b'], createdAt: at(3) },
    { id: 'd', parent: 'a', createdAt: at(4) },
  ]);
  const n = byId(g);
  assert.deepEqual(['a', 'b', 'c', 'd'].map((id) => n.get(id).rank), [1, 1, 2, 2]);
  assert.ok(n.get('c').y > n.get('a').y);
  assert.deepEqual(edgeSet(g), new Set([
    `${HEAD}>a:tree`, `${HEAD}>b:tree`, 'a>c:after', 'b>c:after', 'a>d:tree',
  ]));
});

test('cycles, self links and unknown ids still give every thread a card', () => {
  const g = layoutGraph([
    { id: 'a', after: ['b'] },
    { id: 'b', after: ['a'] },
    { id: 'c', after: ['gone'], parent: 'gone' },
    { id: 'd', parent: 'd', after: ['d'] },
  ]);
  assert.deepEqual(g.nodes.map((x) => x.id).sort(), [HEAD, 'a', 'b', 'c', 'd'].sort());
  const edges = edgeSet(g);
  assert.ok(edges.has(`${HEAD}>c:tree`) && edges.has(`${HEAD}>d:tree`));
  assert.ok(![...edges].some((e) => e.includes('gone') || e === 'd>d:after'));
});

test('cards in one rank keep creation order, never overlap, and fit the canvas', () => {
  const minutes = [5, 1, 4, 2, 3];
  const g = layoutGraph(minutes.map((m) => ({ id: `t${m}`, createdAt: at(m) })));
  const row = g.nodes.filter((x) => x.rank === 1).sort((p, q) => p.x - q.x);
  assert.deepEqual(row.map((x) => x.id), ['t1', 't2', 't3', 't4', 't5']);
  row.slice(1).forEach((x, i) => assert.ok(x.x - row[i].x >= CARD_W, `${row[i].id} and ${x.id} overlap`));
  for (const x of g.nodes) {
    assert.ok(x.x >= 0 && x.x + CARD_W <= g.width, `${x.id} is outside the canvas width`);
    assert.ok(x.y >= 0 && x.y + CARD_H <= g.height, `${x.id} is outside the canvas height`);
  }
});
