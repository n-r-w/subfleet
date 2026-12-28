import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Drawer, Spin } from 'antd';
import type { ComponentProps } from 'react';
import { lazy, Suspense, useLayoutEffect, useState } from 'react';
import { fetchWebFile, WebFileApiError } from '../../api/client';
import {
  cachedFileGrant,
  type FileOrigin,
  type FileTarget,
  renewFileGrant,
} from '../../state/sourceFiles';
import type { ThemeMode } from '../../state/theme';
import type { BrowserPreviewEntry } from '../../state/useFileBrowser';
import type { Review } from '../../state/useReview';
import { DiffView, type useCheckout } from '../changes/Changes';
import type GitReviewDrawerComponent from '../changes/GitReviewDrawer';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { ViewHeader } from '../ui/ViewHeader';

// Defer viewer code until the open drawer has a resolved file target.
const FileViewer = lazy(() =>
  import('./FileViewer').then(({ FileViewer }) => ({ default: FileViewer })),
);

/** Hosted review loads separately from file and patch inspection. */
const GitReviewDrawer = lazy(() => import('../changes/GitReviewDrawer'));

// Title shown before the deferred viewer can read the target file.
const viewerTitle = 'File viewer';

// Drawer widths sized cleanly for file inspection versus unified git diffs.
const fileDrawerWidth = 'min(780px, 94vw)';
const diffDrawerWidth = 'min(920px, 94vw)';
/** Compact width for the hosted review form. */
const reviewDrawerWidth = 'min(640px, 94vw)';

/** Transient browser-opened preview stack routed into the unified right drawer. */
export interface BrowserDrawerProps {
  /** Active task owning the Files browser open. */
  taskId: string;
  /** Ordered root browser open and nested Markdown links. */
  stack: BrowserPreviewEntry[];
  /** Saved Markdown scroll positions across stack entries. */
  positions: Map<string, number>;
  /** Navigates back to the prior nested preview in the stack. */
  onBack: () => void;
  /** Closes the browser preview drawer. */
  onClose: () => void;
  /** Opens a nested Markdown link on top of the current browser preview stack. */
  onOpenNested: (target: FileTarget) => void;
}

/** Git diff state rendered in the same unified right drawer. */
export interface DiffDrawerProps {
  /** Active task whose checkout diff is displayed. */
  taskId: string;
  /** Live checkout query backing diff paging and refresh. */
  checkout: ReturnType<typeof useCheckout>;
  /** Selected worktree session ID, when inspecting a subagent checkout. */
  session?: string;
  /** Whether the root chat uses a linked worktree. */
  linkedRoot?: boolean;
  /** Active theme forwarded to syntax-highlighted diff rendering. */
  theme: ThemeMode;
  /** Whether paging omits committed branch changes. */
  uncommitted?: boolean;
  /** Active path filter for file paging. */
  search?: string;
}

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

