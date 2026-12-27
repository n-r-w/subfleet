import { queryOptions } from '@tanstack/react-query';
import { fetchMemoryStatus } from '../api/client';
import type { WebMemoryStatusResponse } from '../api/types';

/** Prefix for all queries invalidated by changes to history or memory configuration. */
export const memoryKey = ['memory'] as const;

/** The detail query refreshes rapidly during active work and gently while open and idle. */
export function memoryStatusOptions(projectKey?: string) {
  return queryOptions({
    queryKey: [...memoryKey, 'status', projectKey],
    queryFn: ({ signal }) => fetchMemoryStatus({ project_key: projectKey }, signal),
    refetchInterval: ({ state }) => memoryPollingInterval(state.data),
  });
}

/** Refresh cadence for mounted status panels during active background work and idle observation. */
const activeMemoryPollMs = 2000;
const idleMemoryPollMs = 4000;

/** Active work polls rapidly; idle open panels refresh gently so newly settled turns appear live. */
function memoryPollingInterval(status?: WebMemoryStatusResponse) {
  if (!status?.enabled) return false;
  const { project, index, embeddings } = status;
  return project?.indexing_queued ||
    index?.rebuilding ||
    ((index?.embeddings_pending ?? 0) > 0 && embeddings?.status !== 'unavailable')
    ? activeMemoryPollMs
    : idleMemoryPollMs;
}
