// The element picker injected into the side browser. It runs in its own
// content world, so page scripts can neither call it nor post as it.
// While picking: hover outlines an element, a click selects it (numbered),
// a second click on a selected element deselects it, and Enter, Esc or the
// pick button finishes and sends every selection.
import WebKit

let pickerWorld = WKContentWorld.world(name: "AgentDeskPicker")
let pickerHandlerName = "agentDeskPicker"

let pickerSource = #"""
(() => {
  const post = (msg) => window.webkit.messageHandlers.agentDeskPicker.postMessage(msg);
  const ACCENT = '#d97757';
  let on = false, hover = null, current = null, frame = 0;
  let picked = []; // [{ el, box }]

  function selectorOf(el) {
    const parts = [];
    for (let n = el; n && n.nodeType === 1 && n !== document.documentElement && parts.length < 5; n = n.parentElement) {
      if (n.id) { parts.unshift('#' + CSS.escape(n.id)); break; }
      let part = n.localName + [...n.classList].slice(0, 2).map((c) => '.' + CSS.escape(c)).join('');
      const same = n.parentElement ? [...n.parentElement.children].filter((s) => s.localName === n.localName) : [];
      if (same.length > 1) part += ':nth-of-type(' + (same.indexOf(n) + 1) + ')';
      parts.unshift(part);
    }
    return parts.join(' > ');
  }

  function makeBox(fill, label) {
    const b = document.createElement('div');
    const s = b.style;
    s.position = 'fixed'; s.zIndex = '2147483647'; s.pointerEvents = 'none'; s.display = 'none';
    s.border = '2px solid ' + ACCENT; s.background = fill; s.borderRadius = '3px'; s.boxSizing = 'border-box';
    if (label) {
      const tag = document.createElement('div');
      const t = tag.style;
      t.position = 'absolute'; t.top = '-10px'; t.left = '-10px'; t.minWidth = '18px'; t.height = '18px';
      t.borderRadius = '9px'; t.background = ACCENT; t.color = '#fff'; t.font = '600 11px -apple-system, sans-serif';
      t.display = 'flex'; t.alignItems = 'center'; t.justifyContent = 'center'; t.padding = '0 4px';
      tag.textContent = label;
      b.appendChild(tag);
    }
    document.documentElement.appendChild(b);
    return b;
  }

  function place(box, el) {
    const r = el.getBoundingClientRect();
    box.style.left = r.left + 'px'; box.style.top = r.top + 'px';
    box.style.width = r.width + 'px'; box.style.height = r.height + 'px'; box.style.display = 'block';
  }

  // Keep the numbered outlines on their elements while the page scrolls.
  function follow() {
    picked.forEach((p) => place(p.box, p.el));
    if (on) frame = requestAnimationFrame(follow);
  }

  function renumber() {
    picked.forEach((p, i) => { p.box.firstChild.textContent = String(i + 1); });
    post({ count: picked.length });
  }

  function move(e) {
    if (e.target === hover) return;
    current = e.target;
    place(hover, current);
  }

  function click(e) {
    e.preventDefault();
    e.stopPropagation();
    const el = current || e.target;
    const at = picked.findIndex((p) => p.el === el);
    if (at >= 0) {
      picked[at].box.remove();
      picked.splice(at, 1);
    } else {
      picked.push({ el, box: makeBox('rgba(217,119,87,0.12)', String(picked.length + 1)) });
    }
    renumber();
    follow();
  }

  function key(e) {
    if (e.key !== 'Escape' && e.key !== 'Enter') return;
    e.preventDefault();
    finish();
  }

  function teardown() {
    on = false;
    cancelAnimationFrame(frame);
    hover?.remove(); hover = null;
    picked.forEach((p) => p.box.remove());
    document.removeEventListener('mousemove', move, true);
    document.removeEventListener('click', click, true);
    document.removeEventListener('keydown', key, true);
  }

  // Send every selection; the outlines are gone before the app takes snapshots.
  function finish() {
    if (!on) return;
    const items = picked.map((p) => {
      const r = p.el.getBoundingClientRect();
      return { selector: selectorOf(p.el), tag: p.el.localName, text: (p.el.innerText || '').trim().slice(0, 300),
        html: p.el.outerHTML.slice(0, 1500), rect: { x: r.left, y: r.top, width: r.width, height: r.height } };
    });
    teardown();
    picked = [];
    requestAnimationFrame(() => requestAnimationFrame(() => post(items.length
      ? { items, url: location.href, title: document.title }
      : { cancelled: true })));
  }

  window.__agentDeskPick = (enable) => {
    if (!enable) { finish(); return; }
    if (on) return;
    on = true;
    picked = [];
    hover = makeBox('rgba(217,119,87,0.06)', '');
    document.addEventListener('mousemove', move, true);
    document.addEventListener('click', click, true);
    document.addEventListener('keydown', key, true);
    post({ count: 0 });
  };
})();
"""#
