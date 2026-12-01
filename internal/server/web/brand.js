// Harness marks, drawn in the harness's colour. Claude's mark is the Simple
// Icons path (CC0) and Grok's comes from LobeHub's icon set (MIT); see
// NOTICE. Both marks are their owners' trademarks.
import { harnessFor } from './choices.js';
import { svgEl } from './dom.js';
import { AGY_MARK, CLAUDE_MARK, GROK_MARK } from './marks.js';

// Static path data only. fill marks are filled shapes, line marks strokes.
const MARKS = {
  claude: { kind: 'fill', d: CLAUDE_MARK },
  // Grok's mark, from LobeHub's icon set (MIT; see NOTICE). Even-odd fill.
  grok: { kind: 'fill', rule: 'evenodd', d: GROK_MARK },
  agy: { kind: 'fill', d: AGY_MARK },
};

// The mark of harness id (an agent id), aria-hidden: the label beside it
// names the harness or model.
export function harnessMark(id, cls = '') {
  const x = harnessFor(id);
  const mark = MARKS[x.logo] ?? MARKS.claude;
  const svg = svgEl('svg', { viewBox: '0 0 24 24', class: `hmark ${mark.kind} ${cls}`.trim(), 'aria-hidden': 'true', focusable: 'false' });
  svg.append(svgEl('path', mark.rule ? { d: mark.d, 'fill-rule': mark.rule } : { d: mark.d }));
  paint(svg, x.id);
  return svg;
}

// Give el the harness's colour as --hc (light and dark values; the CSS
// picks one for the theme). CSSOM properties, not a style attribute, so the
// style-src 'self' policy allows them.
export function paint(el, id) {
  const x = harnessFor(id);
  el.classList.add('hx');
  el.style.setProperty('--hc-light', x.color.light);
  el.style.setProperty('--hc-dark', x.color.dark);
  return el;
}
