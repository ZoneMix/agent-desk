// The person's requests in a chat, shaped for the Requests view: messages
// newest first, each with its parts (a message sent as a list) in the order
// they were asked. No page access here, so webtest/ checks it directly.

export const STATUS = { open: 'Open', doing: 'In progress', done: 'Done', dropped: 'Dropped' };
export const STATUS_ORDER = ['open', 'doing', 'done', 'dropped'];
export const unfinished = (it) => it.status === 'open' || it.status === 'doing';

// items: as the engine sends them, newest first. Returns [{ item, parts }].
// A part whose message is not in the list (it was carried over without it)
// stands on its own.
export function tree(items) {
  const list = items ?? [];
  const ids = new Set(list.map((it) => it.id));
  const parts = new Map();
  for (const it of list) {
    if (it.parent && ids.has(it.parent)) parts.set(it.parent, [...(parts.get(it.parent) ?? []), it]);
  }
  return list
    .filter((it) => !(it.parent && ids.has(it.parent)))
    .map((item) => ({ item, parts: [...(parts.get(item.id) ?? [])].sort((a, b) => a.id - b.id) }));
}

// Requests from after tracking began, and the earlier ones kept on record.
export function sections(items) {
  const list = items ?? [];
  return { current: tree(list.filter((it) => !it.earlier)), earlier: tree(list.filter((it) => it.earlier)) };
}

// The entries a filter shows: 'open' keeps messages with anything left to
// do (and only their unfinished parts); 'all' keeps everything.
export function visible(entries, filter) {
  if (filter === 'all') return entries;
  return entries
    .filter((e) => (e.parts.length ? e.parts.some(unfinished) : unfinished(e.item)))
    .map((e) => ({ item: e.item, parts: e.parts.filter(unfinished) }));
}

// "n of m done" and the share for the bar, from the engine's counts.
export function progress(counts) {
  const total = counts?.total ?? 0;
  const done = counts?.done ?? 0;
  return { done, total, share: total ? Math.min(1, done / total) : 0, label: total ? `${done} of ${total} done` : 'No requests yet' };
}

// What the header chip says, or null when there is nothing to show.
export function chipText(counts) {
  if (!counts?.total) return null;
  const left = counts.total - counts.done;
  return {
    text: `${counts.done}/${counts.total}`,
    title: left ? `${left} request${left === 1 ? '' : 's'} still open, ${counts.done} of ${counts.total} done. Show them` : `All ${counts.total} requests done. Show them`,
    allDone: left === 0,
  };
}

// The menu for a request's status chip: the statuses the person can pick.
export function statusChoices(it) {
  return STATUS_ORDER.map((s) => ({ label: s === 'dropped' ? 'Drop' : STATUS[s], value: s, checked: it.status === s, danger: s === 'dropped' }));
}

// A signature of what the view shows, so a refresh that changed nothing
// leaves the page (and a text selection in it) alone.
export const signature = (data) => JSON.stringify([data?.counts, data?.gateOn, data?.gateAllOn, data?.error,
  (data?.items ?? []).map((it) => [it.id, it.status, it.text, it.note, it.updated])]);