// Unified right-side sliding drawer for transcript file links, Files tree opens, and git diffs.
export function FileViewerDrawer({
  review,
  taskId,
  sessionId,
  registeredBase,
  browser,
  diff,
  hosted,
  onLoadedPath,
}: {
  /** Query-backed drawer location and navigation. */
  review: Review;
  /** Managed task containing the source row. */
  taskId?: string;
  /** Inspected session containing the source row. */
  sessionId?: string;
  /** Registered working directory enabling relative-path copy buttons. */
  registeredBase?: string;
  /** Active preview opened from the Files panel, if any. */
  browser?: BrowserDrawerProps;
  /** Active checkout context for rendering git diffs inside this drawer. */
  diff?: DiffDrawerProps;
  /** Optional independently hosted review form. */
  hosted?: ComponentProps<typeof GitReviewDrawerComponent>;
  /** Reports the loaded absolute file path for active-row highlighting in Files. */
  onLoadedPath?: (path?: string) => void;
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

  const browserEntry = browser?.stack.at(-1);
  const mode = hosted
    ? 'review'
    : files.length > 0
      ? 'link'
      : browserEntry
        ? 'browser'
        : review.path && diff
          ? 'diff'
          : undefined;

  useLayoutEffect(() => {
    if (mode !== 'link' && mode !== 'browser') onLoadedPath?.(undefined);
  }, [mode, onLoadedPath]);

  const handleClose = () => {
    if (mode === 'review') hosted?.close();
    else if (mode === 'link') review.closeFiles();
    else if (mode === 'browser') browser?.onClose();
    else if (mode === 'diff') review.closeDiff();
  };

  const linkBack = files.length > 1 || review.inTask ? review.back : undefined;
  const linkFallbackNavigation = (
    <ViewHeader
      className="sf-viewer-header"
      heading={<strong>{viewerTitle}</strong>}
      onBack={linkBack}
      onClose={review.closeFiles}
    />
  );

  const browserBack = browser && browser.stack.length > 1 ? browser.onBack : undefined;
  const browserFallbackNavigation = (
    <ViewHeader
      className="sf-viewer-header"
      heading={<strong>{browserEntry?.name ?? viewerTitle}</strong>}
      onBack={browserBack}
      onClose={browser?.onClose}
    />
  );

  return (
    <Drawer
      open={mode !== undefined}
      placement="right"
      size={
        mode === 'review' ? reviewDrawerWidth : mode === 'diff' ? diffDrawerWidth : fileDrawerWidth
      }
      closable={false}
      onClose={handleClose}
      destroyOnHidden
      styles={{
        body: { padding: 0, overflow: 'hidden', display: 'flex', flexDirection: 'column' },
      }}
    >
      {mode === 'link' &&
        (data ? (
          <ChunkErrorBoundary key={key} navigation={linkFallbackNavigation}>
            <Suspense fallback={<ChunkLoading navigation={linkFallbackNavigation} />}>
              <FileViewer
                presentation="drawer"
                positions={positions}
                token={data.token}
                lineStart={data.line_start}
                lineEnd={data.line_end}
                registeredBase={registeredBase}
                onLoadedPath={onLoadedPath}
                onClose={review.closeFiles}
                onBack={linkBack}
                onNavigateFile={review.nestedFile}
                recoverGrant={async (signal) => (await resolve(signal, true)).token}
              />
            </Suspense>
          </ChunkErrorBoundary>
        ) : (
          <>
            {linkFallbackNavigation}
            <div className="sf-empty-pad">
              {error ? <div role="alert">{error.message}</div> : <Spin />}
            </div>
          </>
        ))}
      {mode === 'browser' && browser && browserEntry && (
        <ChunkErrorBoundary key={browserEntry.requestId} navigation={browserFallbackNavigation}>
          <Suspense fallback={<ChunkLoading navigation={browserFallbackNavigation} />}>
            {browserEntry.kind === 'browser' ? (
              <FileViewer
                key={browserEntry.requestId}
                presentation="drawer"
                positions={browser.positions}
                scrollKey={browserEntry.scrollKey}
                browserRequest={{
                  taskId: browser.taskId,
                  scope: browserEntry.scope,
                  path: browserEntry.path,
                  requestId: browserEntry.requestId,
                }}
                registeredBase={registeredBase}
                onLoadedPath={onLoadedPath}
                onClose={browser.onClose}
                onBack={browserBack}
                onNavigateFile={browser.onOpenNested}
              />
            ) : (
              <FileViewer
                key={browserEntry.requestId}
                presentation="drawer"
                positions={browser.positions}
                scrollKey={browserEntry.scrollKey}
                token={browserEntry.token}
                lineStart={browserEntry.lineStart}
                lineEnd={browserEntry.lineEnd}
                registeredBase={registeredBase}
                onLoadedPath={onLoadedPath}
                onClose={browser.onClose}
                onBack={browserBack}
                onNavigateFile={browser.onOpenNested}
              />
            )}
          </Suspense>
        </ChunkErrorBoundary>
      )}
      {mode === 'review' && hosted && (
        <ChunkErrorBoundary
          navigation={
            <ViewHeader heading={<strong>Hosted review</strong>} onClose={hosted.close} />
          }
        >
          <Suspense
            fallback={
              <ChunkLoading
                navigation={
                  <ViewHeader heading={<strong>Hosted review</strong>} onClose={hosted.close} />
                }
              />
            }
          >
            <GitReviewDrawer {...hosted} />
          </Suspense>
        </ChunkErrorBoundary>
      )}
      {mode === 'diff' && diff && (
        <DiffView
          key={JSON.stringify([
            review.worktree,
            review.root,
            review.path,
            review.diffLayer,
            review.diffBase,
            review.diffCommit,
          ])}
          checkout={diff.checkout}
          task={diff.taskId}
          session={diff.session}
          linkedRoot={diff.linkedRoot}
          review={review}
          theme={diff.theme}
          uncommitted={diff.uncommitted}
          search={diff.search}
          registeredBase={registeredBase}
          onClose={review.closeDiff}
        />
      )}
    </Drawer>
  );
}
