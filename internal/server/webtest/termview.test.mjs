import assert from 'node:assert/strict';
import test from 'node:test';
import { installFakeDom } from './fakedom.mjs';

installFakeDom();
globalThis.getComputedStyle = () => ({
  getPropertyValue: () => '',
  fontSize: '12.75px',
  paddingLeft: '12px',
  paddingRight: '12px',
  paddingTop: '10px',
  paddingBottom: '10px',
});

const { bytesFor, createSurface, fitSize, rowKey } = await import('../web/termsurface.js');
const { buildGhosttyTheme } = await import('../web/termvt.js');
const { hasNativeTerminal } = await import('../web/termnative.js');

test('fitSize computes exact columns and rows with padding, margin, and clamping', () => {
  // Inner width = 826 - 24 - 2 = 800; 800 / 8 = 100 cols.
  // Inner height = 502 - 20 - 2 = 480; 480 / 16 = 30 rows.
  assert.deepEqual(fitSize(826, 502, 24, 20, 8, 16), { cols: 100, rows: 30 });
  // Very narrow panel clamps to MIN_COLS / MIN_ROWS.
  assert.deepEqual(fitSize(80, 60, 24, 20, 8, 16), { cols: 20, rows: 5 });
  // Ultrawide panel clamps to MAX_COLS / MAX_ROWS.
  assert.deepEqual(fitSize(8000, 6000, 24, 20, 8, 16), { cols: 400, rows: 200 });
  // Zero/hidden box returns null so Rex is never resized while hidden.
  assert.equal(fitSize(0, 500, 24, 20, 8, 16), null);
  assert.equal(fitSize(500, 0, 24, 20, 8, 16), null);
});

test('rowKey distinguishes text, styles, width, and cursor position', () => {
  const base = [{ t: 'hello', fg: 'rgb(255, 255, 255)' }];
  assert.equal(rowKey(base, 80, null), rowKey([{ t: 'hello', fg: 'rgb(255, 255, 255)' }], 80, null));
  assert.notEqual(rowKey(base, 80, null), rowKey(base, 100, null));
  assert.notEqual(rowKey(base, 80, null), rowKey(base, 80, 2));
  assert.notEqual(rowKey(base, 80, 2), rowKey(base, 80, 3));
  assert.notEqual(rowKey(base, 80, null), rowKey([{ t: 'hello', fg: 'rgb(255, 255, 255)', b: true }], 80, null));
});

test('bytesFor encodes control keys, arrows, shift+tab, and ignores meta shortcuts', () => {
  assert.equal(bytesFor({ key: 'c', ctrlKey: true, metaKey: false }), '\x03');
  assert.equal(bytesFor({ key: 'Tab', shiftKey: true, ctrlKey: false, metaKey: false }), '\x1b[Z');
  assert.equal(bytesFor({ key: 'ArrowUp', ctrlKey: false, metaKey: false }), '\x1b[A');
  assert.equal(bytesFor({ key: 'v', metaKey: true, ctrlKey: false }), null);
  assert.equal(bytesFor({ key: 'a', ctrlKey: false, metaKey: false }), 'a');
});

test('createSurface row-diffing preserves unchanged DOM nodes across frames', () => {
  const surface = createSurface('Rex', 'tv-rex');
  surface.scroll.clientWidth = 0; // skip layout probe in fake DOM
  surface.scroll.scrollHeight = 100;
  surface.scroll.scrollTop = 100;
  surface.scroll.clientHeight = 100;

  surface.draw({
    cols: 20,
    rows: 3,
    bg: 'rgb(10, 10, 10)',
    fg: 'rgb(240, 240, 240)',
    cursor: { row: 2, col: 4, visible: true },
    lines: [[{ t: 'line 0' }], [{ t: 'line 1' }], [{ t: 'prompt> ' }]],
  });
  assert.equal(surface.grid.children.length, 3);
  const row0 = surface.grid.children[0];
  const row1 = surface.grid.children[1];
  const row2 = surface.grid.children[2];

  // Update only line 2 (typing at prompt): rows 0 and 1 must keep exact node identity.
  surface.draw({
    cols: 20,
    rows: 3,
    bg: 'rgb(10, 10, 10)',
    fg: 'rgb(240, 240, 240)',
    cursor: { row: 2, col: 5, visible: true },
    lines: [[{ t: 'line 0' }], [{ t: 'line 1' }], [{ t: 'prompt> x' }]],
  });
  assert.equal(surface.grid.children.length, 3);
  assert.strictEqual(surface.grid.children[0], row0);
  assert.strictEqual(surface.grid.children[1], row1);
  assert.notStrictEqual(surface.grid.children[2], row2);
  assert.match(surface.grid.children[2].textContent, /^prompt> x/);

  // Shrinking line count removes trailing rows without recreating retained rows.
  surface.draw({
    cols: 20,
    rows: 2,
    cursor: { row: 0, col: 0, visible: false },
    lines: [[{ t: 'line 0' }]],
  });
  assert.equal(surface.grid.children.length, 1);
  assert.strictEqual(surface.grid.children[0], row0);

  // Notice replaces grid, and a subsequent draw clears the notice and renders cleanly.
  surface.notice('Gone.');
  assert.equal(surface.grid.children[0].className, 'tv-closed');
  surface.draw({ cols: 20, rows: 1, cursor: { visible: false }, lines: [[{ t: 'back' }]] });
  assert.equal(surface.grid.children.length, 1);
  assert.equal(surface.grid.children[0].className, 'tv-row');
});

test('buildGhosttyTheme maps Rex bg, fg, and 16-color palette cleanly', () => {
  const pal = Array.from({ length: 16 }, (_, i) => `rgb(${i}, ${i}, ${i})`);
  const theme = buildGhosttyTheme({ bg: 'rgb(12, 14, 18)', fg: 'rgb(230, 232, 236)', palette: pal });
  assert.equal(theme.background, 'rgb(12, 14, 18)');
  assert.equal(theme.foreground, 'rgb(230, 232, 236)');
  assert.equal(theme.cursor, 'rgb(230, 232, 236)');
  assert.equal(theme.black, 'rgb(0, 0, 0)');
  assert.equal(theme.brightWhite, 'rgb(15, 15, 15)');
});

test('hasNativeTerminal is false outside Mac WKWebView', () => {
  assert.equal(hasNativeTerminal(), false);
});
