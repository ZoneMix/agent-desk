// The page's side of the queue: the engine keeps and sends it, and the
// page shows it from the live state, so a relaunch or a second pane can
// never start it empty or send a message twice.
import assert from 'node:assert/strict';
import { test } from 'node:test';

// Just enough DOM for the bar: elements that keep their attributes,
// listeners and children, and a list that scrolls.
class FakeNode {
  constructor(tag) { Object.assign(this, { tag, attrs: {}, listeners: {}, children: [], className: '', hidden: false, scrollTop: 0, clientHeight: 120 }); }
  setAttribute(k, v) { this.attrs[k] = v; }
  addEventListener(type, fn) { this.listeners[type] = fn; }
  append(...c) { this.children.push(...c); }
  replaceChildren(...c) { this.children = c; }
  get scrollHeight() { return this.children.length * 30; }
  get text() { return this.children.map((c) => (typeof c === 'string' ? c : c.text)).join(''); }
  all() { return this.children.filter((c) => typeof c !== 'string').flatMap((c) => [c, ...c.all()]); }
  querySelector(sel) { return this.all().find((n) => n.className.split(' ').includes(sel.slice(1))) ?? null; }
  find(title) { return this.all().find((n) => n.attrs.title?.startsWith(title)) ?? null; }
}
globalThis.Node = FakeNode;
globalThis.document = { addEventListener() {}, createElement: (t) => new FakeNode(t), createElementNS: (_, t) => new FakeNode(t) };
const { createQueue } = await import('../web/queue.js');
const { splitImages, withImages } = await import('../web/attach.js');

const item = (id, text, state = 'waiting', extra = {}) => ({ id, text, state, ...extra });

// One chat as the live state shows it; each pane() is a pane showing it.
// answers maps an engine path to what it answers (default { ok: true }).
function chat(key) {
  const env = { chat: { key, inPane: true, prompt: null, state: 'working', queue: [] }, calls: [], bubbles: [], edits: [], answers: {} };
  env.pane = () => {
    const q = createQueue({
      key: () => env.key ?? key, chat: () => env.chat,
      call: async (path, body) => { env.calls.push([path, body]); return path in env.answers ? env.answers[path] : { ok: true }; },
      interrupt: () => env.calls.push(['interrupt']),
      pending: (text, on) => env.bubbles.push([text, on]),
      beforeEdit: () => env.calls.push(['save draft']),
      edit: (text) => env.edits.push(text),
    });
    q.bar = new FakeNode('div');
    q.draw = () => { q.render(q.bar); return q.bar; };
    return q;
  };
  return env;
}

const rows = (bar) => bar.all().filter((n) => n.className.split(' ').includes('queued'));
const labels = (bar) => rows(bar).map((r) => r.children[0].text);
const list = (bar) => bar.querySelector('.queue-list');

test('a message goes to the engine, which keeps it; the page keeps no queue of its own', async () => {
  const env = chat('agent:block:add');
  const q = env.pane();
  assert.deepEqual(await q.add('first'), { ok: true });
  assert.deepEqual(env.calls, [['/api/queue/add', { key: 'agent:block:add', text: 'first' }]]);
  assert.equal(q.draw().hidden, true); // shown once the engine's state has it, not before
  env.chat.queue = [item('a', 'first')];
  assert.deepEqual(labels(q.draw()), ['first']);
  assert.equal(q.bar.hidden, false);
});

test('two panes on one chat show the same queue, from the engine', () => {
  const env = chat('agent:block:two');
  const [a, b] = [env.pane(), env.pane()];
  env.chat.queue = [item('a', 'one'), item('b', 'two\n[Image: /u/0123456789abcdef.png]')];
  assert.deepEqual(labels(a.draw()), ['one', 'two (+1 image)']);
  assert.deepEqual(labels(b.draw()), labels(a.bar));
  assert.equal(a.bar.querySelector('.queue-count').text, '2');
});

test('many messages: a count, one row each, the newest in view, and no redraw while nothing changed', () => {
  const env = chat('agent:block:many');
  const q = env.pane();
  env.chat.queue = Array.from({ length: 12 }, (_, i) => item(`m${i}`, `message ${i} `.repeat(30)));
  const bar = q.draw();
  assert.equal(bar.querySelector('.queue-count').text, '12');
  assert.equal(rows(bar).length, 12);
  assert.equal(list(bar).scrollTop, list(bar).scrollHeight); // the newest in view
  assert.equal(rows(bar).some((r) => r.className.includes('new')), false); // nothing slides in on first show
  list(bar).scrollTop = 30; // scrolled up to read
  list(bar).listeners.scroll({ currentTarget: list(bar) });
  const before = list(bar);
  q.draw();
  assert.equal(list(bar), before); // a live update with the same queue keeps the list, and its scroll
  env.chat.queue = env.chat.queue.filter((x) => x.id !== 'm11');
  q.draw();
  assert.equal(list(bar).scrollTop, 30); // a removal keeps where you were
  env.chat.queue = [...env.chat.queue, item('m12', 'the newest')];
  q.draw();
  assert.deepEqual(rows(bar).filter((r) => r.className.includes('new')).map((r) => r.children[0].text), ['the newest']);
  assert.equal(list(bar).scrollTop, list(bar).scrollHeight); // a new message comes into view
});

