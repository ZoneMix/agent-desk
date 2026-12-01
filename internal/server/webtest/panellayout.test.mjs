// The side panel's views: which a chat has, several stacked or side by
// side, one shown alone, swaps, closing one, the dividers, the saved
// layouts from before, and the slot the Mac app is sent.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  addView, addable, clampRatio, dragSizes, isSplit, isTerminal, kindOf, migrate, nextTerminal, normalize, overlaps, pickKind, remember,
  removeView, resolve, shellIdOf, shown, shows, showsKind, singleLayout, slotMessage, soloView, splitLayout, terminalNumber,
  viewsFor, withoutView,
} from '../web/panellayout.js';

const claude = { key: 'agent:a', kind: 'agent', agent: 'claude' };
const grok = { key: 'agent:b', kind: 'agent', agent: 'grok' };
const agyAcp = { key: 'acp:d', kind: 'agent', agent: 'agy', transport: 'acp' };
const grokAcp = { key: 'acp:e', kind: 'agent', agent: 'grok', transport: 'acp' };
const desktop = { key: 'desktop:c', kind: 'desktop' };
const ALL = ['rex', 'terminal', 'diff', 'browser', 'helpers', 'tasks', 'requests'];
const close = (a, b) => a.length === b.length && a.every((x, i) => Math.abs(x - b[i]) < 1e-9);

test('views: rex and terminal for non-ACP agents, diff and requests for all agents, browser in the Mac app, helpers and tasks for Claude', () => {
  assert.deepEqual(viewsFor(claude, true), ALL);
  assert.deepEqual(viewsFor(claude, false), ['rex', 'terminal', 'diff', 'helpers', 'tasks', 'requests']);
  assert.deepEqual(viewsFor(grok, true), ['rex', 'terminal', 'diff', 'browser', 'requests']);
  assert.deepEqual(viewsFor(grok, false), ['rex', 'terminal', 'diff', 'requests']);
  assert.deepEqual(viewsFor(agyAcp, true), ['diff', 'browser', 'requests']);
  assert.deepEqual(viewsFor(agyAcp, false), ['diff', 'requests']);
  assert.deepEqual(viewsFor(grokAcp, true), ['diff', 'browser', 'requests']);
  assert.deepEqual(viewsFor(grokAcp, false), ['diff', 'requests']);
  assert.deepEqual(viewsFor(desktop, true), ['browser']);
  assert.deepEqual(viewsFor(desktop, false), []);
  assert.deepEqual(viewsFor(null, true), []);
});

test('terminal ids: the first has no shell id, the rest are numbered, rex is not a terminal', () => {
  assert.equal(kindOf('rex'), 'rex');
  assert.equal(isTerminal('rex'), false);
  assert.equal(kindOf('terminal-3'), 'terminal');
  assert.equal(isTerminal('terminal-3'), true);
  assert.equal(kindOf('browser'), 'browser');
  assert.equal(shellIdOf('terminal'), '');
  assert.equal(shellIdOf('terminal-2'), '2');
  assert.equal(terminalNumber('terminal-4'), 4);
  assert.equal(nextTerminal({ views: ['rex', 'terminal', 'browser'] }), 'terminal-2');
  assert.equal(nextTerminal({ views: ['terminal', 'terminal-2', 'terminal-3', 'terminal-4'] }), null);
});

