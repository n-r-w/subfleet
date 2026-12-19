import type { WebSessionSummary } from '../api/types';

export function isActiveStatus(status: WebSessionSummary['status']): boolean {
  return status === 'starting' || status === 'running';
}

// The task already scopes the list. Keep server order among siblings and place
// each delegation immediately below its parent, even if the child arrived first.
export function sessionRows(sessions: WebSessionSummary[]) {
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
