import { queryOptions } from '@tanstack/react-query';
import { fetchMemoryStatus } from '../api/client';
import type { WebMemoryStatusResponse } from '../api/types';

/** Prefix for all queries invalidated by changes to history or memory configuration. */
export const memoryKey = ['memory'] as const;

/** The detail query refreshes only while there is observable background work. */
export function memoryStatusOptions(projectKey?: string) {
  return queryOptions({
    queryKey: [...memoryKey, 'status', projectKey],
    queryFn: ({ signal }) => fetchMemoryStatus({ project_key: projectKey }, signal),
    refetchInterval: ({ state }) => memoryPollingInterval(state.data),
  });
}

/** Active progress is sampled without polling idle or blocked embedding queues. */
function memoryPollingInterval(status?: WebMemoryStatusResponse) {
  if (!status?.enabled) return false;
  const { project, index, embeddings } = status;
  return project?.indexing_queued ||
    index?.rebuilding ||
    ((index?.embeddings_pending ?? 0) > 0 && embeddings?.status !== 'unavailable')
    ? 2000
    : false;
}