test('a saved layout is checked against the views the chat has now', () => {
  const have = viewsFor(claude, false);
  assert.deepEqual(resolve(undefined, have), { dir: 'rows', views: ['rex'], sizes: [1], solo: null });
  // The browser is gone outside the Mac app; the others keep their shares between them.
  const r = resolve({ dir: 'cols', views: ['browser', 'terminal', 'helpers'], sizes: [0.5, 0.25, 0.25], solo: 'browser' }, have);
  assert.deepEqual([r.dir, r.views, r.solo], ['cols', ['terminal', 'helpers'], null]);
  assert.ok(close(r.sizes, [0.5, 0.5]));
  // Rex is kept for non-ACP agent chats and dropped for desktop and ACP chats.
  assert.deepEqual(resolve({ views: ['rex', 'helpers'], sizes: [0.6, 0.4] }, have).views, ['rex', 'helpers']);
  assert.deepEqual(resolve({ views: ['rex', 'browser'], sizes: [0.5, 0.5] }, viewsFor(desktop, true)).views, ['browser']);
  // ACP chats omit rex and terminal and default to diff.
  assert.deepEqual(resolve(undefined, viewsFor(agyAcp, true)), { dir: 'rows', views: ['diff'], sizes: [1], solo: null });
  assert.deepEqual(resolve({ views: ['rex', 'terminal', 'diff'], sizes: [0.4, 0.3, 0.3] }, viewsFor(agyAcp, false)).views, ['diff']);
  assert.deepEqual(splitLayout(resolve(undefined, viewsFor(agyAcp, false)), viewsFor(agyAcp, false)).views, ['diff', 'requests']);
  // Repeats, unknown ids and too many views drop out; bad sizes become equal shares.
  const odd = resolve({ views: ['helpers', 'helpers', 'nope', 'terminal', 'terminal-2', 'terminal-3', 'tasks'], sizes: [1, 'x'] }, have);
  assert.deepEqual(odd.views, ['helpers', 'terminal', 'terminal-2', 'terminal-3']);
  assert.ok(close(odd.sizes, [0.25, 0.25, 0.25, 0.25]));
  assert.deepEqual(resolve({ views: ['browser'] }, viewsFor(desktop, true)).views, ['browser']);
  assert.deepEqual(resolve({ views: ['terminal'] }, []).views, []);
});

test('several views: added at the end with an equal share, at most four', () => {
  const have = ALL;
  let l = resolve(undefined, have);
  assert.deepEqual(l.views, ['rex']);
  l = addView(l, 'terminal', have);
  assert.deepEqual(l.views, ['rex', 'terminal']);
  assert.ok(close(l.sizes, [0.5, 0.5]));
  l = addView(l, 'terminal', have);
  assert.deepEqual(l.views, ['rex', 'terminal', 'terminal-2']);
  assert.ok(close(l.sizes, [1 / 3, 1 / 3, 1 / 3]));
  assert.deepEqual(addable(l, have), ['terminal', 'diff', 'browser', 'helpers', 'tasks', 'requests']); // one rex per chat
  l = addView(l, 'browser', have);
  assert.deepEqual(l.views, ['rex', 'terminal', 'terminal-2', 'browser']);
  assert.deepEqual(addable(l, have), []);
  assert.equal(addView(l, 'helpers', have).views.length, 4);
  assert.equal(isSplit(l), true);
});

test('splitting puts the browser above the terminal, or the next view below', () => {
  const oneRex = resolve(undefined, ALL);
  assert.deepEqual(splitLayout(oneRex, ALL).views, ['rex', 'terminal']);
  const oneTerm = resolve({ views: ['terminal'] }, ALL);
  assert.deepEqual(splitLayout(oneTerm, ALL).views, ['browser', 'terminal']);
  assert.deepEqual(splitLayout(resolve({ views: ['helpers'] }, ALL), ALL).views, ['helpers', 'rex']);
  assert.deepEqual(splitLayout(oneTerm, viewsFor(claude, false)).views, ['terminal', 'rex']);
  assert.deepEqual(splitLayout(resolve(undefined, ['browser']), ['browser']).views, ['browser']); // nothing to add
});

test('one view alone: the others are remembered and come back on a split', () => {
  const l = { dir: 'cols', views: ['rex', 'browser', 'terminal'], sizes: [0.5, 0.3, 0.2], solo: null };
  const alone = soloView(l, 'terminal');
  assert.deepEqual(shown(alone), ['terminal']);
  assert.equal(shows(alone, 'rex'), false);
  assert.equal(isSplit(alone), false);
  assert.deepEqual(splitLayout(alone, ALL), { ...l, solo: null });
  // Showing one view keeps the first.
  assert.deepEqual(shown(singleLayout(l)), ['rex']);
  assert.equal(soloView({ ...l, views: ['browser'], sizes: [1] }, 'browser').solo, null);
});

