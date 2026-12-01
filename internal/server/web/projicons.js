// A project's icon: a folder by default, one of the built-in icons below,
// one or two letters, or an emoji. The engine checks the same rules
// (internal/projects/icon.go) and saves it with the project's settings.
import { h, svgEl } from './dom.js';

// Static path data (24 by 24, stroked), by the name the engine stores.
const ICONS = {
  folder: ['M3 7V5h6l2 2h10v12H3z', 'M3 9h18'],
  code: ['M8 7l-5 5 5 5', 'M16 7l5 5-5 5', 'M13.5 4l-3 16'],
  terminal: ['M3 5h18v14H3z', 'M7 9l3 3-3 3', 'M12 15h5'],
  book: ['M3 5.5c3-1.3 6-1 9 1 3-2 6-2.3 9-1V19c-3-1.3-6-1-9 1-3-2-6-2.3-9-1z', 'M12 6.5V20'],
  cap: ['M2 9.5l10-5 10 5-10 5z', 'M6 11.5V16c3.6 2.6 8.4 2.6 12 0v-4.5', 'M22 9.5V15'],
  flask: ['M9 3h6', 'M10 3v6.5L4.6 18.4A1.7 1.7 0 0 0 6 21h12a1.7 1.7 0 0 0 1.4-2.6L14 9.5V3', 'M7.2 15h9.6'],
  flag: ['M5 21V3.5', 'M5 4h12.5l-2.5 4.5 2.5 4.5H5'],
  globe: ['M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18z', 'M3 12h18', 'M12 3c2.4 2.6 3.6 5.6 3.6 9s-1.2 6.4-3.6 9c-2.4-2.6-3.6-5.6-3.6-9S9.6 5.6 12 3z'],
  home: ['M3 11l9-7 9 7', 'M5 9.5V20h14V9.5', 'M10 20v-6h4v6'],
  heart: ['M12 20s-7.6-4.5-9.1-9.5C1.9 7 4.2 4.5 7 4.5c2 0 3.6 1.1 5 3 1.4-1.9 3-3 5-3 2.8 0 5.1 2.5 4.1 6-1.5 5-9.1 9.5-9.1 9.5z'],
  music: ['M9 18V5.5l11-2V16', 'M6 21a3 3 0 1 0 0-6 3 3 0 0 0 0 6z', 'M17 19a3 3 0 1 0 0-6 3 3 0 0 0 0 6z'],
  image: ['M3 5h18v14H3z', 'M3 16l5-5 4 4 3-3 6 6', 'M15.5 10a1.5 1.5 0 1 0 0-3 1.5 1.5 0 0 0 0 3z'],
  chart: ['M4 4v16h16', 'M8 16v-4', 'M12 16V8', 'M16 16v-6.5'],
  star: ['M12 3.5l2.6 5.4 5.9.8-4.3 4.1 1 5.8-5.2-2.8-5.2 2.8 1-5.8-4.3-4.1 5.9-.8z'],
  bolt: ['M13 2.5L4.5 13.5H11l-1 8 8.5-11H12z'],
  leaf: ['M20 4C11 4 5 8 5 15.5c0 1.6.3 3 .9 4.5C14.5 20 20 14 20 4z', 'M3.5 21.5C7 16 10.5 12.5 15 9.5'],
};
const LABELS = {
  folder: 'Folder', code: 'Code', terminal: 'Terminal', book: 'Book', cap: 'Classes', flask: 'Lab', flag: 'Flag', globe: 'Web',
  home: 'Home', heart: 'Heart', music: 'Music', image: 'Images', chart: 'Chart', star: 'Star', bolt: 'Bolt', leaf: 'Leaf',
};

const LETTERS = /^[\p{L}\p{N}]{1,2}$/u;
const EMOJI = /^(?:\p{Extended_Pictographic}|\p{Regional_Indicator}|[\u{1F3FB}-\u{1F3FF}‍︎️⃣#*0-9]|[\u{E0020}-\u{E007F}])+$/u;
const PICTURE = /\p{Extended_Pictographic}|\p{Regional_Indicator}|⃣/u;
const MAX_EMOJI = 8; // code points, as the engine counts them
const MAX_BYTES = 32;

const isGlyph = (v) => Object.hasOwn(ICONS, v);
const isEmoji = (v) => EMOJI.test(v) && PICTURE.test(v) && [...v].length <= MAX_EMOJI;

// Whether v can be an icon (the engine has the last word).
export function validIcon(v) {
  if (!v || isGlyph(v)) return true;
  if (new TextEncoder().encode(v).length > MAX_BYTES) return false;
  return LETTERS.test(v) || isEmoji(v);
}

function glyph(name, cls) {
  const svg = svgEl('svg', { viewBox: '0 0 24 24', class: cls, 'aria-hidden': 'true' });
  for (const d of ICONS[name] ?? ICONS.folder) svg.append(svgEl('path', { d }));
  return svg;
}

// The project's mark: a tile with its icon, letters or emoji (a folder when
// it has none, or one this page cannot show).
export function projectMark(p, cls = '') {
  const v = p?.icon ?? '';
  const tile = h('span', { class: `mark project ${cls}`.trim(), 'aria-hidden': 'true' });
  if (!v || isGlyph(v) || !validIcon(v)) {
    tile.append(glyph(isGlyph(v) ? v : 'folder', 'icon tiny'));
    return tile;
  }
  tile.classList.add(isEmoji(v) ? 'emoji' : 'letters');
  tile.append(h('span', { class: 'mark-text' }, v));
  return tile;
}

// The picker in Project settings: the built-in icons, then a box for one or
// two letters or an emoji. value() is what to save ('' is the folder).
export function iconPicker(value, onChange) {
  let current = value ?? '';
  const text = h('input', {
    class: 'ps-input ps-icon-text', maxlength: '16', spellcheck: 'false', autocomplete: 'off',
    placeholder: 'AB, or an emoji', 'aria-label': 'One or two letters, or an emoji',
  });
  text.value = isGlyph(current) ? '' : current;
  const buttons = Object.keys(ICONS).map((name) => h('button', {
    type: 'button', class: 'ps-icon', title: LABELS[name], 'aria-label': LABELS[name],
    onclick: () => pick(name === 'folder' ? '' : name),
  }, glyph(name, 'icon')));
  const sync = () => {
    const shown = current || 'folder';
    Object.keys(ICONS).forEach((name, i) => {
      buttons[i].classList.toggle('on', name === shown);
      buttons[i].setAttribute('aria-pressed', String(name === shown));
    });
    text.classList.toggle('bad', !validIcon(current));
  };
  function pick(v) {
    current = v;
    text.value = '';
    sync();
    onChange();
  }
  text.addEventListener('input', () => {
    current = text.value.trim();
    sync();
    onChange();
  });
  sync();
  return {
    node: h('div', { class: 'ps-icons' },
      h('div', { class: 'ps-icon-grid', role: 'group', 'aria-label': 'Icons' }, buttons),
      h('div', { class: 'ps-icon-own' }, h('span', {}, 'Or'), text)),
    value: () => current,
    ok: () => validIcon(current),
  };
}
