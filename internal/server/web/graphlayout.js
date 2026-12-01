// Lays out a project's threads as a build graph: the orchestrator (HEAD)
// on top, each thread one rank below its tree parent and below every thread
// it waits for. Pure: no DOM, so it can be checked under node.

export const HEAD = '__head';
export const CARD_W = 216;
export const CARD_H = 112;
const GAP_X = 28;
const GAP_Y = 72;
const PAD = 32;

// A thread's tree parent: its parent thread when that exists, else HEAD.
function treeParent(t, byId) {
  return t.parent && t.parent !== t.id && byId.has(t.parent) ? t.parent : HEAD;
}

function depsOf(t, byId) {
  return (t.after ?? []).filter((d) => d !== t.id && byId.has(d));
}

// Rank = 1 + the deepest of its tree parent and its dependencies. A cycle
// (which the engine should never allow) is cut where it is found.
function ranks(threads, byId) {
  const rank = new Map([[HEAD, 0]]);
  const visiting = new Set();
  const visit = (id) => {
    if (rank.has(id)) return rank.get(id);
    if (visiting.has(id)) return 0;
    visiting.add(id);
    const t = byId.get(id);
    const ups = [treeParent(t, byId), ...depsOf(t, byId)];
    const r = 1 + Math.max(...ups.map(visit));
    visiting.delete(id);
    rank.set(id, r);
    return r;
  };
  threads.forEach((t) => visit(t.id));
  return rank;
}

// Space a rank's nodes at least one card apart, keeping each near the
// centre of the nodes above it that it hangs from.
function placeRank(ids, desired) {
  const step = CARD_W + GAP_X;
  const order = [...ids].sort((a, b) => desired.get(a) - desired.get(b));
  const xs = [];
  order.forEach((id, i) => { xs.push(i === 0 ? desired.get(id) : Math.max(desired.get(id), xs[i - 1] + step)); });
  const want = order.reduce((s, id) => s + desired.get(id), 0) / order.length;
  const have = xs.reduce((s, x) => s + x, 0) / xs.length;
  return new Map(order.map((id, i) => [id, xs[i] + want - have]));
}

export function layoutGraph(threads = []) {
  const byId = new Map(threads.map((t) => [t.id, t]));
  const rank = ranks(threads, byId);
  const created = (id) => Date.parse(byId.get(id)?.createdAt ?? '') || 0;
  const edges = [];
  for (const t of threads) {
    const deps = depsOf(t, byId);
    const parent = treeParent(t, byId);
    // A thread that waits on others hangs from them; drawing the implicit
    // HEAD link as well would cut through the threads above it.
    if (parent !== HEAD || !deps.length) edges.push({ from: parent, to: t.id, kind: 'tree' });
    deps.forEach((d) => edges.push({ from: d, to: t.id, kind: 'after' }));
  }
  const ups = new Map();
  edges.forEach((e) => ups.set(e.to, [...(ups.get(e.to) ?? []), e.from]));

  const byRank = new Map();
  for (const [id, r] of rank) byRank.set(r, [...(byRank.get(r) ?? []), id]);
  const x = new Map([[HEAD, 0]]);
  const depth = Math.max(...byRank.keys());
  for (let r = 1; r <= depth; r += 1) {
    const ids = (byRank.get(r) ?? []).sort((a, b) => created(a) - created(b));
    if (!ids.length) continue;
    const desired = new Map(ids.map((id, i) => {
      const above = (ups.get(id) ?? []).filter((u) => x.has(u));
      const centre = above.length ? above.reduce((s, u) => s + x.get(u), 0) / above.length : 0;
      return [id, centre + i * 0.001]; // ties keep creation order
    }));
    for (const [id, v] of placeRank(ids, desired)) x.set(id, v);
  }

  const minX = Math.min(...x.values());
  const maxX = Math.max(...x.values());
  const nodes = [...rank.keys()].map((id) => ({
    id, rank: rank.get(id), x: Math.round(x.get(id) - minX + PAD), y: PAD + rank.get(id) * (CARD_H + GAP_Y),
  }));
  return {
    nodes, edges,
    width: Math.round(maxX - minX + CARD_W + PAD * 2),
    height: PAD * 2 + (depth + 1) * CARD_H + depth * GAP_Y,
  };
}

// A curved edge from the bottom of one card to the top of another.
export function edgePath(a, b) {
  const x1 = a.x + CARD_W / 2;
  const y1 = a.y + CARD_H;
  const x2 = b.x + CARD_W / 2;
  const y2 = b.y;
  const k = Math.max(28, (y2 - y1) / 2);
  return `M${x1} ${y1} C${x1} ${y1 + k}, ${x2} ${y2 - k}, ${x2} ${y2}`;
}
