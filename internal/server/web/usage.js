// The context ring in the composer and the usage pop-over it opens: this
// chat's tokens and context, its share of its project, and the plan limits.
import { get } from './api.js';
import { h, icon, svgEl } from './dom.js';
import { place, track } from './menus.js';
import { createContextSection } from './contextview.js';

const REFRESH_MS = 10000;
const STALE_MS = 2 * 60 * 1000;
const RING_R = 7;
const HIGH_PCT = 80;
const NO_PLAN = 'Plan usage appears once a Claude Code session updates.';
const TONES = { working: 'working', blocked: 'needs', error: 'failed', done: 'done', idle: 'idle' };

function fmtTokens(n) {
  const v = Number(n) || 0;
  const short = (x, unit) => `${(Math.round(x * 10) / 10).toString()}${unit}`;
  if (v >= 1e9) return short(v / 1e9, 'B');
  if (v >= 1e6) return short(v / 1e6, 'M');
  if (v >= 1e3) return short(v / 1e3, 'k');
  return String(v);
}

const pct = (x) => `${Math.round((Number(x) || 0) * 100)}%`;
const clamp = (x) => Math.max(0, Math.min(100, Number(x) || 0));
const muted = (text) => h('p', { class: 'usage-muted' }, text);
const dot = (state) => h('span', { class: `status-dot tone-${TONES[state] ?? 'stopped'}` });

function bar(value) {
  const fill = h('span', { class: `usage-fill${value >= HIGH_PCT ? ' high' : ''}` });
  fill.style.width = `${clamp(value)}%`;
  return h('span', { class: 'usage-bar' }, fill);
}

function resets(epochSeconds) {
  const d = new Date(epochSeconds * 1000);
  if (Number.isNaN(d.getTime())) return '';
  return `Resets ${d.toLocaleString([], { weekday: 'short', hour: 'numeric', minute: '2-digit' })}`;
}

function updated(iso) {
  const mins = Math.floor((Date.now() - Date.parse(iso)) / 60000);
  if (mins < 60) return `Updated ${mins} min ago`;
  const hours = Math.floor(mins / 60);
  return hours < 48 ? `Updated ${hours} hour${hours === 1 ? '' : 's'} ago` : `Updated ${Math.floor(hours / 24)} days ago`;
}

// The ring, filled to the chat's context use. Grok reports no context, so
// its ring is an empty track that still opens the plan limits; a Claude
// chat whose context is unknown gets no ring.
export function usageRing(chat, onOpen) {
  const known = chat?.contextPct !== undefined && chat?.contextPct !== null;
  if (!known && chat?.agent !== 'grok') return null;
  const p = known ? clamp(chat.contextPct) : 0;
  const len = 2 * Math.PI * RING_R;
  const svg = svgEl('svg', { viewBox: '0 0 18 18', class: 'ring-svg', 'aria-hidden': 'true' });
  svg.append(svgEl('circle', { cx: 9, cy: 9, r: RING_R, class: 'ring-track' }));
  if (known) svg.append(svgEl('circle', { cx: 9, cy: 9, r: RING_R, class: `ring-fill${p >= HIGH_PCT ? ' high' : ''}`, 'stroke-dasharray': `${(len * p) / 100} ${len}`, transform: 'rotate(-90 9 9)' }));
  const label = known ? `Context ${p}% used` : 'Usage';
  return h('button', { type: 'button', class: 'ring', title: `${label}. Click for details`, 'aria-label': label, onclick: (e) => onOpen(e.currentTarget) }, svg);
}

function planSection(plan) {
  const head = h('div', { class: 'usage-head' }, h('span', {}, 'Plan usage limits'), plan?.name ? h('span', { class: 'usage-plan' }, plan.name) : null);
  if (!plan) return h('section', {}, head, muted(NO_PLAN));
  const stale = Date.now() - Date.parse(plan.asOf) > STALE_MS;
  return h('section', {}, head,
    (plan.limits ?? []).map((l) => h('div', { class: 'usage-limit' },
      h('div', { class: 'usage-line' }, h('span', { class: 'usage-label' }, l.label), h('span', { class: 'usage-reset' }, resets(l.resetsAt)), h('span', { class: 'usage-num' }, `${l.pct}%`)),
      bar(l.pct))),
    stale ? muted(updated(plan.asOf)) : null);
}

