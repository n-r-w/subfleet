import { useQuery } from '@tanstack/react-query';
import { Button, Drawer, Space, Spin } from 'antd';
import { lazy, Suspense, useState } from 'react';
import { fetchSessionDetail, fetchTask, fetchWebFile, WebFileApiError } from '../../api/client';
import type { SessionDetailCache, TaskSnapshot, TranscriptFileLink } from '../../api/types';
import { itemKey, type TaskState } from '../../state/taskHistory';
import type { Review } from '../../state/useReview';
import { ChunkErrorBoundary, ChunkLoading } from '../ChunkErrorBoundary';

// Defer viewer code until the open drawer has a resolved file grant.
const FileViewer = lazy(() =>
  import('./FileViewer').then(({ FileViewer }) => ({ default: FileViewer })),
);

// Navigation actions available independently of viewer code.
const BACK = 'Back';
const CLOSE = 'Close';

// DrawerProps supplies the source context for resolving file references.
interface DrawerProps {
  /** Query-backed drawer location and navigation. */
  review: Review;
  /** Current managed task for task-origin file links. */
  task?: TaskState;
  /** Transcript cache for session-origin file links. */
  session?: SessionDetailCache;
  /** Session that owns the originating transcript. */
  sessionId?: string;
  /** Refreshes the current transcript and its grants. */
  refetch: () => Promise<{ data?: SessionDetailCache; isError: boolean }>;
}

// FileViewerDrawer resolves file links and keeps dismissal independent of the lazy viewer.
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
      const find = (snapshot?: SessionDetailCache) =>
        snapshot?.history
          .filter((row) => row.cursor === source)
          .flatMap(
            ({ entry }) =>
              (arg === null ? entry?.file_links : entry?.tool_args?.[Number(arg)]?.file_links) ??
              [],
          );
      const refreshed = renew ? await refetch() : undefined;
      links = find(refreshed ? refreshed.data : session);
      if (!links?.some((link) => link.raw_target === files[0])) {
        links = find(await fetchSessionDetail(sessionId, { before: source + 1, limit: 5 }, signal));
      }
    } else if (taskId) {
      const find = (snapshot?: TaskSnapshot | TaskState) =>
        snapshot?.timeline.find(
          (row) => row.cursor === source && !!row.chat && itemKey(row) === item,
        )?.chat?.file_links;
      links = renew ? undefined : find(task);
      if (!links) links = find(await fetchTask(taskId, { before: source + 1 }, signal));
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
  const navigation = (
    <Space>
      {files.length > 1 && (
        <Button size="small" onClick={review.back}>
          {BACK}
        </Button>
      )}
      <Button size="small" onClick={review.closeFiles}>
        {CLOSE}
      </Button>
    </Space>
  );
  const fallbackNavigation = <div className="sf-viewer-header">{navigation}</div>;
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
      {files.length > 0 &&
        (data ? (
          <ChunkErrorBoundary key={key} navigation={fallbackNavigation}>
            <Suspense fallback={<ChunkLoading navigation={fallbackNavigation} />}>
              <FileViewer
                positions={positions}
                token={data.token}
                lineStart={data.line_start}
                lineEnd={data.line_end}
                onClose={review.closeFiles}
                onBack={back}
                onNavigateFile={review.nestedFile}
                recoverGrant={async (signal) => (await resolve(signal, files.length === 1)).token}
              />
            </Suspense>
          </ChunkErrorBoundary>
        ) : (
          <div className="sf-empty-pad">
            {navigation}
            {error ? <div role="alert">{error.message}</div> : <Spin />}
          </div>
        ))}
    </Drawer>
  );
}
