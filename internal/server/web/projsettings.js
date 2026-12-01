// Project settings: a dialog with General (name, brief, the orchestrator's
// and threads' models) and Memory (project instructions, and Claude Code's
// auto memory for the folder). General and the instructions save together
// with Save; memory files change as you act on them.
import { get, post } from './api.js';
import { EFFORTS, MODELS, effortName } from './choices.js';
import { confirmDialog } from './dialogs.js';
import { h, icon, toast } from './dom.js';
import { fadeIn } from './panelmotion.js';
import { createAutoMemory } from './projmemory.js';
import { iconPicker } from './projicons.js';

const SECTIONS = [['general', 'General', 'gear'], ['memory', 'Memory', 'memory']];
const SAVED_MS = 2400;
const ORCH_HINT = 'It plans and hands out the work, so Opus or Sonnet answers you faster while threads do most of it.';
const THREAD_HINT = 'New Claude threads start on this unless the orchestrator picks a model for one.';
const APPLY_NOTE = 'Changes reach agents that start from now on; a running orchestrator picks them up when it restarts.';
const INSTRUCTIONS_HINT = 'Like a CLAUDE.md: instructions and rules you write that the orchestrator and every new thread read and follow. Agent Desk keeps them, so your folder is not changed.';
const ICON_HINT = 'Shown beside the project in the sidebar, its header and the palette. Pick one, or type one or two letters or an emoji.';
const MODEL_FIELDS = ['orchestratorModel', 'orchestratorEffort', 'threadModel', 'threadEffort'];

// Characters as the engine counts them (code points, not UTF-16 units).
const chars = (s) => [...s].length;
const fmt = (n) => n.toLocaleString();

// A textarea with a "used / limit" counter that turns red past the limit.
function counted(area, max, onChange) {
  const count = h('span', { class: 'ps-count' });
  const sync = () => {
    const n = chars(area.value);
    count.textContent = `${fmt(n)} / ${fmt(max)}`;
    count.classList.toggle('over', n > max);
  };
  area.addEventListener('input', () => { sync(); onChange(); });
  sync();
  return { node: h('div', { class: 'ps-area' }, area, count), over: () => chars(area.value) > max };
}

function select(options, value) {
  const known = options.some(([v]) => v === value);
  const s = h('select', { class: 'ps-select' },
    options.map(([v, l]) => h('option', { value: v }, l)),
    known ? null : h('option', { value }, value)); // a value set by hand stays visible
  s.value = value;
  return s;
}

// One model row: the agent, why it matters, then model and effort pickers.
// "Use default" clears both, back to Claude Code's own default.
function modelRow(label, hint, model, effort, onChange) {
  const models = MODELS.claude.filter(([v]) => v !== 'default');
  const m = select([['', 'Default model'], ...models], model);
  const e = select([['', 'Default effort'], ...EFFORTS.claude.map((x) => [x, effortName(x)])], effort);
  const reset = h('button', { type: 'button', class: 'link ps-reset' }, 'Use default');
  const sync = () => { reset.hidden = !m.value && !e.value; onChange(); };
  reset.addEventListener('click', () => { m.value = ''; e.value = ''; sync(); });
  m.addEventListener('change', sync);
  e.addEventListener('change', sync);
  reset.hidden = !m.value && !e.value;
  return {
    node: h('div', { class: 'ps-model' },
      h('div', { class: 'ps-model-text' }, h('div', { class: 'ps-model-head' }, h('span', { class: 'ps-model-label' }, label), reset), h('p', { class: 'ps-desc' }, hint)),
      h('div', { class: 'ps-pick' }, m, e)),
    model: () => m.value,
    effort: () => e.value,
  };
}

const section = (title, desc, ...body) => h('section', { class: 'ps-section' },
  h('h3', {}, title), desc ? h('p', { class: 'ps-desc' }, desc) : null, ...body);

