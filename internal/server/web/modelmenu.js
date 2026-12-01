// The chips beside the message box and their menus: the model (the harness
// mark and model name; the menu lists the chat's harness with its models,
// then each other harness under its own header), the effort, and the
// permission mode, all in the same style.
import { harnessMark } from './brand.js';
import { canSwitch, isBypass } from './bypass.js';
import { HARNESSES, MODES, effortName, effortsFor, harnessFor, modeName, modelName } from './choices.js';
import { h, icon } from './dom.js';
import { richMenu } from './richmenu.js';

const EFFORT_NOTE = 'Higher effort means more thorough responses, but takes longer and uses your limits faster.';
const MODE_MAP = { default: 'manual', 'accept-edits': 'acceptEdits', accept_edits: 'acceptEdits' };
const normMode = (v) => MODE_MAP[v] ?? v ?? '';
const modePayload = (v) => (v === 'default' ? 'manual' : v === 'accept-edits' ? 'acceptEdits' : v);

function configOpt(c, category) {
  if (!Array.isArray(c?.configOptions)) return null;
  return c.configOptions.find((o) => o && (o.category === category || o.id === category)) ?? null;
}

function flatOptions(opt) {
  return (opt?.options ?? []).flatMap((o) => (o?.options?.length ? o.options : o?.value ? [o] : []));
}

const effortOpt = (c) => configOpt(c, 'thought_level') ?? configOpt(c, 'reasoning_effort') ?? configOpt(c, 'effort');

function effortOptions(c) {
  const opt = effortOpt(c);
  if (opt) return flatOptions(opt).map((o) => ({ value: o.value, label: o.name || effortName(o.value), desc: o.description || '' }));
  if (Array.isArray(c?.configOptions)) return [];
  return effortsFor(harnessFor(c.agent).id, c.model).map((e) => ({ value: e, label: effortName(e), desc: '' }));
}

export function modelChip(c, onclick, extra = '') {
  const opt = configOpt(c, 'model');
  const cur = c.model || opt?.currentValue || '';
  const hit = flatOptions(opt).find((o) => o.value === cur);
  return h('button', { type: 'button', class: `chip model-chip ${extra}`, title: `${harnessFor(c.agent).label}: model`, onclick },
    harnessMark(c.agent, 'mc-mark'),
    h('span', { class: 'mc-model' }, hit?.name ?? modelName(cur)),
    icon('chev', 'icon tiny'));
}

// The effort chip; none for a model or ACP session that takes no effort setting.
export function effortChip(c, onclick, extra = '') {
  const opts = effortOptions(c);
  if (!opts.length) return null;
  const opt = effortOpt(c);
  const cur = c.effort || opt?.currentValue || '';
  const hit = opts.find((o) => o.value === cur);
  return h('button', { type: 'button', class: `chip effort-chip ${extra}`, title: 'Effort', onclick },
    h('span', {}, hit?.label ?? (cur ? effortName(cur) : 'Effort')), icon('chev', 'icon tiny'));
}

export function modeChip(c, onclick, extra = '') {
  const bypass = isBypass(c);
  const opt = configOpt(c, 'mode');
  const cur = c.mode || opt?.currentValue || '';
  const hit = flatOptions(opt).find((o) => normMode(o.value) === normMode(cur));
  return h('button', { type: 'button', class: `chip mode-chip ${extra}${bypass ? ' danger' : ''}`, title: bypass ? 'Bypass permissions is on' : 'Permission mode', onclick },
    bypass ? icon('shield', 'icon tiny') : null, h('span', {}, hit?.name ?? modeName(normMode(cur))), icon('chev', 'icon tiny'));
}

// The last row of the mode menu: switch a running agent to bypass.
function bypassRow(c, onBypass) {
  if (isBypass(c)) return { label: 'Bypass permissions', desc: 'On. Pick another mode to leave it', checked: true, danger: true, disabled: true };
  const ready = canSwitch(c);
  return {
    label: 'Bypass permissions…', danger: true, disabled: !ready || !onBypass,
    desc: ready ? 'Runs commands and edits without asking' : 'Available when it is at its prompt',
    pick: () => onBypass?.(),
  };
}

const groupHead = (x) => ({ header: x.label, mark: harnessMark(x.id), hx: x.id });

// The chat's own models with shortcut digits. Uses live ACP configOptions when
// present; an agent on a model the list lacks still shows it, checked, on top.
function modelRows(x, c, act) {
  const opt = configOpt(c, 'model');
  const live = flatOptions(opt);
  const cur = c.model || opt?.currentValue || '';
  const known = live.length
    ? live.map((o) => [o.value, o.name || modelName(o.value), o.description || ''])
    : x.models.map((m) => [m.id, m.label, '']);
  const list = !cur || known.some(([v]) => v === cur) ? known : [[cur, modelName(cur), ''], ...known];
  return list.map(([v, l, d], i) => ({
    label: l, desc: d || undefined, checked: v === cur, shortcut: i < 9 ? String(i + 1) : null, hx: x.id,
    pick: () => act('/api/model', { value: v }, `Model: ${l}`),
  }));
}

// act(path, body, doneMessage) sends the change to the agent.
export function openEffortMenu(anchor, c, act, { above = false } = {}) {
  const x = harnessFor(c.agent);
  const opt = effortOpt(c);
  const cur = c.effort || opt?.currentValue || '';
  const items = effortOptions(c).map((o, i) => ({
    label: o.label, desc: o.desc || undefined, checked: o.value === cur, shortcut: i < 9 ? String(i + 1) : null, hx: x.id,
    pick: () => act('/api/effort', { value: o.value }, `Effort: ${o.label}`),
  }));
  return richMenu(anchor, [{ note: EFFORT_NOTE }, ...items], { above, label: 'Effort', hx: x.id });
}

// Another harness cannot take over this chat yet, so its group offers only
// what works today: a new chat of its own in this folder, on its default
// model.
function newChatRows(x, c, act) {
  if (!c.cwd) return [];
  return [{ divider: true }, groupHead(x), {
    label: `New ${x.short} chat`, desc: 'In this folder, on its default model', hx: x.id,
    pick: () => act('/api/new', { dir: c.cwd, agent: x.id }, `Starting ${x.label}`),
  }];
}

// act(path, body, doneMessage) sends the change to the agent.
export function openModelMenu(anchor, c, act, { above = false } = {}) {
  const own = harnessFor(c.agent);
  const others = HARNESSES.filter((x) => x.id !== own.id);
  const items = [groupHead(own), ...modelRows(own, c, act), ...others.flatMap((x) => newChatRows(x, c, act))];
  return richMenu(anchor, items, { above, label: 'Model', hx: own.id });
}

// onBypass() starts the bypass confirmation; without it the row is disabled.
export function openModeMenu(anchor, c, act, { above = false, onBypass } = {}) {
  const opt = configOpt(c, 'mode');
  const live = flatOptions(opt);
  const current = normMode(c.mode || opt?.currentValue);
  const rows = live.length
    ? live.map((o) => [o.value, o.name || modeName(normMode(o.value)), o.description || ''])
    : (MODES[c.agent] ?? MODES.claude);
  const items = rows.map(([v, l, d], i) => ({
    label: l, desc: d || undefined, checked: normMode(v) === current, shortcut: i < 9 ? String(i + 1) : null,
    pick: () => act('/api/mode', { value: modePayload(v) }, `Permission mode: ${l}`),
  }));
  const tail = c?.transport === 'acp' ? [] : [{ divider: true }, bypassRow(c, onBypass)];
  return richMenu(anchor, [...items, ...tail], { above, label: 'Permission mode' });
}
