import type { WebSessionSummary } from '../api/types';

export interface SessionTreeNode {
  session: WebSessionSummary;
  children: SessionTreeNode[];
  descendantCount: number;
  activeDescendants: number;
  errorDescendants: number;
  faultDescendants: number;
  hasMatchingDescendant: boolean;
}

export interface OrchestratorGroup {
  rootOrchestratorId: string;
  roots: SessionTreeNode[];
  totalCount: number;
  matchCount: number;
  activeCount: number;
  completedCount: number;
  failedCount: number;
  stoppedCount: number;
  faultCount: number;
  latestActivityAt: string;
  previewDescription: string;
}

export interface SessionAncestorPath {
  rootOrchestratorId?: string;
  ancestorSessionIds: Set<string>;
}

export function isActiveStatus(status: WebSessionSummary['status']): boolean {
  return status === 'starting' || status === 'running';
}

function isFailedSession(session: WebSessionSummary): boolean {
  return session.status === 'error' || session.outcome === 'failed';
}

function computeSubtreeStats(node: SessionTreeNode): void {
  let descendantCount = 0;
  let activeDescendants = 0;
  let errorDescendants = 0;
  let faultDescendants = 0;
  let hasMatchingDescendant = false;

  for (const child of node.children) {
    computeSubtreeStats(child);
    descendantCount += 1 + child.descendantCount;
    activeDescendants += (isActiveStatus(child.session.status) ? 1 : 0) + child.activeDescendants;
    errorDescendants += (isFailedSession(child.session) ? 1 : 0) + child.errorDescendants;
    faultDescendants += (child.session.has_write_fault ? 1 : 0) + child.faultDescendants;
    if (!child.session.context_only || child.hasMatchingDescendant) {
      hasMatchingDescendant = true;
    }
  }

  node.descendantCount = descendantCount;
  node.activeDescendants = activeDescendants;
  node.errorDescendants = errorDescendants;
  node.faultDescendants = faultDescendants;
  node.hasMatchingDescendant = hasMatchingDescendant;
}

/**
 * Groups flat session summaries by root_orchestrator_id (preserving server group order)
 * and builds cycle-safe recursive parent_session_id subtrees inside each group.
 */
export function buildSessionTrees(sessions: WebSessionSummary[]): OrchestratorGroup[] {
  const groupOrder: string[] = [];
  const sessionsByGroup = new Map<string, WebSessionSummary[]>();

  for (const session of sessions) {
    const groupKey = session.root_orchestrator_id || session.orchestrator_id || session.id;
    let bucket = sessionsByGroup.get(groupKey);
    if (!bucket) {
      bucket = [];
      sessionsByGroup.set(groupKey, bucket);
      groupOrder.push(groupKey);
    }
    bucket.push(session);
  }

  const groups: OrchestratorGroup[] = [];
  for (const groupKey of groupOrder) {
    const items = sessionsByGroup.get(groupKey) ?? [];
    const nodeById = new Map<string, SessionTreeNode>();
    for (const session of items) {
      nodeById.set(session.id, {
        session,
        children: [],
        descendantCount: 0,
        activeDescendants: 0,
        errorDescendants: 0,
        faultDescendants: 0,
        hasMatchingDescendant: false,
      });
    }

    // Detect parent cycles before wiring child pointers so every node stays reachable from a root.
    const createsCycle = (childId: string, parentId: string): boolean => {
      const seen = new Set<string>([childId]);
      let cur: string | undefined = parentId;
      while (cur) {
        if (seen.has(cur)) {
          return true;
        }
        seen.add(cur);
        cur = nodeById.get(cur)?.session.parent_session_id;
      }
      return false;
    };

    const roots: SessionTreeNode[] = [];
    for (const session of items) {
      const node = nodeById.get(session.id);
      if (!node) {
        continue;
      }
      const parentId = session.parent_session_id;
      const parentNode = parentId ? nodeById.get(parentId) : undefined;
      if (parentNode && parentId && !createsCycle(session.id, parentId)) {
        parentNode.children.push(node);
      } else {
        roots.push(node);
      }
    }

    for (const root of roots) {
      computeSubtreeStats(root);
    }

    let matchCount = 0;
    let activeCount = 0;
    let completedCount = 0;
    let failedCount = 0;
    let stoppedCount = 0;
    let faultCount = 0;
    let latestActivityAt = items[0]?.latest_activity_at ?? '';
    let latestMs = Date.parse(latestActivityAt);
    let previewDescription = '';

    for (const session of items) {
      const ts = Date.parse(session.latest_activity_at);
      if (!Number.isNaN(ts) && (Number.isNaN(latestMs) || ts > latestMs)) {
        latestMs = ts;
        latestActivityAt = session.latest_activity_at;
      }
      if (session.context_only) {
        continue;
      }
      matchCount += 1;
      if (isActiveStatus(session.status)) {
        activeCount += 1;
      } else if (isFailedSession(session)) {
        failedCount += 1;
      } else if (session.outcome === 'completed') {
        completedCount += 1;
      } else if (session.outcome === 'stopped') {
        stoppedCount += 1;
      }
      if (session.has_write_fault) {
        faultCount += 1;
      }
    }

    for (const root of roots) {
      if (root.session.description) {
        previewDescription = root.session.description;
        break;
      }
    }

    groups.push({
      rootOrchestratorId: groupKey,
      roots,
      totalCount: items.length,
      matchCount,
      activeCount,
      completedCount,
      failedCount,
      stoppedCount,
      faultCount,
      latestActivityAt,
      previewDescription,
    });
  }

  return groups;
}

function collectPathToSession(
  nodes: SessionTreeNode[],
  targetId: string,
  ancestors: string[],
): string[] | null {
  for (const node of nodes) {
    if (node.session.id === targetId) {
      return ancestors;
    }
    const found = collectPathToSession(node.children, targetId, [...ancestors, node.session.id]);
    if (found) {
      return found;
    }
  }
  return null;
}

export function findSessionAncestorPath(
  groups: OrchestratorGroup[],
  selectedSessionId?: string,
): SessionAncestorPath {
  if (!selectedSessionId) {
    return { ancestorSessionIds: new Set<string>() };
  }
  for (const group of groups) {
    const ancestors = collectPathToSession(group.roots, selectedSessionId, []);
    if (ancestors) {
      return {
        rootOrchestratorId: group.rootOrchestratorId,
        ancestorSessionIds: new Set<string>(ancestors),
      };
    }
  }
  return { ancestorSessionIds: new Set<string>() };
}
