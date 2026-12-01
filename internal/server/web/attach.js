// Images in the composer: paste, drop, or pick a file; each uploads to the
// engine and waits as a chip until the message goes. A sent message carries
// them as "[Image: path]" lines (with any note under each), which the agent
// reads from disk and a bubble shows as thumbnails. Also the Mac app's
// browser beside the window.
import { upload } from './api.js';
import { h, icon, toast } from './dom.js';
import { closeMenus, track } from './menus.js';

const TYPES = ['image/png', 'image/jpeg', 'image/gif', 'image/webp'];
const MAX_BYTES = 15 * 1024 * 1024;
// Only images the engine saved (an uploads/ path with its own name form)
// become thumbnails; any other [Image: ...] line stays text.
const TAG = /^\[Image: (.+\/uploads\/([0-9a-f]{16}\.(?:png|jpg|gif|webp)))\]$/;
const ANY_TAG = /^\[Image: .+\]$/;

const src = (name) => `/api/uploads/${name}`;
const firstLine = (s) => String(s ?? '').split('\n')[0];

const imageFiles = (files) => [...(files ?? [])].filter((f) => TYPES.includes(f.type));
const hasFiles = (dt) => [...(dt?.types ?? [])].includes('Files');

// onChange() runs whenever the chips change.
export function createAttachments(onChange) {
  let items = []; // { id, state: 'uploading' | 'ready', name, path, note }
  let seq = 0;
  const root = h('div', { class: 'attachments', hidden: true });

  function render() {
    root.hidden = !items.length;
    root.replaceChildren(...items.map(chip));
    onChange?.();
  }

  const remove = (id) => { items = items.filter((x) => x.id !== id); render(); };

  function chip(it) {
    const busy = it.state === 'uploading';
    return h('span', { class: `attach-chip${busy ? ' busy' : ''}`, title: it.note || it.path || 'Uploading' },
      // Clicking the picture or its label shows it full size before it's sent.
      h('button', {
        type: 'button', class: 'attach-open', title: busy ? 'Uploading' : 'Preview', 'aria-label': 'Preview image', disabled: busy,
        onclick: () => openImage(src(it.name), it.note ? firstLine(it.note) : ''),
      },
      busy ? h('span', { class: 'spinner' }) : h('img', { src: src(it.name), alt: '' }),
      h('span', { class: 'attach-label' }, busy ? 'Uploading' : it.note ? firstLine(it.note) : 'Image')),
      h('button', { type: 'button', class: 'ghost', title: 'Remove', 'aria-label': 'Remove image', onclick: () => remove(it.id) }, icon('close', 'icon tiny')));
  }

  async function addFile(file) {
    if (!TYPES.includes(file.type)) { toast('Attach a PNG, JPEG, GIF or WebP image.', 'error'); return; }
    if (file.size > MAX_BYTES) { toast('That image is over 15 MB.', 'error'); return; }
    const id = (seq += 1);
    items = [...items, { id, state: 'uploading' }];
    render();
    try {
      const out = await upload(file);
      items = items.map((x) => (x.id === id ? { id, state: 'ready', name: out.name, path: out.path, note: '' } : x));
    } catch (err) {
      items = items.filter((x) => x.id !== id);
      toast(err.message, 'error');
    }
    render();
  }

  // An image the Mac app already uploaded (a picked element or screenshot).
  // Its path must make a tag line that shows as this very image, so it can
  // never add lines of its own to the message.
  function addUploaded({ name, path, note }) {
    if (!name || TAG.exec(`[Image: ${path}]`)?.[2] !== name) { toast('That image could not be attached.', 'error'); return; }
    items = [...items, { id: (seq += 1), state: 'ready', name, path, note: note ?? '' }];
    render();
  }

  return {
    root, addFile, addUploaded,
    ready: () => items.filter((x) => x.state === 'ready'),
    busy: () => items.some((x) => x.state === 'uploading'),
    clear: () => { items = []; render(); },
  };
}

// Images into a pane: pasted in its box, picked with fileInput, or dropped
// anywhere on root. ready() is false while the pane shows no chat.
export function wireImages({ root, input, fileInput, attachments, ready }) {
  input.addEventListener('paste', (e) => {
    const files = imageFiles(e.clipboardData?.files);
    if (!files.length) return; // plain text pastes as usual
    e.preventDefault();
    files.forEach(attachments.addFile);
  });
  fileInput.addEventListener('change', () => {
    imageFiles(fileInput.files).forEach(attachments.addFile);
    fileInput.value = '';
  });
  root.addEventListener('dragover', (e) => {
    if (!hasFiles(e.dataTransfer) || !ready()) return;
    e.preventDefault();
    root.classList.add('dropping');
  });
  root.addEventListener('dragleave', (e) => { if (!root.contains(e.relatedTarget)) root.classList.remove('dropping'); });
  root.addEventListener('drop', (e) => {
    root.classList.remove('dropping');
    if (!hasFiles(e.dataTransfer) || !ready()) return;
    e.preventDefault();
    const files = imageFiles(e.dataTransfer.files);
    if (!files.length) { toast('Drop a PNG, JPEG, GIF or WebP image.', 'error'); return; }
    files.forEach(attachments.addFile);
  });
}

