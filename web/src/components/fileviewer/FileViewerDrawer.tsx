import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Drawer, Spin } from 'antd';
import { lazy, Suspense, useState } from 'react';
import { fetchWebFile, WebFileApiError } from '../../api/client';
import { cachedFileGrant, type FileOrigin, renewFileGrant } from '../../state/sourceFiles';
import type { Review } from '../../state/useReview';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { ViewHeader } from '../ui/ViewHeader';

// Defer viewer code until the open drawer has a resolved file grant.
const FileViewer = lazy(() =>
  import('./FileViewer').then(({ FileViewer }) => ({ default: FileViewer })),
);

// Title shown before the deferred viewer can read the target file.
const viewerTitle = 'File viewer';

// The URL carries row identity and raw destinations, never a bearer grant.
function readOrigin(
  query: URLSearchParams,
  taskId?: string,
  sessionId?: string,
): FileOrigin | undefined {
  const cursor = Number(query.get('source'));
  if (!Number.isSafeInteger(cursor) || cursor <= 0) return;
  const item = query.get('item');
  const argKey = query.get('arg') ?? undefined;
  if (item !== null)
    return taskId && !sessionId
      ? { id: taskId, source: { kind: 'task', cursor, item, argKey } }
      : undefined;
  const slot = Number(query.get('slot') ?? 0);
  return sessionId && Number.isSafeInteger(slot) && slot >= 0
    ? { id: sessionId, source: { kind: 'session', cursor, slot, argKey } }
    : undefined;
}

// Resolve viewer and download grants from their exact source without replacing any stream window.
export function FileViewerDrawer({
  review,
  taskId,
  sessionId,
}: {
  /** Query-backed drawer location and navigation. */
  review: Review;
  /** Managed task containing the source row. */
  taskId?: string;
  /** Inspected session containing the source row. */
  sessionId?: string;
}) {
  const [positions] = useState(() => new Map<string, number>());
  const client = useQueryClient();
  const { query, files } = review;
  const origin = readOrigin(query, taskId, sessionId);
  const key = JSON.stringify([origin, files]);

  async function resolve(signal: AbortSignal, renew = false) {
    const raw = files[0];
    if (!origin || raw === undefined)
      throw Error('File reference unavailable. Return to the source and reopen the link.');
    let link = renew ? undefined : cachedFileGrant(client, origin, raw);
    link ??= await renewFileGrant(client, origin, raw, signal);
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
    enabled: files.length > 0,
    queryFn: ({ signal }) => resolve(signal),
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
  });
  const back = files.length > 1 || review.inTask ? review.back : undefined;
  const fallbackNavigation = (
    <ViewHeader
      className="sf-viewer-header"
      heading={<strong>{viewerTitle}</strong>}
      onBack={back}
      onClose={review.closeFiles}
    />
  );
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
                presentation="drawer"
                positions={positions}
                token={data.token}
                lineStart={data.line_start}
                lineEnd={data.line_end}
                onClose={review.closeFiles}
                onBack={back}
                onNavigateFile={review.nestedFile}
                recoverGrant={async (signal) => (await resolve(signal, true)).token}
              />
            </Suspense>
          </ChunkErrorBoundary>
        ) : (
          <>
            {fallbackNavigation}
            <div className="sf-empty-pad">
              {error ? <div role="alert">{error.message}</div> : <Spin />}
            </div>
          </>
        ))}
    </Drawer>
  );
}
