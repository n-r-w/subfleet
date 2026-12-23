import type { WebSessionSummary } from '../api/types';

// Reports whether a session is still starting or running, including raw status strings.
export function isActiveStatus(status: string): boolean {
  return status === 'starting' || status === 'running';
}

export type SessionSort = 'active' | 'newest' | 'oldest';

export function sessionRows(sessions: WebSessionSummary[], sort: SessionSort = 'active') {
  const children = new Map<string, WebSessionSummary[]>();
  const roots: WebSessionSummary[] = [];
  const remaining = new Set(sessions.map((session) => session.id));
  for (const session of sessions) {
    const parent = session.parent_session_id;
    if (!parent || !remaining.has(parent)) {
      roots.push(session);
      continue;
    }
    const siblings = children.get(parent) ?? [];
    siblings.push(session);
    children.set(parent, siblings);
  }

  const direction = sort === 'oldest' ? 1 : -1;
  const active = new Set<string>();
  if (sort === 'active') {
    const byId = new Map(sessions.map((s) => [s.id, s]));
    for (const session of sessions) {
      if (!isActiveStatus(session.status)) continue;
      let branch: WebSessionSummary | undefined = session;
      while (branch && !active.has(branch.id)) {
        active.add(branch.id);
        branch = byId.get(branch.parent_session_id ?? '');
      }
    }
  }
  const compare = (a: WebSessionSummary, b: WebSessionSummary) =>
    Number(active.has(b.id)) - Number(active.has(a.id)) ||
    direction * (Date.parse(a.latest_activity_at) - Date.parse(b.latest_activity_at)) ||
    direction * (Date.parse(a.created_at) - Date.parse(b.created_at));
  roots.sort(compare);
  for (const siblings of children.values()) siblings.sort(compare);

  const rows: { session: WebSessionSummary; depth: number }[] = [];
  function append(session: WebSessionSummary, depth: number) {
    if (!remaining.delete(session.id)) return;
    rows.push({ session, depth });
    for (const child of children.get(session.id) ?? []) append(child, depth + 1);
  }
  for (const root of roots) append(root, 0);
  // Keep sessions in malformed parent cycles reachable as well.
  if (remaining.size) for (const session of sessions) append(session, 0);
  return rows;
}