test('picking a kind: swaps with a view showing it, a new terminal, or a remembered one', () => {
  const l = { dir: 'rows', views: ['browser', 'terminal'], sizes: [0.6, 0.4], solo: null };
  assert.deepEqual(pickKind(l, 'terminal', 'browser').views, ['terminal', 'browser']);
  assert.deepEqual(pickKind(l, 'terminal', 'helpers').views, ['browser', 'helpers']);
  assert.deepEqual(pickKind(l, 'terminal', 'rex').views, ['browser', 'rex']);
  assert.deepEqual(pickKind({ dir: 'rows', views: ['rex', 'terminal'], sizes: [0.5, 0.5], solo: null }, 'terminal', 'rex').views, ['terminal', 'rex']);
  // Split, Terminal on another view is another terminal.
  assert.deepEqual(pickKind(l, 'browser', 'terminal').views, ['terminal-2', 'terminal']);
  // Alone, it brings back the remembered one, which shows in its place.
  const alone = soloView(l, 'browser');
  const back = pickKind(alone, 'browser', 'terminal');
  assert.deepEqual([back.views, back.solo], [['terminal', 'browser'], 'terminal']);
  assert.deepEqual(pickKind(alone, 'browser', 'tasks').solo, 'tasks');
  assert.equal(pickKind(l, 'helpers', 'tasks'), l); // no such view
});

test('closing a view: the others share its room, and one left shows alone', () => {
  const l = { dir: 'cols', views: ['browser', 'terminal', 'terminal-2'], sizes: [0.5, 0.25, 0.25], solo: null };
  const two = removeView(l, 'terminal');
  assert.deepEqual(two.views, ['browser', 'terminal-2']);
  assert.ok(close(two.sizes, [2 / 3, 1 / 3]));
  assert.equal(removeView({ ...l, views: ['rex'], sizes: [1] }, 'rex'), null);
  assert.equal(removeView(soloView(two, 'browser'), 'terminal-2').solo, null);
});

test('a closed view gives way to the others, or to Helpers', () => {
  const split = { dir: 'rows', views: ['browser', 'terminal'], sizes: [0.5, 0.5], solo: null };
  assert.deepEqual(withoutView(split, 'terminal', ALL).views, ['browser']);
  const alone = { dir: 'rows', views: ['terminal'], sizes: [1], solo: null };
  assert.deepEqual(withoutView(alone, 'terminal', ALL).views, ['helpers']);
  assert.deepEqual(withoutView(alone, 'terminal', ['rex', 'terminal', 'browser']).views, ['rex']);
  assert.deepEqual(withoutView(alone, 'terminal', ['terminal', 'browser']).views, ['browser']);
  assert.equal(withoutView(alone, 'terminal', ['terminal']), null);
  assert.deepEqual(withoutView({ dir: 'rows', views: ['rex'], sizes: [1], solo: null }, 'rex', ALL).views, ['helpers']);
  // Shown alone with others remembered: they come back.
  const solo = soloView({ dir: 'rows', views: ['terminal', 'browser', 'tasks'], sizes: [0.4, 0.3, 0.3], solo: null }, 'terminal');
  const after = withoutView(solo, 'terminal', ALL);
  assert.deepEqual([after.views, after.solo], [['browser', 'tasks'], null]);
  const other = { dir: 'rows', views: ['helpers'], sizes: [1], solo: null };
  assert.equal(withoutView(other, 'terminal', ALL), other);
});

test('dividers move the line between two views and keep both usable', () => {
  assert.ok(close(dragSizes([0.5, 0.5], 0, 0.3), [0.3, 0.7]));
  assert.ok(close(dragSizes([0.5, 0.5], 0, 0.01), [0.1, 0.9]));
  assert.ok(close(dragSizes([0.3, 0.3, 0.4], 1, 0.4), [0.3, 0.1, 0.6]));
  assert.ok(close(dragSizes([0.3, 0.3, 0.4], 1, 0.99), [0.3, 0.6, 0.1]));
  assert.deepEqual(dragSizes([1], 0, 0.5), [1]);
  assert.deepEqual(dragSizes([0.5, 0.5], 0, NaN), [0.5, 0.5]);
  assert.ok(close(normalize([2, 2], 2), [0.5, 0.5]));
  assert.ok(close(normalize([1], 3), [1 / 3, 1 / 3, 1 / 3]));
});

