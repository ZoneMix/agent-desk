import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const WEB_DIR = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../web');
const WEB_FILES = readdirSync(WEB_DIR);
const JS_AND_HTML = WEB_FILES.filter((f) => f.endsWith('.js') || f.endsWith('.html'));
const BANNED_GLYPHS = /[\u2014\u2013\u00b7]/;

test('ui hygiene: scans real web files (anti-vacuity)', () => {
  assert.ok(JS_AND_HTML.length >= 20, `expected >= 20 web files, found ${JS_AND_HTML.length}`);
  assert.ok(WEB_FILES.includes('styles.css'), 'styles.css must exist');
});

test('ui hygiene: zero innerHTML or unsafe HTML injection in web JS', () => {
  const forbidden = /\.(?:innerHTML|outerHTML)\b|insertAdjacentHTML\s*\(/;
  const offenders = [];
  for (const file of WEB_FILES.filter((f) => f.endsWith('.js'))) {
    const lines = readFileSync(path.join(WEB_DIR, file), 'utf8').split('\n');
    lines.forEach((line, idx) => {
      if (!line.trimStart().startsWith('//') && forbidden.test(line)) {
        offenders.push(`${file}:${idx + 1}`);
      }
    });
  }
  assert.deepEqual(offenders, []);
});

test('ui hygiene: zero em-dash, en-dash, or middle-dot glyphs in user-facing UI code', () => {
  const offenders = [];
  for (const file of JS_AND_HTML) {
    const lines = readFileSync(path.join(WEB_DIR, file), 'utf8').split('\n');
    lines.forEach((line, idx) => {
      if (!line.trimStart().startsWith('//') && BANNED_GLYPHS.test(line)) {
        offenders.push(`${file}:${idx + 1}: ${line.trim()}`);
      }
    });
  }
  assert.deepEqual(offenders, []);
});

test('ui hygiene: reduced-motion block collapses durations to 1ms (not 0ms) and zeroes travel', () => {
  const css = readFileSync(path.join(WEB_DIR, 'styles.css'), 'utf8');
  const start = css.indexOf('@media (prefers-reduced-motion: reduce)');
  assert.ok(start > 0, 'styles.css must define a prefers-reduced-motion block');
  const block = css.slice(start, css.indexOf('\n\n', start));
  assert.match(block, /--motion-duration-fast:\s*1ms;/);
  assert.match(block, /--motion-duration-base:\s*1ms;/);
  assert.match(block, /--motion-duration-slow:\s*1ms;/);
  assert.match(block, /--motion-lift:\s*0px;/);
  assert.match(block, /--motion-rise:\s*0px;/);
  assert.match(block, /--motion-scale-from:\s*1;/);
  assert.doesNotMatch(block, /--dur(?:-fast|-slow)?:\s*0ms/);
});