// The text, a blank line, then each image's tag line with its note below.
export function withImages(text, images) {
  const tags = images.map((it) => [`[Image: ${it.path}]`, it.note].filter(Boolean).join('\n'));
  return [text.trim() ? text.trimEnd() : '', tags.join('\n')].filter(Boolean).join('\n\n');
}

// withImages undone, for a queued message taken back to edit: the text, and
// each saved image its tag lines name, with the note lines right under it
// (a blank line ends a note). Any other [Image: ...] line stays text.
export function splitImages(message) {
  const body = [];
  const images = [];
  let open = null; // the image whose note lines come next
  for (const line of String(message ?? '').split('\n')) {
    const m = TAG.exec(line.trim());
    if (m) {
      open = { name: m[2], path: m[1], note: [] };
      images.push(open);
    } else if (open && line.trim()) {
      open.note.push(line);
    } else {
      open = null;
      body.push(line);
    }
  }
  return {
    text: body.join('\n').replace(/\n{3,}/g, '\n\n').replace(/^\n+/, '').trimEnd(), // where images stood, one blank line
    images: images.map(({ note, ...img }) => ({ ...img, note: note.join('\n') })),
  };
}

// A queued message in one line: its text, then how many images ride along.
export function queueLabel(text) {
  const lines = String(text).split('\n');
  const n = lines.filter((l) => ANY_TAG.test(l.trim())).length;
  if (!n) return text;
  const rest = lines.filter((l) => !ANY_TAG.test(l.trim())).join(' ').trim();
  return `${rest}${rest ? ' ' : ''}(+${n} image${n === 1 ? '' : 's'})`;
}

// An image full size over everything; a click anywhere closes it.
export function openImage(url, caption) {
  track(h('div', { class: 'lightbox', role: 'dialog', 'aria-label': 'Image', title: 'Click to close', onclick: () => closeMenus() },
    h('img', { src: url, alt: caption || 'Image' }), caption ? h('span', { class: 'lightbox-path' }, caption) : null));
}

// A bubble's contents: text as text, saved images as thumbnails.
export function bubbleParts(text) {
  const out = [];
  let lines = [];
  const flush = () => {
    const t = lines.join('\n').replace(/^\n+|\n+$/g, '');
    if (t) out.push(t);
    lines = [];
  };
  for (const line of String(text ?? '').split('\n')) {
    const m = TAG.exec(line.trim());
    if (!m) { lines.push(line); continue; }
    flush();
    out.push(h('button', { type: 'button', class: 'bubble-img', title: 'Open the image', onclick: () => openImage(src(m[2]), m[1]) },
      h('img', { src: src(m[2]), alt: 'Attached image', loading: 'lazy' })));
  }
  flush();
  return out;
}

// The Mac app's browser beside the window (absent everywhere else).
const bridge = () => window.webkit?.messageHandlers?.agentdeskBrowser ?? null;
export const hasBrowser = () => Boolean(bridge());

export function browser(action, extra = {}) {
  try {
    bridge()?.postMessage({ action, ...extra });
  } catch (err) {
    toast(err.message, 'error');
  }
}

// Panes on the page, so an image the Mac app took for a chat reaches that
// chat's message box wherever it is open (main view, thread panel, graph
// panel), or waits for that chat to open.
const panes = new Set();
const waiting = new Map(); // chat key -> images for a chat not open yet

export const registerPane = (pane) => { panes.add(pane); };
export const unregisterPane = (pane) => { panes.delete(pane); };

export function takeImages(key) {
  const list = waiting.get(key) ?? [];
  waiting.delete(key);
  return list;
}

// window.agentDeskAttach, which the Mac app calls with { key, name, path,
// note } or { error }. activePane() is the fallback when no key comes.
export function installAttach(activePane) {
  window.agentDeskAttach = (image) => {
    if (!image || image.error) { toast(image?.error ?? 'The image could not be attached.', 'error'); return; }
    if (image.key) {
      const open = [...panes].filter((p) => p.key() === image.key);
      const shown = open.find((p) => p.root.isConnected) ?? open[0];
      if (shown) { shown.attach(image); return; }
      waiting.set(image.key, [...(waiting.get(image.key) ?? []), image]);
      toast('Attached. It shows in that chat\'s message box when you open it.');
      return;
    }
    const pane = activePane();
    if (!pane?.key()) { toast('Open a chat first, then attach the image.', 'error'); return; }
    pane.attach(image);
  };
}
