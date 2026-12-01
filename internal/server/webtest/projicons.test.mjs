// Project icons: the same rules as the engine's CheckIcon, and the tile the
// sidebar, header and palette draw.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { installFakeDom } from './fakedom.mjs';

installFakeDom();
const { projectMark, validIcon } = await import('../web/projicons.js');

test('built-in names, one or two letters, or an emoji', () => {
  for (const v of ['', 'folder', 'flag', 'leaf', 'A', 'CN', '7', 'é9', '日本', '🚀', '❤️', '👍🏽', '👩‍💻', '🇳🇿', '1️⃣']) {
    assert.ok(validIcon(v), `${v} should be allowed`);
  }
  for (const v of ['ABC', 'a b', '<b>', 'flag2', 'Folder', '🚀x', 'x🚀', '‍', '️', '🚀'.repeat(9), 'ééé']) {
    assert.ok(!validIcon(v), `${v} should be refused`);
  }
});

test('the tile shows a glyph, letters or an emoji, and a folder otherwise', () => {
  const glyph = projectMark({ icon: 'leaf' });
  assert.equal(glyph.childNodes[0].tagName, 'svg');
  const letters = projectMark({ icon: 'CN' });
  assert.ok(letters.classList.contains('letters'));
  assert.equal(letters.textContent, 'CN');
  assert.ok(projectMark({ icon: '🚀' }).classList.contains('emoji'));
  for (const icon of [undefined, '', '<img src=x>']) {
    const tile = projectMark({ icon });
    assert.equal(tile.childNodes[0].tagName, 'svg', `${icon} falls back to the folder`);
    assert.equal(tile.textContent, '');
  }
});
