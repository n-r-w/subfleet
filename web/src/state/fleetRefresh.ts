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

/** A reconnect can miss either kind of fleet signal. */
type RefreshSignal = keyof typeof REFRESH_MATRIX | 'reconnect';
/** A cache family refreshed by one or both signals. */
type FleetQueryFamily = (typeof REFRESH_MATRIX)[keyof typeof REFRESH_MATRIX][number];
/** Families whose initial reads may predate the subscription without a continuity proof. */
type CutFamily = 'tasks' | 'outcomes';
/** Every family that participates in coalescing. */
const trackedFamilies = new Set([...REFRESH_MATRIX.fleet, ...REFRESH_MATRIX.workspace]);

/** Refreshes active queries in a family without interrupting an ongoing read. */
export function invalidateQueryFamily(queryClient: QueryClient, family: FleetQueryFamily) {
  return queryClient.invalidateQueries({ queryKey: [family] }, { cancelRefetch: false });
}

/** Coalesces invalidations while keeping unrelated task snapshots fresh. */
export function createFleetRefreshCoalescer(
  client: QueryClient,
  selectedTask?: () => string | undefined,
) {
  const pendingFamilies = new Set<FleetQueryFamily>();
  const pendingTasks = new Set<string>();
  let disposed = false;
  let scheduled = false;

  function refresh(filters: QueryFilters) {
    if (client.isFetching({ ...filters, type: 'active' })) return false;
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
    if (disposed || scheduled || !workspaceVisible()) return;
    scheduled = true;
    queueMicrotask(() => {
      scheduled = false;
      if (disposed || !workspaceVisible()) return;
      for (const family of pendingFamilies) {
        if (refresh(familyFilters(family))) {
          pendingFamilies.delete(family);
          if (family === 'task') pendingTasks.clear();
        }
      }
      if (!pendingFamilies.has('task')) {
        for (const id of pendingTasks)
          if (refresh({ queryKey: ['task', id], exact: true })) pendingTasks.delete(id);
      }
    });
  }

  function requestFamily(family: FleetQueryFamily) {
    if (disposed) return;
    pendingFamilies.add(family);
    if (!workspaceVisible() || family === 'task') {
      // Even if the active read is busy, an inactive task must not be certified on revisit.
      void client.invalidateQueries({
        ...familyFilters(family),
        type: workspaceVisible() ? 'inactive' : 'all',
        refetchType: 'none',
      });
    }
    schedule();
  }

  function requestTask(id: string) {
    if (disposed) return;
    pendingTasks.add(id);
    if (!workspaceVisible())
      void client.invalidateQueries({ queryKey: ['task', id], exact: true, refetchType: 'none' });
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
    // Re-enabling the single outcomes query on reveal can itself satisfy pending work.
    if (
      event.type === 'updated' &&
      event.action.type === 'fetch' &&
      event.query.queryKey[0] === 'outcomes' &&
      workspaceVisible()
    )
      pendingFamilies.delete('outcomes');
    if (
      (pendingFamilies.size || pendingTasks.size) &&
      (event.type === 'updated' || event.type === 'removed')
    )
      schedule();
  });
  const unwatch = onWorkspaceVisibility(() => {
    if (workspaceVisible()) schedule();
    else requestFamily('outcomes');
  });

  return {
    requestFamily,
    requestTask,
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