test('saved layouts from before several views carry over, open where the panel was', () => {
  const old = {
    open: true, width: 500, ratio: 0.7,
    layouts: { 'agent:a': { top: 'browser', bottom: 'terminal', split: true }, 'agent:b': { top: 'terminal', bottom: 'helpers', split: false }, 'agent:c': { top: 'helpers', bottom: null, split: false } },
    tabs: { 'agent:d': 'browser' },
  };
  const m = migrate(old);
  assert.equal(m.v, 2);
  assert.equal(m.width, 500);
  assert.deepEqual(m.layouts['agent:a'].views, ['browser', 'terminal']);
  assert.ok(close(m.layouts['agent:a'].sizes, [0.7, 0.3]));
  assert.equal(m.layouts['agent:a'].solo, null);
  assert.equal(m.layouts['agent:a'].open, true);
  // Not split, with a bottom remembered: the top alone, the bottom back on a split.
  assert.deepEqual([m.layouts['agent:b'].views, m.layouts['agent:b'].solo], [['terminal', 'helpers'], 'terminal']);
  assert.deepEqual(m.layouts['agent:c'].views, ['helpers']);
  assert.deepEqual(m.layouts['agent:d'].views, ['browser']);
  assert.equal(migrate({ ...old, open: false }).layouts['agent:a'].open, false);
  // Today's shape is kept as it is; nothing saved is nothing.
  assert.deepEqual(migrate(m), m);
  assert.deepEqual(migrate(null), { v: 2, width: undefined, layouts: {} });
  assert.deepEqual(resolve(m.layouts['agent:a'], ALL).views, ['browser', 'terminal']);
  assert.deepEqual(resolve(m.layouts['agent:b'], ALL).solo, 'terminal');
});

test('the old split ratio is clamped when it carries over', () => {
  assert.equal(clampRatio(0.5), 0.5);
  assert.equal(clampRatio(0.01), 0.2);
  assert.equal(clampRatio(5), 0.8);
  assert.equal(clampRatio(NaN), 0.5);
  assert.equal(clampRatio('x'), 0.5);
});

test('showsKind sees rex and any terminal', () => {
  assert.equal(showsKind({ views: ['rex'], solo: null }, 'rex'), true);
  assert.equal(showsKind({ views: ['rex', 'browser'], solo: 'browser' }, 'rex'), false);
  assert.equal(showsKind({ views: ['terminal-2'], solo: null }, 'terminal'), true);
  assert.equal(showsKind({ views: ['terminal-2', 'browser'], solo: 'browser' }, 'terminal'), false);
});

test('remember keeps the most recent chats, newest last', () => {
  let m = {};
  for (const k of ['a', 'b', 'c']) m = remember(m, k, k.toUpperCase(), 3);
  m = remember(m, 'a', 'A2', 3);
  assert.deepEqual(Object.keys(m), ['b', 'c', 'a']);
  m = remember(m, 'd', 'D', 3);
  assert.deepEqual(m, { c: 'C', a: 'A2', d: 'D' });
});

test('overlaps: shared area only, and empty boxes never cover', () => {
  const slot = { left: 100, top: 100, right: 300, bottom: 400 };
  assert.equal(overlaps({ left: 250, top: 380, right: 500, bottom: 600 }, slot), true);
  assert.equal(overlaps({ left: 300, top: 100, right: 400, bottom: 400 }, slot), false); // touching edge
  assert.equal(overlaps({ left: 0, top: 0, right: 0, bottom: 0 }, slot), false);
  assert.equal(overlaps(null, slot), false);
});

test('the slot message carries a finite rectangle, or hides the browser', () => {
  const rect = { left: 900.123, top: 92, width: 420, height: 600 };
  assert.deepEqual(slotMessage('agent:a', rect, 40), { key: 'agent:a', x: 900.12, y: 92, width: 420, height: 600, bar: 40 });
  assert.deepEqual(slotMessage('agent:a', rect, 9999).bar, 600); // never taller than the slot
  assert.deepEqual(slotMessage('agent:a', rect, NaN).bar, 0);
  assert.deepEqual(slotMessage('', rect, 40), { key: '' });
  assert.deepEqual(slotMessage('agent:a', null, 40), { key: '' });
  assert.deepEqual(slotMessage('agent:a', { ...rect, width: 0 }, 40), { key: '' });
  assert.deepEqual(slotMessage('agent:a', { ...rect, left: Infinity }, 40), { key: '' });
});