// The form for one project's settings; patch() is what changed since the
// last save.
function settingsForm(view, onChange) {
  const name = h('input', { class: 'ps-input', spellcheck: 'false', autocomplete: 'off', maxlength: String(view.nameMax), value: view.name });
  name.addEventListener('input', onChange);
  const brief = h('textarea', { rows: 6, spellcheck: 'true', placeholder: 'What this project is for, what done looks like, and anything every agent should know.' });
  brief.value = view.brief;
  const instructions = h('textarea', { rows: 9, spellcheck: 'true', placeholder: 'Run the tests before you report done.\nNever push to main.' });
  instructions.value = view.instructions;
  const briefBox = counted(brief, view.briefMax, onChange);
  const instrBox = counted(instructions, view.instructionsMax, onChange);
  const iconBox = iconPicker(view.icon ?? '', onChange); // an engine without icons sends none
  const orch = modelRow('Orchestrator', ORCH_HINT, view.orchestratorModel, view.orchestratorEffort, onChange);
  const threads = modelRow('Threads', THREAD_HINT, view.threadModel, view.threadEffort, onChange);
  const general = h('div', { class: 'ps-pane' },
    section('Name', 'Shown in Agent Desk. Its Rex session and agent names keep the name it started with.', name),
    section('Icon', ICON_HINT, iconBox.node),
    section('What do you want to work on?', 'The project brief. The orchestrator and every new thread get it.', briefBox.node),
    section('Models', null, h('div', { class: 'ps-models' }, orch.node, threads.node)));
  const now = () => ({
    // Trimmed, as the engine saves them, so a trailing newline is not a change.
    name: name.value.trim(), brief: brief.value.trim(), instructions: instructions.value.trim(), icon: iconBox.value(),
    orchestratorModel: orch.model(), orchestratorEffort: orch.effort(), threadModel: threads.model(), threadEffort: threads.effort(),
  });
  let base = view;
  const patch = () => {
    const cur = now();
    const out = {};
    for (const k of ['name', 'brief', 'instructions', 'icon', ...MODEL_FIELDS]) if (cur[k] !== (base[k] ?? '')) out[k] = cur[k];
    return out;
  };
  return {
    general,
    instructions: section('Project instructions', INSTRUCTIONS_HINT, instrBox.node),
    patch,
    over: () => briefBox.over() || instrBox.over() || !name.value.trim() || !iconBox.ok(),
    saved: (next) => { base = next; },
  };
}

// The dialog: a nav on the left, the section on the right, Save at the foot.
function settingsDialog(view, start) {
  const dlg = h('dialog', { class: 'dialog ps-dialog', 'aria-label': `${view.name} settings` });
  const status = h('span', { class: 'ps-status', role: 'status' });
  const save = h('button', { type: 'button', class: 'btn primary', disabled: true }, 'Save');
  const dirty = () => Object.keys(form.patch()).length > 0;
  const onChange = () => { save.disabled = !dirty() || form.over(); if (dirty()) status.textContent = ''; };
  const form = settingsForm(view, onChange);
  const memory = createAutoMemory(view.id);
  const panes = { general: form.general, memory: h('div', { class: 'ps-pane' }, form.instructions, memory.root) };
  const title = h('h2', {});
  const navName = h('span', { class: 'ps-nav-name', title: view.dir }, view.name);
  const body = h('div', { class: 'ps-body' });
  const navItems = Object.fromEntries(SECTIONS.map(([id, label, glyph]) => [id,
    h('button', { type: 'button', class: 'ps-nav-item', onclick: () => show(id) }, icon(glyph, 'icon tiny'), label)]));
  function show(id) {
    for (const [k, b] of Object.entries(navItems)) { b.classList.toggle('on', k === id); b.setAttribute('aria-current', String(k === id)); }
    title.textContent = SECTIONS.find(([k]) => k === id)[1];
    if (body.firstChild !== panes[id]) { body.replaceChildren(panes[id]); body.scrollTop = 0; fadeIn(panes[id]); }
    if (id === 'memory') memory.load();
  }
  async function leave() {
    if (dirty() && !(await confirmDialog({ title: 'Discard your changes?', body: 'The settings you changed here are not saved yet.', confirm: 'Discard', danger: true }))) return;
    dlg.close();
  }
  save.addEventListener('click', async () => {
    save.disabled = true;
    try {
      const next = await post('/api/projects/settings', { project: view.id, settings: form.patch() });
      form.saved(next);
      dlg.setAttribute('aria-label', `${next.name} settings`);
      navName.textContent = next.name;
      status.textContent = 'Saved';
      setTimeout(() => { if (!dirty()) status.textContent = ''; }, SAVED_MS);
    } catch (err) {
      toast(err.message, 'error');
    } finally {
      onChange();
    }
  });
  dlg.addEventListener('cancel', (e) => { e.preventDefault(); leave(); });
  dlg.addEventListener('close', () => dlg.remove());
  dlg.append(h('div', { class: 'ps' },
    h('nav', { class: 'ps-nav', 'aria-label': 'Settings sections' },
      h('div', { class: 'ps-nav-head' }, h('span', { class: 'ps-nav-kicker' }, 'Project settings'), navName),
      Object.values(navItems)),
    h('div', { class: 'ps-main' },
      h('header', { class: 'ps-head' }, title, h('button', { type: 'button', class: 'icon-btn', title: 'Close', 'aria-label': 'Close', onclick: leave }, icon('close'))),
      body,
      h('footer', { class: 'ps-foot' }, status, h('span', { class: 'ps-apply' }, APPLY_NOTE), save))));
  document.body.append(dlg);
  dlg.showModal();
  show(navItems[start] ? start : 'general');
  return dlg;
}

// Open a project's settings at a section ('general' or 'memory').
export async function openProjectSettings(projectId, section = 'general') {
  try {
    const view = await get('/api/projects/settings', { project: projectId });
    return settingsDialog(view, section);
  } catch (err) {
    toast(err.message, 'error');
    return null;
  }
}
