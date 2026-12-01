// The state a chat shows. An agent that finished its turn while helpers
// (subagents) it started still run is "waiting" on them, not done: the
// sidebar keeps it with the working chats, the header says so, and the
// finished notification waits until the helpers do too. The engine's own
// state is unchanged, so sending and the queue behave as before.
export function shownState(c) {
  if (!c) return null;
  if (!c.prompt && (c.state === 'done' || c.state === 'idle') && c.helpers > 0) return 'waiting';
  return c.state;
}

// The header's words for it.
export function waitingLabel(c) {
  const n = c?.helpers ?? 0;
  return `Waiting on ${n} helper${n === 1 ? '' : 's'}`;
}
