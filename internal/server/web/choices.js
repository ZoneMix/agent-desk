// The harnesses Agent Desk runs, and what their model, effort and
// permission-mode menus offer. No DOM here, so tests can import it.
//
// Model ids and names follow each CLI's own list: Claude Code's built-in
// model catalog (the ids its --model flag takes) and `grok models` with
// Grok's model cache (names and reasoning efforts per model). A model's own
// efforts, when given, replace the harness's.
//
// color is the harness's accent per theme, used for its mark and for the
// current choice in its menus; it is never text colour.

const CLAUDE_EFFORTS = ['low', 'medium', 'high', 'xhigh', 'max'];
const GROK_EFFORTS = ['low', 'medium', 'high', 'xhigh'];
const AGY_EFFORTS = ['low', 'medium', 'high', 'xhigh'];
const AGY_THREE = ['low', 'medium', 'high'];

export const HARNESSES = [
  {
    id: 'claude', label: 'Claude Code', short: 'Claude', logo: 'claude',
    color: { light: '#c96442', dark: '#d97757' },
    models: [
      { id: 'claude-opus-5-5', label: 'Opus 5.5' },
      { id: 'claude-sonnet-5-5', label: 'Sonnet 5.5' },
      { id: 'claude-haiku-5-5', label: 'Haiku 5.5' },
      { id: 'claude-fable-5-2', label: 'Fable 5.2' },
      { id: 'claude-mythos-5-2', label: 'Mythos 5.2' },
      { id: 'default', label: 'Default' },
    ],
    efforts: CLAUDE_EFFORTS,
    modes: [
      ['manual', 'Manual', 'Ask before each action'], ['acceptEdits', 'Accept edits', 'Edit files without asking'],
      ['plan', 'Plan', 'Read and plan only'], ['auto', 'Auto', 'Approve safe actions automatically'],
    ],
  },
  {
    id: 'grok', label: 'Grok', short: 'Grok', logo: 'grok',
    color: { light: '#1f2328', dark: '#eceef1' }, // Grok's own black and white
    models: [
      { id: 'grok-4.7', label: 'Grok 4.7' },
      { id: 'grok-4.7-build-fast', label: 'Grok 4.7 Fast' },
      { id: 'grok-4.6', label: 'Grok 4.6' },
      { id: 'grok-4.5', label: 'Grok 4.5', efforts: ['low', 'medium', 'high'] },
    ],
    efforts: GROK_EFFORTS,
    modes: [['plan', 'Plan mode', 'Turn plan mode on or off']],
  },
  {
    id: 'agy', label: 'Antigravity', short: 'Antigravity', logo: 'agy',
    color: { light: '#1a73e8', dark: '#8ab4f8' },
    models: [
      { id: 'gemini-4-neon', label: 'Gemini 4 Neon', efforts: AGY_EFFORTS },
      { id: 'gemini-4-carbon', label: 'Gemini 4 Carbon', efforts: AGY_THREE },
      { id: 'gemini-4-hydrogen', label: 'Gemini 4 Hydrogen', efforts: AGY_EFFORTS },
      { id: 'gemini-pro-orchestrator-neon', label: 'Orchestrator (Neon)', efforts: [] },
      { id: 'gemini-pro-orchestrator', label: 'Orchestrator (Carbon)', efforts: [] },
      { id: 'claude-opus-5-5', label: 'Claude Opus 5.5', efforts: AGY_THREE },
      { id: 'claude-sonnet-5-5', label: 'Claude Sonnet 5.5', efforts: AGY_THREE },
      { id: 'gemini-4-argon', label: 'Gemini 4 Argon', efforts: AGY_THREE },
      { id: 'gemini-3.8-flash', label: 'Gemini 3.8 Flash', efforts: AGY_THREE },
      { id: 'gpt-oss-120b', label: 'GPT-OSS 120B', efforts: [] },
    ],
    efforts: AGY_EFFORTS,
    modes: [
      ['manual', 'Manual', 'Ask before edits and commands'],
      ['acceptEdits', 'Accept edits', 'Auto-approve workspace file edits'],
      ['auto', 'Auto', 'Auto-approve edits and safe sandboxed commands'],
      ['plan', 'Plan', 'Research and plan before editing'],
    ],
  },
];

const byId = new Map(HARNESSES.map((x) => [x.id, x]));

// The harness for an agent id; unknown agents read as Claude Code, as the
// menus always have.
export const harnessFor = (agent) => byId.get(agent) ?? HARNESSES[0];

// The efforts a model takes: its own list, else its harness's.
export function effortsFor(agent, model) {
  const x = harnessFor(agent);
  return x.models.find((m) => m.id === model)?.efforts ?? x.efforts;
}

// The shapes older callers use: [id, label] pairs, effort lists and mode
// triples, keyed by agent.
export const MODELS = Object.fromEntries(HARNESSES.map((x) => [x.id, x.models.map((m) => [m.id, m.label])]));
export const EFFORTS = Object.fromEntries(HARNESSES.map((x) => [x.id, x.efforts]));
export const MODES = Object.fromEntries(HARNESSES.map((x) => [x.id, x.modes]));

export function modelName(id) {
  for (const x of HARNESSES) {
    const hit = x.models.find((m) => m.id === id);
    if (hit) return hit.label;
  }
  if (!id) return 'Model';
  const base = id.replace(/-(xhigh|medium|high|low|max)$/, '');
  if (base !== id) {
    for (const x of HARNESSES) {
      const hit = x.models.find((m) => m.id === base);
      if (hit) return hit.label;
    }
  }
  // A model the list lacks: claude-opus-9-1 reads as "Opus 9.1".
  const name = id.replace(/^claude-/, '').replace(/-(\d+)-(\d+)$/, ' $1.$2');
  return name[0].toUpperCase() + name.slice(1);
}

const MODE_ALIASES = { default: 'Manual', bypassPermissions: 'Bypass', dontAsk: "Don't ask" };

export function modeName(id) {
  return MODES.claude.find(([m]) => m === id)?.[1] ?? MODE_ALIASES[id] ?? (id || 'Mode');
}

export const effortName = (e) => (e ? e[0].toUpperCase() + e.slice(1) : 'Effort');
