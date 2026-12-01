// The New project and New thread dialogs, and a confirmation dialog, built
// with h() each time they open and removed when they close.
import { get, post } from './api.js';
import { MODELS, effortName, effortsFor } from './choices.js';
import { h, toast } from './dom.js';
import { agentName, stateInfo } from './threadstate.js';

const AGENTS = ['claude', 'grok'];
const BYPASS_LABEL = 'Start in bypass permissions mode (runs without asking)';
const BYPASS_WARNING = 'It will run commands and edit files without asking you.';
let seq = 0;

function shell(title, fields, submitLabel, onSubmit, { danger = false } = {}) {
  const submit = h('button', { type: 'submit', class: `btn ${danger ? 'danger' : 'primary'}` }, submitLabel);
  const dlg = h('dialog', { class: 'dialog' });
  const form = h('form', { method: 'dialog', class: 'dialog-body' }, h('h2', {}, title), fields,
    h('div', { class: 'actions' }, h('button', { type: 'button', class: 'btn', onclick: () => dlg.close() }, 'Cancel'), submit));
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    submit.disabled = true;
    try {
      if (await onSubmit()) dlg.close();
    } catch (err) {
      toast(err.message, 'error');
    } finally {
      submit.disabled = false;
    }
  });
  dlg.addEventListener('close', () => dlg.remove());
  dlg.append(form);
  document.body.append(dlg);
  dlg.showModal();
  return dlg;
}

const field = (label, control, hint) => h('label', { class: 'field' }, h('span', {}, label), control, hint ? h('small', { class: 'hint' }, hint) : null);

// Resolves true only when the person confirms; cancel, esc or closing is false.
export function confirmDialog({ title, body, confirm, danger = false }) {
  return new Promise((resolve) => {
    let yes = false;
    const dlg = shell(title, [h('p', { class: 'dialog-text' }, body)], confirm, async () => { yes = true; return true; }, { danger });
    dlg.addEventListener('close', () => resolve(yes));
  });
}

function worktreeChoice() {
  const box = h('input', { type: 'checkbox' });
  return {
    node: h('label', { class: 'check check-neutral' }, box, h('span', {}, 'Isolate in a new git worktree')),
    extra: () => (box.checked ? { worktree: true } : {}),
  };
}

// The unchecked "start in bypass" box, with its warning shown while ticked.
// extra() is what the create request adds when it is ticked.
function bypassChoice() {
  const box = h('input', { type: 'checkbox' });
  const warn = h('p', { class: 'warn', hidden: true }, BYPASS_WARNING);
  box.addEventListener('change', () => { warn.hidden = !box.checked; });
  return {
    node: h('div', { class: 'bypass-choice' }, h('label', { class: 'check' }, box, h('span', {}, BYPASS_LABEL)), warn),
    extra: () => (box.checked ? { bypass: true, confirm: 'bypass' } : {}),
  };
}

const basename = (dir) => dir.replace(/\/+$/, '').split('/').pop() ?? '';

// onCreated(projectId) runs once the engine has made the project.
export async function newProjectDialog(onCreated) {
  const listId = `folders-${(seq += 1)}`;
  const folders = h('datalist', { id: listId });
  const name = h('input', { required: true, spellcheck: 'false', autocomplete: 'off', placeholder: 'checkout-redesign', maxlength: '80' });
  const dir = h('input', { required: true, list: listId, spellcheck: 'false', autocomplete: 'off', placeholder: '/Users/you/Projects/app' });
  let named = false;
  name.addEventListener('input', () => { named = name.value.trim() !== ''; });
  dir.addEventListener('input', () => { if (!named) name.value = basename(dir.value.trim()); });
  const dlg = shell('New project', [
    field('Folder', dir),
    folders,
    field('Name', name, 'Also names the Rex session it runs in.'),
    h('p', { class: 'note' }, 'An orchestrator starts in that folder. It plans the work and starts threads that run on this Mac.'),
  ], 'Create project', async () => {
    const out = await post('/api/projects/new', { name: name.value.trim(), dir: dir.value.trim() });
    toast('Project created. The orchestrator is starting in Rex.');
    onCreated?.(out.project);
    return true;
  });
  dir.focus();
  try {
    const out = await get('/api/folders');
    folders.replaceChildren(...(out.folders ?? []).map((f) => h('option', { value: f })));
  } catch (err) {
    toast(err.message, 'error');
  }
  return dlg;
}

