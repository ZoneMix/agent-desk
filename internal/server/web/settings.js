// Display settings kept in this browser: chat width, text size, sidebar
// width, and zoom. Stored per viewer; everything works without storage.
import { doctorEnabled, setDoctor } from './fixes.js';
import { popover } from './menus.js';

const KEY = 'agentdesk.display';
const WIDTHS = { comfortable: '820px', wide: '1040px', full: '100%' };
// The longest a line of reading text gets inside that width. The wide
// column holds more than reads comfortably; full window means full width.
const MEASURES = { comfortable: 'none', wide: '88ch', full: 'none' };
const SIZES = { small: 0.92, default: 1, large: 1.1, larger: 1.22 };
const SIDEBAR_MIN = 200;
const SIDEBAR_MAX = 460;
const ZOOM_STEP = 0.1;
const ZOOM_MIN = 0.6;
const ZOOM_MAX = 1.8;

const defaults = { width: 'wide', size: 'default', sidebar: 272, zoom: 1, sidebarHidden: false, collapsed: {} };
let settings = load();

function load() {
  try {
    return { ...defaults, ...JSON.parse(localStorage.getItem(KEY) ?? '{}') };
  } catch {
    return { ...defaults }; // storage blocked: use defaults
  }
}

function save() {
  try { localStorage.setItem(KEY, JSON.stringify(settings)); } catch { /* storage blocked: settings last this visit */ }
}

export function zoom() { return settings.zoom; }

export function sidebarHidden() { return settings.sidebarHidden === true; }

export function setSidebarHidden(hidden) {
  settings = { ...settings, sidebarHidden: hidden };
  save();
}

// How the sidebar orders its rows (sidebarsort.js): 'recent' or 'name'.
export const sidebarSort = () => settings.sort ?? 'recent';

export function setSidebarSort(by) {
  settings = { ...settings, sort: by };
  save();
}

// Sidebar sections the viewer folded, by name.
export const isCollapsed = (group) => settings.collapsed?.[group] === true;

export function setCollapsed(group, on) {
  settings = { ...settings, collapsed: { ...(settings.collapsed ?? {}), [group]: on } };
  save();
}

export function apply(onZoom) {
  const root = document.documentElement.style;
  root.setProperty('--chat-width', WIDTHS[settings.width] ?? WIDTHS.wide);
  root.setProperty('--measure', MEASURES[settings.width] ?? MEASURES.wide);
  root.setProperty('--font-scale', String(SIZES[settings.size] ?? 1));
  root.setProperty('--sidebar-width', `${settings.sidebar}px`);
  onZoom?.();
}

function set(patch, onZoom) {
  settings = { ...settings, ...patch };
  save();
  apply(onZoom);
}

function changeZoom(delta, onZoom) {
  const z = delta === 0 ? 1 : Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, Math.round((settings.zoom + delta) * 10) / 10));
  set({ zoom: z }, onZoom);
}

export function openSettings(anchor, onZoom) {
  const item = (group, value, label) => ({ label, value: `${group}:${value}`, checked: settings[group] === value });
  popover(anchor, [
    item('width', 'comfortable', 'Chat width: comfortable'),
    item('width', 'wide', 'Chat width: wide'),
    item('width', 'full', 'Chat width: full window'),
    { divider: true },
    item('size', 'small', 'Text: small'),
    item('size', 'default', 'Text: default'),
    item('size', 'large', 'Text: large'),
    item('size', 'larger', 'Text: larger'),
    { divider: true },
    { label: 'Zoom in', detail: `${Math.round(settings.zoom * 100)}%`, value: 'zoom:in' },
    { label: 'Zoom out', value: 'zoom:out' },
    { label: 'Reset zoom and sidebar', value: 'reset:all' },
    // When the engine can look into errors itself (null: it can't).
    ...(doctorEnabled() === null ? [] : [{ divider: true },
      { label: 'Auto-investigate errors', detail: doctorEnabled() ? 'On' : 'Off', checked: doctorEnabled(), value: 'doctor:toggle' }]),
  ], (it) => {
    const [group, value] = it.value.split(':');
    if (group === 'doctor') setDoctor(!doctorEnabled());
    else if (group === 'reset') set({ zoom: 1, sidebar: defaults.sidebar }, onZoom);
    else if (group === 'zoom') changeZoom(value === 'in' ? ZOOM_STEP : -ZOOM_STEP, onZoom);
    else set({ [group]: value }, onZoom);
  }, { title: 'Display', above: true });
}

// Drag the sidebar's right edge to resize it.
export function enableSidebarResize(handle) {
  handle.addEventListener('mousedown', (e) => {
    e.preventDefault();
    const z = window.agentdeskZoom || 1;
    document.documentElement.classList.add('sizing'); // the sidebar follows the pointer, unanimated
    const move = (ev) => {
      const w = Math.min(SIDEBAR_MAX, Math.max(SIDEBAR_MIN, ev.clientX / z));
      document.documentElement.style.setProperty('--sidebar-width', `${w}px`);
      settings = { ...settings, sidebar: Math.round(w) };
    };
    const up = () => {
      save();
      document.documentElement.classList.remove('sizing');
      document.removeEventListener('mousemove', move);
      document.removeEventListener('mouseup', up);
    };
    document.addEventListener('mousemove', move);
    document.addEventListener('mouseup', up);
  });
}
