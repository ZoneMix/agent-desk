// markdown.js's contract: agent text is text, never HTML. Raw markup in any
// block (paragraphs, headings, lists, tables, quotes, link labels, code
// fences) ends up as text nodes, and only http(s) URLs become links.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { FakeElement, FakeText, installFakeDom } from './fakedom.mjs';

installFakeDom();
const { markdown } = await import('../web/markdown.js');

// What markdown.js may build: its blocks, inline marks, and the code block's
// bar with its copy button and icon.
const TAGS = new Set(['p', 'h3', 'h4', 'h5', 'h6', 'ul', 'ol', 'li', 'blockquote', 'hr', 'div', 'table', 'thead', 'tbody', 'tr', 'th', 'td',
  'pre', 'code', 'strong', 'em', 'a', 'span', 'button', 'svg', 'path']);
const ATTRS = new Set(['class', 'href', 'target', 'rel', 'type', 'title', 'viewBox', 'aria-hidden', 'd']);

const render = (text) => {
  const root = new FakeElement('div');
  root.append(markdown(text));
  return root;
};
const elements = (root) => [...root.descendants()];
const links = (root) => elements(root).filter((el) => el.tagName === 'a');
const texts = (node) => node.childNodes.flatMap((c) => (c instanceof FakeText ? [c.data] : texts(c)));

// Nothing outside the expected tags and attributes, no inline handlers, and
// every link http(s), opening outside the app without an opener.
function assertSafe(root) {
  for (const el of elements(root)) {
    assert.ok(TAGS.has(el.tagName), `unexpected <${el.tagName}>`);
    for (const k of el.attributes.keys()) {
      assert.ok(ATTRS.has(k), `unexpected attribute ${k} on <${el.tagName}>`);
      assert.ok(!/^on/i.test(k), `inline handler ${k}`);
    }
  }
  for (const a of links(root)) {
    assert.match(a.getAttribute('href'), /^https?:\/\//);
    assert.equal(a.getAttribute('target'), '_blank');
    assert.equal(a.getAttribute('rel'), 'noopener noreferrer');
  }
}

const RAW = ['<script>alert(1)</script>', '<img src=x onerror=alert(1)>', '<b>bold</b>', '<a href="javascript:alert(1)">x</a>', '<iframe src="https://example.com"></iframe>'];

test('raw HTML in a paragraph stays text, character for character', () => {
  const text = `Before ${RAW.join(' ')} after`;
  const root = render(text);
  assertSafe(root);
  assert.equal(root.childNodes.length, 1);
  assert.equal(root.childNodes[0].tagName, 'p');
  assert.equal(texts(root).join(''), text);
  // The one URL in there is an https link of its own, its quotes left as text.
  assert.deepEqual(links(root).map((a) => a.getAttribute('href')), ['https://example.com']);
});

test('raw HTML stays text in headings, lists, tables, quotes and link labels', () => {
  const doc = [
    `# Title ${RAW[0]}`,
    '',
    `- item ${RAW[1]}`,
    `  - nested ${RAW[2]}`,
    '',
    `1. first ${RAW[3]}`,
    '',
    `| head ${RAW[2]} | b |`,
    '| --- | --- |',
    `| cell ${RAW[4]} | ${RAW[0]} |`,
    '',
    `> quoted ${RAW[1]}`,
    '',
    `[label ${RAW[2]}](https://example.com/page)`,
  ].join('\n');
  const root = render(doc);
  assertSafe(root);
  const all = texts(root).join('');
  for (const raw of RAW) assert.ok(all.includes(raw), `${raw} should be in the text`);
  for (const tag of ['script', 'img', 'b', 'iframe']) assert.ok(!elements(root).some((el) => el.tagName === tag), `no <${tag}> element`);
  const a = links(root).find((l) => l.textContent.startsWith('label'));
  assert.equal(a.getAttribute('href'), 'https://example.com/page');
  assert.equal(a.textContent, `label ${RAW[2]}`);
  assert.deepEqual(elements(root).filter((el) => el.parentNode === root).map((el) => el.tagName), ['h3', 'ul', 'ol', 'div', 'blockquote', 'p']);
});

test('a code fence keeps its language and body as text', () => {
  const root = render(['```<script>', '<script>alert(1)</script>', '<b>x</b>', '```'].join('\n'));
  assertSafe(root);
  const code = elements(root).find((el) => el.tagName === 'pre').childNodes[0];
  assert.deepEqual(texts(code), ['<script>alert(1)</script>\n<b>x</b>']);
  const lang = elements(root).find((el) => el.className === 'code-bar').childNodes[0];
  assert.deepEqual(texts(lang), ['<script>']);
});

test('only http and https become links', () => {
  const refused = [
    '[a](javascript:alert(1))', '[b](JavaScript:alert(1))', '[c](data:text/html,<script>alert(1)</script>)',
    '[d](//example.com/path)', '[e](vbscript:msgbox)', '[f](file:///etc/passwd)', '[g](HTTPS://example.com)',
    'javascript:alert(1)', 'data:text/html,x', '//example.com',
  ];
  for (const text of refused) {
    const root = render(text);
    assertSafe(root);
    assert.equal(links(root).length, 0, `${text} must not link`);
    assert.equal(texts(root).join(''), text, `${text} stays as typed`);
  }
  const root = render('See [docs](https://example.com/a?b=1) and http://example.org/x. Then `https://example.net` in code.');
  assertSafe(root);
  assert.deepEqual(links(root).map((a) => [a.getAttribute('href'), a.textContent]), [
    ['https://example.com/a?b=1', 'docs'],
    ['http://example.org/x', 'http://example.org/x'], // the full stop after it is not part of it
  ]);
});

test('markup needs no HTML parsing anywhere', () => {
  // The fake document throws if anything sets innerHTML or similar; a full
  // document with every block still renders.
  const root = render('# H\n\n**b** *i* _u_ `c`\n\n- l\n\n> q\n\n---\n\n| a |\n| --- |\n| b |\n\n```js\nx\n```');
  assertSafe(root);
  assert.ok(elements(root).length > 10);
});
