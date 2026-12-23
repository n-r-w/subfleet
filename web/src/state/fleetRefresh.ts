import type { QueryClient } from '@tanstack/react-query';

const TRACKED_FAMILIES = ['tasks', 'task', 'outcomes', 'stopScope'] as const;
type FleetQueryFamily = (typeof TRACKED_FAMILIES)[number];

function isTrackedFamily(key: unknown): key is FleetQueryFamily {
  return TRACKED_FAMILIES.some((family) => key === family);
}

export interface FleetRefreshCoalescer {
  requestFamily: (family: FleetQueryFamily) => void;
  requestAll: (skip?: FleetQueryFamily) => void;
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
    pendingFamilies.delete(family);
    void queryClient.invalidateQueries({ queryKey: [family] }, { cancelRefetch: false });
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
    if (!isTrackedFamily(family) || !pendingFamilies.has(family)) {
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

  const requestAll = (skip?: FleetQueryFamily): void => {
    for (const family of TRACKED_FAMILIES) {
      if (family !== skip) requestFamily(family);
    }
  };

  const dispose = (): void => {
    disposed = true;
    pendingFamilies.clear();
    scheduledFamilies.clear();
    unsubscribe();
  };

  return {
    requestFamily,
    requestAll,
    dispose,
  };
}