test('a message on its way is a dim bubble, not a row, and Up cannot take it back', () => {
  const env = chat('agent:block:going');
  const q = env.pane();
  env.chat.queue = [item('a', 'going', 'sending')];
  q.sync();
  q.sync();
  assert.deepEqual(env.bubbles, [['going', true]]); // once, however often the state arrives
  assert.equal(q.draw().hidden, true);
  assert.equal(q.pullLast(), false);
  env.chat.queue = [item('a', 'going', 'waiting', { error: 'a prompt is open' })]; // refused: back to waiting
  q.sync();
  assert.deepEqual(env.bubbles, [['going', true], ['going', false]]);
  const [row] = rows(q.draw());
  assert.match(row.children[0].attrs.title, /Not sent yet \(a prompt is open\)/);
  assert.match(row.className, /refused/);
});

test('a message picked up keeps its bubble until the transcript has it', () => {
  const env = chat('agent:block:picked');
  const q = env.pane();
  env.chat.queue = [item('a', 'sent one', 'sent')];
  q.sync();
  env.chat.queue = [];
  q.sync();
  assert.deepEqual(env.bubbles, [['sent one', true]]); // not taken off: the pane drops it once the transcript has it
});

test('a click on a message takes that one back into the box, after saving what is typed', async () => {
  const env = chat('agent:block:click');
  const q = env.pane();
  env.chat.queue = [item('a', 'first'), item('b', 'fix this one'), item('c', 'third')];
  env.answers['/api/queue/pull'] = { ok: true, text: 'fix this one' };
  await rows(q.draw())[1].children[0].listeners.click();
  assert.deepEqual(env.calls, [['save draft'], ['/api/queue/pull', { key: 'agent:block:click', id: 'b' }]]);
  assert.deepEqual(env.edits, ['fix this one']);
  env.answers['/api/queue/pull'] = null; // refused (already on its way, say): nothing lands in the box
  await rows(q.bar)[0].children[0].listeners.click();
  assert.deepEqual(env.edits, ['fix this one']);
});

test('Up takes the newest waiting message back through the engine', async () => {
  const env = chat('agent:block:up');
  const q = env.pane();
  env.chat.queue = [item('a', 'first'), item('b', 'second')];
  env.answers['/api/queue/pull'] = { ok: true, text: 'second' };
  assert.equal(q.pullLast(), true);
  await new Promise((r) => { setTimeout(r, 0); });
  assert.deepEqual(env.calls.at(-1), ['/api/queue/pull', { key: 'agent:block:up', id: 'b' }]);
  assert.deepEqual(env.edits, ['second']);
});

test('Send now moves a message to the front and interrupts a working agent', async () => {
  const env = chat('agent:block:now');
  const q = env.pane();
  env.chat.queue = [item('a', 'first'), item('b', 'urgent')];
  await rows(q.draw())[1].find('Send now').listeners.click();
  assert.deepEqual(env.calls, [['/api/queue/first', { key: 'agent:block:now', id: 'b' }], ['interrupt']]);
  env.calls = [];
  env.chat.state = 'idle';
  await rows(q.bar)[1].find('Send now').listeners.click();
  assert.deepEqual(env.calls, [['/api/queue/first', { key: 'agent:block:now', id: 'b' }]]); // a free agent needs no interrupt
});

test('Combine shows for two or more waiting messages and asks the engine to merge them', async () => {
  const env = chat('agent:block:combine');
  const q = env.pane();
  env.chat.queue = [item('a', 'going', 'sent'), item('b', 'only one waits')];
  assert.equal(q.draw().querySelector('.queue-combine'), null);
  env.chat.queue = [...env.chat.queue, item('c', 'and another')];
  await q.draw().querySelector('.queue-combine').listeners.click();
  assert.deepEqual(env.calls, [['/api/queue/combine', { key: 'agent:block:combine' }]]);
  rows(q.bar)[0].find('Remove').listeners.click();
  assert.deepEqual(env.calls.at(-1), ['/api/queue/remove', { key: 'agent:block:combine', id: 'b' }]);
});

test('the queue is full at the engine\'s limit, counting messages on their way', () => {
  const env = chat('agent:block:full');
  const q = env.pane();
  env.chat.queue = Array.from({ length: 20 }, (_, i) => item(`i${i}`, `m${i}`, i ? 'waiting' : 'sending'));
  assert.equal(q.full(), true);
  env.chat.queue = env.chat.queue.slice(1);
  assert.equal(q.full(), false);
});

test('a message taken back splits into its text and the images it carried', () => {
  const img = (n, note = '') => ({ name: `${n.repeat(16)}.png`, path: `/s/uploads/${n.repeat(16)}.png`, note });
  const sent = withImages('look at these\n', [img('a', 'the header\nsecond line'), img('b')]);
  assert.deepEqual(splitImages(sent), { text: 'look at these', images: [img('a', 'the header\nsecond line'), img('b')] });
  // A combined message: the next message's text after an image is text again.
  const combined = `${withImages('one', [img('c')])}\n\ntwo\n[Image: /elsewhere/x.png]`;
  assert.deepEqual(splitImages(combined), { text: 'one\n\ntwo\n[Image: /elsewhere/x.png]', images: [img('c')] });
});