function choiceSelect(options, empty) {
  const s = h('select', {}, h('option', { value: '' }, empty), options.map(([v, l]) => h('option', { value: v }, l)));
  s.value = '';
  return s;
}

function afterPicker(project) {
  const open = [...(project.threads ?? [])].sort((a, b) => (a.state === 'resolved') - (b.state === 'resolved'));
  if (!open.length) return { node: null, value: () => [] };
  const boxes = open.map((t) => {
    const box = h('input', { type: 'checkbox', value: t.id });
    const s = stateInfo(t);
    return {
      box,
      node: h('label', { class: 'after-item' }, box, h('span', { class: `status-dot tone-${s.tone}` }),
        h('span', { class: 'after-title' }, t.title), h('span', { class: 'after-state' }, s.label)),
    };
  });
  return {
    node: field('Start after (optional)', h('div', { class: 'after-list' }, boxes.map((b) => b.node)), 'It waits until every thread you tick is done.'),
    value: () => boxes.filter((b) => b.box.checked).map((b) => b.box.value),
  };
}

// onCreated(threadId) runs once the engine has made the thread.
export function newThreadDialog(project, onCreated) {
  const radio = `agent-${(seq += 1)}`;
  const title = h('input', { required: true, spellcheck: 'true', autocomplete: 'off', maxlength: '120', placeholder: 'Write the migration' });
  const task = h('textarea', { required: true, rows: 5, spellcheck: 'true', placeholder: 'What should this thread do? It runs on its own; be specific about done.' });
  const agents = AGENTS.map((a, i) => h('label', {}, h('input', { type: 'radio', name: radio, value: a, checked: i === 0 }), h('span', {}, a === 'claude' ? 'Claude Code' : agentName(a))));
  const picks = h('div', { class: 'field-row' });
  let model = null;
  let effort = null;
  // A model's own efforts (Grok 4.5 has no xhigh); a pick it lacks goes back to the default.
  const fillEfforts = (agent) => {
    const was = effort.value;
    const list = effortsFor(agent, model.value);
    effort.replaceChildren(h('option', { value: '' }, 'Default effort'), ...list.map((e) => h('option', { value: e }, effortName(e))));
    effort.value = list.includes(was) ? was : '';
  };
  const fillPicks = (agent) => {
    model = choiceSelect(MODELS[agent].filter(([v]) => v !== 'default'), 'Default model');
    effort = choiceSelect([], 'Default effort');
    fillEfforts(agent);
    model.addEventListener('change', () => fillEfforts(agent));
    picks.replaceChildren(field('Model', model), field('Effort', effort));
  };
  fillPicks('claude');
  agents.forEach((l) => l.querySelector('input').addEventListener('change', (e) => fillPicks(e.target.value)));
  const after = afterPicker(project);
  const worktree = worktreeChoice();
  const bypass = bypassChoice();
  const dlg = shell(`New thread in ${project.name}`, [
    field('Title', title),
    field('Task', task),
    h('div', { class: 'segmented', role: 'radiogroup' }, agents),
    picks,
    after.node,
    worktree.node,
    bypass.node,
  ], 'Start thread', async () => {
    const agent = dlg.querySelector(`input[name="${radio}"]:checked`)?.value ?? 'claude';
    const out = await post('/api/threads/new', {
      project: project.id, title: title.value.trim(), prompt: task.value.trim(), agent,
      model: model.value, effort: effort.value, after: after.value(), ...worktree.extra(), ...bypass.extra(),
    });
    toast(after.value().length ? 'Thread added. It starts when the threads it waits for are done.' : 'Thread added.');
    onCreated?.(out.thread);
    return true;
  });
  title.focus();
  return dlg;
}
