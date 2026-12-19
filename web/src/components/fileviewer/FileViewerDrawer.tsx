import { useQuery } from '@tanstack/react-query';
import { Drawer, Spin } from 'antd';
import { useState } from 'react';
import { fetchTask, fetchWebFile, WebFileApiError } from '../../api/client';
import type { SessionDetailCache, TaskSnapshot, TranscriptFileLink } from '../../api/types';
import type { TaskState } from '../../state/taskHistory';
import type { Review } from '../../state/useReview';
import { FileViewer } from './FileViewer';

interface DrawerProps {
  review: Review;
  task?: TaskState;
  session?: SessionDetailCache;
  sessionId?: string;
  refetch: () => Promise<{ data?: SessionDetailCache; isError: boolean }>;
}

export function FileViewerDrawer({ review, session, task, sessionId, refetch }: DrawerProps) {
  const [positions] = useState(() => new Map<string, number>());
  const { query, files } = review;
  const source = Number(query.get('source'));
  const arg = query.get('arg');
  const item = query.get('item');
  const taskId = task?.task.id;
  const key = JSON.stringify([taskId, sessionId, source, item, arg, files]);

  // A location identifies an original entry and raw destinations, never a
  // bearer grant. Resolve nested paths only through the parent's new links.
  async function resolve(signal: AbortSignal, renew = false) {
    let links: TranscriptFileLink[] | undefined;
    if (sessionId) {
      const result = renew ? await refetch() : undefined;
      const entry = (result ? result.data : session)?.entriesByIndex[source];
      if (!result?.isError)
        links = arg === null ? entry?.file_links : entry?.tool_args?.[Number(arg)]?.file_links;
    } else if (taskId) {
      const find = (snapshot?: TaskSnapshot | TaskState) =>
        snapshot?.timeline.find(
          (row) =>
            row.cursor === source &&
            !!row.chat &&
            `${row.chat.attempt_id}:${row.chat.item_id}` === item,
        )?.chat?.file_links;
      links = renew ? undefined : find(task);
      if (!links) links = find(await fetchTask(taskId, source + 1, signal));
    }
    let link = links?.find((l) => l.raw_target === files[0]);
    for (const target of files.slice(1)) {
      if (!link) break;
      try {
        const parent = await fetchWebFile(link.token, signal);
        link = parent.file_links?.find((l) => l.raw_target === target);
      } catch (error) {
        if (!renew && error instanceof WebFileApiError && error.code === 'grant_invalid')
          return resolve(signal, true);
        throw error;
      }
    }
    if (!link) throw Error('File reference unavailable. Return to the source and reopen the link.');
    return link;
  }
  const { data, error } = useQuery({
    queryKey: ['fileLocation', key],
    enabled: !!files.length && (sessionId ? !!session : !!task),
    queryFn: ({ signal }) => resolve(signal),
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
  });
  const back = files.length > 1 || review.inTask ? review.back : undefined;
  return (
    <Drawer
      open={!!files.length}
      placement="right"
      size="min(760px, 100vw)"
      closable={false}
      onClose={review.closeFiles}
      destroyOnHidden
      styles={{ body: { padding: 0, overflow: 'hidden' } }}
    >
      {data ? (
        <FileViewer
          key={key}
          positions={positions}
          token={data.token}
          lineStart={data.line_start}
          lineEnd={data.line_end}
          onClose={review.closeFiles}
          onBack={back}
          onNavigateFile={review.nestedFile}
          recoverGrant={async (signal) => (await resolve(signal, files.length === 1)).token}
        />
      ) : (
        <div className="sf-empty-pad">
          <button type="button" onClick={review.back}>
            Back
          </button>
          <button type="button" aria-label="Close" onClick={review.closeFiles}>
            ×
          </button>
          {error ? <div role="alert">{error.message}</div> : <Spin />}
        </div>
      )}
    </Drawer>
  );
}
