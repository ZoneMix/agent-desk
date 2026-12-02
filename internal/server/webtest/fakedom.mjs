// A small stand-in for the browser's document: enough for dom.js's h() and
// icon(), markdown.js and the chat's message list. Anything that tries to
// parse markup (innerHTML, outerHTML, insertAdjacentHTML) throws, so a test
// fails the moment code takes that route.

const NO_HTML = (what) => () => { throw new Error(`${what} parses HTML; build nodes instead`); };

export class FakeNode {
  constructor() {
    this.parentNode = null;
    this.childNodes = [];
  }

  // Strings become text nodes; a fragment hands over its children.
  append(...items) {
    for (const item of items) {
      const node = item instanceof FakeNode ? item : new FakeText(String(item));
      if (node instanceof FakeFragment) {
        for (const c of [...node.childNodes]) this.#adopt(c);
      } else {
        this.#adopt(node);
      }
    }
  }

  replaceChildren(...items) {
    for (const c of this.childNodes) c.parentNode = null;
    this.childNodes = [];
    this.append(...items);
  }

  removeChild(node) {
    this.childNodes = this.childNodes.filter((c) => c !== node);
    node.parentNode = null;
    return node;
  }

  remove() {
    this.parentNode?.removeChild(this);
  }

  replaceWith(next) {
    const parent = this.parentNode;
    if (!parent) return;
    const idx = parent.childNodes.indexOf(this);
    if (idx < 0) return;
    next.parentNode?.removeChild(next);
    next.parentNode = parent;
    this.parentNode = null;
    parent.childNodes[idx] = next;
  }

  get children() { return this.childNodes.filter((c) => c instanceof FakeElement); }

  get childElementCount() { return this.children.length; }

  get lastElementChild() { return this.children.at(-1) ?? null; }

  #adopt(node) {
    node.parentNode?.removeChild(node);
    node.parentNode = this;
    this.childNodes.push(node);
  }

  get textContent() { return this.childNodes.map((c) => c.textContent).join(''); }

  set textContent(text) { this.replaceChildren(String(text)); }

  // Every element below this one, depth first.
  *descendants() {
    for (const c of this.childNodes) {
      if (c instanceof FakeElement) {
        yield c;
        yield* c.descendants();
      }
    }
  }

  // Only what the code under test asks for: "tag", ".class", and ":scope > tag".
  querySelector(sel) {
    const child = /^:scope\s*>\s*([\w-]+)$/.exec(sel);
    if (child) return this.childNodes.find((c) => c instanceof FakeElement && c.tagName === child[1]) ?? null;
    for (const el of this.descendants()) if (el.matches(sel)) return el;
    return null;
  }
}

export class FakeText extends FakeNode {
  constructor(data) {
    super();
    this.data = data;
  }

  get textContent() { return this.data; }
}

export class FakeFragment extends FakeNode {}

export class FakeElement extends FakeNode {
  constructor(tag, ns = null) {
    super();
    this.tagName = tag.toLowerCase();
    this.namespaceURI = ns;
    this.attributes = new Map();
    this.listeners = new Map();
    this.style = { setProperty() {}, removeProperty() {}, getPropertyValue: () => '' };
    this.dataset = {};
    this.open = false;
  }

  get className() { return this.attributes.get('class') ?? ''; }

  set className(v) { this.attributes.set('class', String(v)); }

  get classList() {
    const names = () => this.className.split(/\s+/).filter(Boolean);
    return {
      contains: (n) => names().includes(n),
      add: (...n) => { this.className = [...new Set([...names(), ...n])].join(' '); },
      remove: (...n) => { this.className = names().filter((x) => !n.includes(x)).join(' '); },
      toggle: (n, on = !names().includes(n)) => { if (on) this.classList.add(n); else this.classList.remove(n); return on; },
    };
  }

  setAttribute(k, v) { this.attributes.set(k, String(v)); }

  getAttribute(k) { return this.attributes.get(k) ?? null; }

  addEventListener(type, fn) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(fn);
  }

  matches(sel) {
    if (sel.startsWith('.')) return this.classList.contains(sel.slice(1));
    return this.tagName === sel.toLowerCase();
  }

  set innerHTML(_) { NO_HTML('innerHTML')(); }

  set outerHTML(_) { NO_HTML('outerHTML')(); }

  insertAdjacentHTML() { NO_HTML('insertAdjacentHTML')(); }
}

export const fakeDocument = {
  createElement: (tag) => new FakeElement(tag),
  createElementNS: (ns, tag) => new FakeElement(tag, ns),
  createTextNode: (text) => new FakeText(String(text)),
  createDocumentFragment: () => new FakeFragment(),
  createRange: NO_HTML('createRange'), // createContextualFragment parses HTML
  addEventListener() {},
  getElementById: () => null,
  documentElement: new FakeElement('html'),
};

// Install the fake as the page's document. Call before importing web modules.
export function installFakeDom() {
  globalThis.document = fakeDocument;
  globalThis.Node = FakeNode;
  globalThis.Element = FakeElement;
  globalThis.window ??= globalThis;
  globalThis.matchMedia ??= () => ({ matches: true, addEventListener() {} });
  globalThis.localStorage ??= (() => {
    const store = new Map();
    return { getItem: (k) => store.get(k) ?? null, setItem: (k, v) => { store.set(k, String(v)); }, removeItem: (k) => { store.delete(k); } };
  })();
}
