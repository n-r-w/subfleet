import type { QueryClient, QueryFilters } from '@tanstack/react-query';

import { memoryKey } from './memoryQueries';
import { onWorkspaceVisibility, workspaceVisible } from './workspaceVisibility';

/** Query families refreshed by each cursor-free Web Workbench signal. */
const REFRESH_MATRIX = {
  fleet: [
    'tasks',
    'outcomes',
    'stopScope',
    'worktreeCounts',
    'board',
    'workStages',
    'projectSummary',
    'projectGroups',
  ],
  workspace: [
    'projects',
    'project',
    'worktrees',
    'taskCheckouts',
    'worktreeCounts',
    'directories',
    'launch-options',
    'workflow-options',
    'gitRefs',
    'gitReview',
    'settings',
    'tasks',
    'task',
    'projectSummary',
    'webTerminals',
    memoryKey[0],
    'board',
    'workStages',
    'projectGroups',
    'outcomes',
  ],
  quota: ['quota'],
} as const;

/** A reconnect can miss either kind of fleet signal. */
type RefreshSignal = keyof typeof REFRESH_MATRIX | 'reconnect';
/** A cache family refreshed by one or both signals. */
type FleetQueryFamily = (typeof REFRESH_MATRIX)[keyof typeof REFRESH_MATRIX][number];
/** Families whose initial reads may predate the subscription without a continuity proof. */
type CutFamily = 'tasks' | 'outcomes' | 'projectGroups';
/** Every family that participates in coalescing. */
const trackedFamilies = new Set([
  ...REFRESH_MATRIX.fleet,
  ...REFRESH_MATRIX.workspace,
  ...REFRESH_MATRIX.quota,
]);

/** Refreshes active queries in a family without interrupting an ongoing read. */
export function invalidateQueryFamily(queryClient: QueryClient, family: FleetQueryFamily) {
  return queryClient.invalidateQueries({ queryKey: [family] }, { cancelRefetch: false });
}

/** Refreshes every query family associated with a named refresh signal without duplicating lists. */
export function invalidateRefreshSignal(
  queryClient: QueryClient,
  signal: keyof typeof REFRESH_MATRIX,
) {
  for (const family of REFRESH_MATRIX[signal]) {
    void invalidateQueryFamily(queryClient, family);
  }
}

/** Coalesces invalidations while keeping unrelated task snapshots fresh. */
export function createFleetRefreshCoalescer(
  client: QueryClient,
  selectedTask?: () => string | undefined,
  keepOutcomesActive?: () => boolean,
) {
  const pendingFamilies = new Set<FleetQueryFamily>();
  let disposed = false;
  let scheduled = false;

  /** Permits only outcomes invalidations to refetch while hidden when browser notifications are active. */
  function familyAllowedHidden(family: FleetQueryFamily) {
    return family === 'outcomes' && Boolean(keepOutcomesActive?.());
  }

  function refresh(filters: QueryFilters, cancelPausedOutcomes = false) {
    if (client.isFetching({ ...filters, type: 'active' })) return false;
    if (cancelPausedOutcomes && client.getQueryState(['outcomes'])?.fetchStatus === 'paused') {
      // Hidden TanStack retryers pause on failed reads; cancel before starting a fresh outcomes read.
      void client
        .cancelQueries({ queryKey: ['outcomes'], exact: true }, { silent: true })
        .then(() => {
          if (!disposed) void client.invalidateQueries(filters, { cancelRefetch: false });
        });
      return true;
    }
    void client.invalidateQueries(filters, { cancelRefetch: false });
    return true;
  }

  // The selected task is refreshed by its owner, while inactive entries still go stale.
  function familyFilters(family: FleetQueryFamily): QueryFilters {
    const id = family === 'task' ? selectedTask?.() : undefined;
    return id === undefined
      ? { queryKey: [family] }
      : {
          queryKey: [family],
          predicate: ({ queryKey }) => queryKey[1] !== id,
        };
  }

  function schedule() {
    if (disposed || scheduled) return;
    const visible = workspaceVisible();
    if (!visible && !(pendingFamilies.has('outcomes') && keepOutcomesActive?.())) return;
    scheduled = true;
    queueMicrotask(() => {
      scheduled = false;
      if (disposed) return;
      const nowVisible = workspaceVisible();
      for (const family of pendingFamilies) {
        if (!nowVisible && !familyAllowedHidden(family)) continue;
        if (refresh(familyFilters(family), familyAllowedHidden(family))) {
          pendingFamilies.delete(family);
        }
      }
    });
  }

  function requestFamily(family: FleetQueryFamily) {
    if (disposed) return;
    pendingFamilies.add(family);
    const hiddenBlocked = !workspaceVisible() && !familyAllowedHidden(family);
    if (hiddenBlocked || family === 'task') {
      // Even if the active read is busy, an inactive task must not be certified on revisit.
      void client.invalidateQueries({
        ...familyFilters(family),
        type: hiddenBlocked ? 'all' : 'inactive',
        refetchType: 'none',
      });
    }
    schedule();
  }

  function request(signal: RefreshSignal, invalidateOnly?: FleetQueryFamily) {
    if (disposed) return;
    for (const family of signal === 'reconnect' ? trackedFamilies : REFRESH_MATRIX[signal]) {
      if (family === invalidateOnly) {
        void client.invalidateQueries({ ...familyFilters(family), refetchType: 'none' });
      } else requestFamily(family);
    }
  }

  function reconcileUnproven(family: CutFamily) {
    // Fence the pre-subscription result, including a delayed first page that still lists deletions.
    void client.cancelQueries({ queryKey: [family], type: 'active' });
    requestFamily(family);
  }

  const unsubscribe = client.getQueryCache().subscribe((event) => {
    // Re-enabling the single outcomes query on reveal or background tracking can itself satisfy pending work.
    if (
      event.type === 'updated' &&
      event.action.type === 'fetch' &&
      event.query.queryKey[0] === 'outcomes' &&
      (workspaceVisible() || Boolean(keepOutcomesActive?.()))
    )
      pendingFamilies.delete('outcomes');
    if (pendingFamilies.size && (event.type === 'updated' || event.type === 'removed')) schedule();
  });
  const unwatch = onWorkspaceVisibility(() => {
    if (workspaceVisible()) schedule();
    else if (!keepOutcomesActive?.()) requestFamily('outcomes');
  });

  return {
    requestFamily,
    request,
    reconcileUnproven,
    dispose: () => {
      disposed = true;
      unwatch();
      unsubscribe();
    },
  };
}

/** Refresh operations owned by one Workbench stream. */
export type FleetRefreshCoalescer = ReturnType<typeof createFleetRefreshCoalescer>;
