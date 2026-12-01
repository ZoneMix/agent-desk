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

export function modelChip(c, onclick, extra = '') {
  return h('button', { type: 'button', class: `chip model-chip ${extra}`, title: `${harnessFor(c.agent).label}: model`, onclick },
    harnessMark(c.agent, 'mc-mark'),
    h('span', { class: 'mc-model' }, modelName(c.model)),
    icon('chev', 'icon tiny'));
}

// The effort chip; none for a model that takes no effort setting.
export function effortChip(c, onclick, extra = '') {
  if (!effortsFor(harnessFor(c.agent).id, c.model).length) return null;
  return h('button', { type: 'button', class: `chip effort-chip ${extra}`, title: 'Effort', onclick },
    h('span', {}, c.effort ? effortName(c.effort) : 'Effort'), icon('chev', 'icon tiny'));
}

export function modeChip(c, onclick, extra = '') {
  const bypass = isBypass(c);
  return h('button', { type: 'button', class: `chip mode-chip ${extra}${bypass ? ' danger' : ''}`, title: bypass ? 'Bypass permissions is on' : 'Permission mode', onclick },
    bypass ? icon('shield', 'icon tiny') : null, h('span', {}, modeName(c.mode)), icon('chev', 'icon tiny'));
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

// The chat's own models with shortcut digits. An agent on a model the list
// lacks still shows it, checked, on top.
function modelRows(x, c, act) {
  const known = x.models.map((m) => [m.id, m.label]);
  const list = !c.model || known.some(([v]) => v === c.model) ? known : [[c.model, modelName(c.model)], ...known];
  return list.map(([v, l], i) => ({
    label: l, checked: v === c.model, shortcut: i < 9 ? String(i + 1) : null, hx: x.id,
    pick: () => act('/api/model', { value: v }, `Model: ${l}`),
  }));
}

// act(path, body, doneMessage) sends the change to the agent.
export function openEffortMenu(anchor, c, act, { above = false } = {}) {
  const x = harnessFor(c.agent);
  const items = effortsFor(x.id, c.model).map((e, i) => ({
    label: effortName(e), checked: e === c.effort, shortcut: String(i + 1), hx: x.id,
    pick: () => act('/api/effort', { value: e }, `Effort: ${effortName(e)}`),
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
  const current = c.mode === 'default' ? 'manual' : c.mode;
  const items = (MODES[c.agent] ?? MODES.claude).map(([v, l, d], i) => ({
    label: l, desc: d, checked: v === current, shortcut: String(i + 1),
    pick: () => act('/api/mode', { value: v }, `Permission mode: ${l}`),
  }));
  return richMenu(anchor, [...items, { divider: true }, bypassRow(c, onBypass)], { above, label: 'Permission mode' });
}
