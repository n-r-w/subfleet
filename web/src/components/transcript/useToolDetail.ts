import { useQuery } from '@tanstack/react-query';
import { fetchSessionEntryDetail, fetchTaskActivityDetail } from '../../api/client';
import type { Activity, TranscriptEntry } from '../../api/types';
import {
  sessionEntryDetailKey,
  type ToolDetailVersion,
  taskActivityDetailKey,
  useSessionToolDetailFiles,
  useTaskToolDetailFiles,
} from '../../state/sourceFiles';
import { isSuccessfulBackgroundTool } from './backgroundTool';

// A projection key is authoritative until settlement, correction, or grant epoch changes.
// Fetch failures stay local to the disclosure and use its explicit retry action.
function detailQueryPolicy(taskId: string) {
  return { staleTime: Infinity, retry: false, retryOnMount: false, meta: { taskId } } as const;
}

// A managed disclosure reads one logical tool from the currently loaded endpoint cursor.
export function useTaskToolDetail(taskId: string, row: Activity, version: ToolDetailVersion) {
  const queryKey = taskActivityDetailKey(taskId, row, version);
  const query = useQuery({
    ...detailQueryPolicy(taskId),
    queryKey,
    queryFn: ({ signal }) => fetchTaskActivityDetail(taskId, row.cursor, signal),
  });
  const { data } = query;
  const { source, links } = useTaskToolDetailFiles(taskId, row, queryKey, data);
  const showEmptyResult = isSuccessfulBackgroundTool(
    data?.tool_background,
    data && (data.completed_at || data.kind === 'tool_result') && !data.tool_failed
      ? 'succeeded'
      : undefined,
  );
  return {
    isPending: query.isPending,
    isFetching: query.isFetching,
    error: query.error,
    refetch: query.refetch,
    resetKey: JSON.stringify(queryKey),
    payload: data && {
      source,
      links,
      args: data.tool_args,
      subject: data.tool_subject,
      nested: data.nested_tools,
      result: data.text,
      error: data.error,
      failed: data.tool_failed,
      showEmptyResult,
    },
  };
}

// A session disclosure reads one exact tool slot and retains task ownership after page GC.
export function useSessionToolDetail(
  taskId: string,
  sessionId: string,
  entry: TranscriptEntry,
  version: ToolDetailVersion,
) {
  const queryKey = sessionEntryDetailKey(sessionId, entry, version);
  const query = useQuery({
    ...detailQueryPolicy(taskId),
    queryKey,
    queryFn: ({ signal }) =>
      fetchSessionEntryDetail(sessionId, entry.index, entry.slot ?? 0, signal),
  });
  const { data } = query;
  const { source, args } = useSessionToolDetailFiles(sessionId, queryKey, data);
  return {
    isPending: query.isPending,
    isFetching: query.isFetching,
    error: query.error,
    refetch: query.refetch,
    resetKey: JSON.stringify(queryKey),
    payload: data && {
      source,
      args,
      subject: data.subject,
      nested: data.nested_tools,
      result: data.result,
      detail: data.detail,
      failed: data.tool_state === 'failed',
      showEmptyResult: isSuccessfulBackgroundTool(data.tool_background, data.tool_state),
    },
  };
}
