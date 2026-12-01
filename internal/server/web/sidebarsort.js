// How the sidebar orders its chats and projects within each section: by
// recent activity (the default) or by name. No DOM here, so tests can import
// it; it returns new lists and never sorts the live state in place.

export const SORTS = [
  { id: 'recent', label: 'Recent activity', detail: 'Newest first' },
  { id: 'name', label: 'Name', detail: 'A to Z' },
];

export const sortId = (id) => (SORTS.some((s) => s.id === id) ? id : SORTS[0].id);
export const sortLabel = (id) => SORTS.find((s) => s.id === sortId(id)).label;

const time = (iso) => {
  const t = Date.parse(iso ?? '');
  return Number.isNaN(t) ? 0 : t;
};
const byName = (a, b) => String(a ?? '').localeCompare(String(b ?? ''), undefined, { sensitivity: 'base', numeric: true });
const newest = (a, b) => time(b.lastActivity) - time(a.lastActivity);

// title(chat) is the name it shows (a rename included).
export function sortChats(chats, by, title = (c) => c.title) {
  const list = [...chats];
  if (sortId(by) === 'name') return list.sort((a, b) => byName(title(a), title(b)) || newest(a, b));
  return list.sort(newest);
}

// When anything last happened in a project: its orchestrator or a thread.
export function projectActivity(p, chats = []) {
  const orch = p.orchestrator ? chats.find((c) => c.key === p.orchestrator) : null;
  return Math.max(time(orch?.lastActivity), ...(p.threads ?? []).map((t) => time(t.lastActivity || t.createdAt)));
}

// Projects with nothing to date keep their own order, after the rest.
export function sortProjects(projects, by, chats = []) {
  const list = [...projects];
  if (sortId(by) === 'name') return list.sort((a, b) => byName(a.name, b.name));
  return list.sort((a, b) => projectActivity(b, chats) - projectActivity(a, chats));
}
