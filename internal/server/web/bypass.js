// Bypass permissions: when a running agent can switch, the confirmation,
// and the request that switches it (or restarts it in bypass mode).
import { post } from './api.js';
import { h, toast } from './dom.js';
import { confirmDialog } from './dialogs.js';

const BYPASS_MODE = 'bypassPermissions';

export const isBypass = (c) => c?.mode === BYPASS_MODE;

// The engine switches only an agent at its prompt with nothing waiting.
export const canSwitch = (c) => Boolean(c?.inPane) && !c.prompt && (c.state === 'idle' || c.state === 'done');

// The red tag on thread rows and graph cards.
export const bypassTag = () => h('span', { class: 'bypass-tag', title: 'Runs in bypass permissions mode' }, 'Bypass');

// onRestarted(newKey) runs when the engine restarted the agent, which gives
// it a new chat key.
export async function turnOnBypass(key, c, onRestarted) {
  const yes = await confirmDialog({
    title: 'Turn on bypass permissions?',
    body: `${c.title} will run commands and edit files without asking you, until you switch modes. If its session can't switch directly, Agent Desk restarts it in bypass mode and resumes the same conversation.`,
    confirm: 'Turn on bypass',
    danger: true,
  });
  if (!yes) return;
  try {
    const out = await post('/api/bypass', { key, confirm: 'bypass' });
    toast(out.restarted ? 'Restarted in bypass mode.' : 'Bypass is on.');
    if (out.restarted && out.key) onRestarted?.(out.key);
  } catch (err) {
    toast(err.message, 'error');
  }
}