// ctx: key, chat() (the live chat), project(id) (the project from state)
export function openUsage(anchor, ctx) {
  const body = h('div', { class: 'usage-body' }, muted('Loading usage'));
  const pop = h('div', { class: 'popover usage', role: 'dialog', 'aria-label': 'Usage', tabindex: '-1' }, body);
  let timer = null;
  let projectOpen = false;
  let members = null; // [{ name, state, tokens|null }] once fetched
  let breakdown = null; // the context breakdown, made once a running Claude chat shows

  async function loadMembers(pu) {
    const p = ctx.project?.(pu.id);
    if (!p) { members = []; return; }
    const list = [{ name: 'Orchestrator', key: p.orchestrator, state: p.orchestratorState }, ...p.threads.map((t) => ({ name: t.title, key: t.key, state: t.state, agent: t.agent }))];
    members = await Promise.all(list.map(async (m) => {
      if (!m.key || m.agent === 'grok') return { ...m, tokens: null };
      try { return { ...m, tokens: (await get('/api/usage', { key: m.key })).chat.tokens }; } catch { return { ...m, tokens: null }; } // gone since: no total
    }));
  }

  function projectSection(pu) {
    const rows = members === null ? [muted('Loading')] : members.length ? members.map((m) => h('div', { class: 'usage-row' }, dot(m.state),
      h('span', { class: 'usage-title' }, m.name),
      h('span', { class: 'usage-num' }, m.tokens !== null ? fmtTokens(m.tokens) : m.agent === 'grok' ? 'not reported' : m.key ? 'unknown' : 'not running'),
      h('span', { class: 'usage-num share' }, m.tokens && pu.tokens ? pct(m.tokens / pu.tokens) : ''))) : [muted('No details for this project.')];
    const det = h('details', { class: 'usage-project', open: projectOpen },
      h('summary', {}, icon('chev', 'icon tiny chev'), h('span', {}, 'Project usage'), h('span', { class: 'usage-num' }, fmtTokens(pu.tokens))),
      rows);
    det.addEventListener('toggle', async () => {
      projectOpen = det.open;
      if (det.open && members === null) { await loadMembers(pu); load(); }
    });
    return det;
  }

  function render(data) {
    const c = data.chat;
    const live = ctx.chat?.();
    const role = live?.role === 'thread' ? 'This thread' : live?.role === 'orchestrator' ? 'Orchestrator' : 'This chat';
    const grok = c.agent === 'grok';
    const parts = [
      h('div', { class: 'usage-head' }, h('span', {}, role), data.project ? h('span', {}, 'share of project') : null),
      h('div', { class: 'usage-row' }, dot(live?.state), h('span', { class: 'usage-title' }, c.title || live?.title || 'Untitled'),
        grok ? null : h('span', { class: 'usage-num' }, fmtTokens(c.tokens)),
        data.project ? h('span', { class: 'usage-num share' }, pct(data.project.share)) : null),
    ];
    if (grok) parts.push(muted('Grok does not report its usage.'));
    else {
      if (ctx.key?.startsWith('agent:')) {
        if (breakdown) breakdown.refresh();
        else breakdown = createContextSection(ctx.key, fmtTokens);
        parts.push(breakdown.el);
      } else if (c.contextPct !== null && c.contextPct !== undefined) {
        parts.push(h('div', { class: 'usage-ctx' }, h('div', { class: 'usage-line' }, h('span', { class: 'usage-label' }, `Context ${c.contextPct}% of ${fmtTokens(c.contextSize)}`)),
          bar(c.contextPct), muted('Compacts automatically as it grows.')));
      }
      if (c.costUsd > 0) parts.push(muted(`$${c.costUsd.toFixed(2)} this session`));
    }
    parts.push(h('div', { class: 'menu-divider' }), planSection(data.plan));
    if (data.project) parts.push(h('div', { class: 'menu-divider' }), projectSection(data.project));
    body.replaceChildren(...parts);
  }

  async function load() {
    try {
      const data = await get('/api/usage', { key: ctx.key });
      if (projectOpen && data.project) await loadMembers(data.project);
      render(data);
    } catch (err) {
      body.replaceChildren(muted(err.message));
    }
  }

  track(pop, { onClose: () => clearInterval(timer) });
  place(pop, anchor, { align: 'right', above: true });
  pop.focus();
  load();
  timer = setInterval(load, REFRESH_MS);
  return pop;
}
