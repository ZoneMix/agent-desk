// How each thread state reads in the panel, the graph, and the sidebar:
// its group in the Threads list, its chip label, and its colour tone.

const STATES = {
  blocked: { group: 'needs', label: 'Needs you', tone: 'needs' },
  needs_trust: { group: 'needs', label: 'Trust folder', tone: 'needs' },
  failed: { group: 'needs', label: 'Failed', tone: 'failed' },
  working: { group: 'working', label: 'Working', tone: 'working' },
  starting: { group: 'working', label: 'Starting', tone: 'working' },
  waiting: { group: 'waiting', label: 'Waiting', tone: 'waiting' },
  done: { group: 'done', label: 'Done', tone: 'done' },
  idle: { group: 'done', label: 'Idle', tone: 'idle' },
  stopped: { group: 'done', label: 'Stopped', tone: 'stopped' },
  resolved: { group: 'resolved', label: 'Resolved', tone: 'resolved' },
};

const UNKNOWN = { group: 'done', label: 'Unknown', tone: 'idle' };

// The Threads list, top to bottom.
export const GROUPS = [
  ['needs', 'Needs you'],
  ['working', 'Working'],
  ['waiting', 'Waiting'],
  ['done', 'Done or idle'],
  ['resolved', 'Resolved'],
];

export function stateInfo(t) {
  const s = STATES[t.state] ?? { ...UNKNOWN, label: t.state || UNKNOWN.label };
  if (t.state === 'waiting' && t.depsTotal > 0) return { ...s, label: `Waiting ${t.depsDone}/${t.depsTotal}` };
  // The engine closes a resolved thread's agent; one closed any other way shows as Closed.
  if (t.closed && t.state !== 'resolved') return { ...STATES.stopped, label: 'Closed' };
  return s;
}

export const needsYou = (t) => STATES[t.state]?.group === 'needs';
export const isBusy = (t) => t.state === 'working' || t.state === 'starting';

// The orchestrator's state, read from its chat when it has one.
export function orchestratorInfo(project, chat) {
  if (chat?.prompt || project.orchestratorState === 'blocked') return STATES.blocked;
  return STATES[project.orchestratorState] ?? { ...UNKNOWN, label: project.orchestratorState || 'Stopped', tone: 'stopped' };
}

// The project's threads, resolved ones too, counted by group.
export function counts(project) {
  const out = { needs: 0, working: 0, waiting: 0, done: 0, resolved: 0 };
  for (const t of project.threads ?? []) out[stateInfo(t).group] += 1;
  return out;
}

export const agentName = (a) => (a === 'grok' ? 'Grok' : a === 'agy' ? 'Antigravity' : 'Claude');
