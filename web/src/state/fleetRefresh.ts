import type { QueryClient } from '@tanstack/react-query';

import { memoryKey } from './memoryQueries';
import { onWorkspaceVisibility, workspaceVisible } from './workspaceVisibility';

/** Query families refreshed by each cursor-free Web Workbench signal. */
const REFRESH_MATRIX = {
  fleet: [
    'tasks',
    'task',
    'outcomes',
    'stopScope',
    'worktreeCounts',
    'board',
    'workStages',
    'projectSummary',
  ],
  workspace: [
    'projects',
    'project',
    'worktrees',
    'worktreeCounts',
    'allWorktrees',
    'directories',
    'launch-options',
    'gitRefs',
    'changes',
    'gitReview',
    'settings',
    'tasks',
    'task',
    'projectSummary',
    'webTerminals',
    memoryKey[0],
    'board',
    'workStages',
  ],
} as const;

/** A signal or a reconnect, which can miss either kind of event. */
type RefreshSignal = keyof typeof REFRESH_MATRIX | 'reconnect';

/** Every family that participates in coalescing. */
const TRACKED_FAMILIES = new Set([...REFRESH_MATRIX.fleet, ...REFRESH_MATRIX.workspace]);
/** A cache family refreshed by one or both signals. */
type FleetQueryFamily = (typeof REFRESH_MATRIX)[keyof typeof REFRESH_MATRIX][number];

/** Refreshes active queries in a family without interrupting an ongoing read. */
export function invalidateQueryFamily(queryClient: QueryClient, family: FleetQueryFamily) {
  return queryClient.invalidateQueries({ queryKey: [family] }, { cancelRefetch: false });
}

/** Narrows cache keys to the coalescer's refresh matrix. */
function isTrackedFamily(key: unknown): key is FleetQueryFamily {
  return typeof key === 'string' && TRACKED_FAMILIES.has(key as FleetQueryFamily);
}

/** Coordinates invalidations without canceling ongoing requests. */
export interface FleetRefreshCoalescer {
  /** Requests one family, e.g. for a selected-task signal. */
  requestFamily: (family: FleetQueryFamily) => void;
  /** Requests the matrix, marking a family stale without a second read if it is handled separately. */
  request: (signal: RefreshSignal, invalidateOnly?: FleetQueryFamily) => void;
  /** Unsubscribes from query-cache events. */
  dispose: () => void;
}

// Coalesces fleet list refreshes per query family without cancelling active fetches
// (such as infinite pagination fetchNextPage() or initial empty-cache requests).
export function createFleetRefreshCoalescer(queryClient: QueryClient): FleetRefreshCoalescer {
  const pendingFamilies = new Set<FleetQueryFamily>();
  const scheduledFamilies = new Set<FleetQueryFamily>();
  let disposed = false;

  const isFamilyFetching = (family: FleetQueryFamily): boolean =>
    queryClient
      .getQueryCache()
      .findAll({ queryKey: [family], type: 'active' })
      .some((query) => query.state.fetchStatus === 'fetching');

  const triggerInvalidation = (family: FleetQueryFamily): void => {
    if (!workspaceVisible()) {
      pendingFamilies.add(family);
      void queryClient.invalidateQueries({ queryKey: [family], refetchType: 'none' });
      return;
    }
    pendingFamilies.delete(family);
    void invalidateQueryFamily(queryClient, family);
  };

  const scheduleTrailingFlush = (family: FleetQueryFamily): void => {
    if (disposed || scheduledFamilies.has(family)) {
      return;
    }
    scheduledFamilies.add(family);
    queueMicrotask(() => {
      scheduledFamilies.delete(family);
      if (disposed || !pendingFamilies.has(family)) {
        return;
      }
      if (isFamilyFetching(family)) {
        return;
      }
      triggerInvalidation(family);
    });
  };

  const unsubscribe = queryClient.getQueryCache().subscribe((event) => {
    if (disposed || (event.type !== 'updated' && event.type !== 'removed')) {
      return;
    }
    const family = event.query.queryKey[0];
    if (!workspaceVisible() || !isTrackedFamily(family) || !pendingFamilies.has(family)) {
      return;
    }
    if (!isFamilyFetching(family)) {
      scheduleTrailingFlush(family);
    }
  });

  const requestFamily = (family: FleetQueryFamily): void => {
    if (disposed) {
      return;
    }
    if (isFamilyFetching(family)) {
      pendingFamilies.add(family);
      return;
    }
    triggerInvalidation(family);
  };

  const request = (signal: RefreshSignal, invalidateOnly?: FleetQueryFamily): void => {
    if (disposed) return;
    const families = signal === 'reconnect' ? TRACKED_FAMILIES : REFRESH_MATRIX[signal];
    for (const family of families) {
      if (family === invalidateOnly) {
        void queryClient.invalidateQueries({ queryKey: [family], refetchType: 'none' });
      } else requestFamily(family);
    }
  };

  const unwatch = onWorkspaceVisibility(() => {
    if (!workspaceVisible()) {
      // These views also reconcile on reveal when no fleet event arrived while hidden.
      requestFamily('outcomes');
      requestFamily('changes');
      return;
    }
    for (const family of pendingFamilies) requestFamily(family);
  });

  const dispose = (): void => {
    disposed = true;
    unwatch();
    pendingFamilies.clear();
    scheduledFamilies.clear();
    unsubscribe();
  };

  return {
    requestFamily,
    request,
    dispose,
  };
}
