import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Spin } from 'antd';
import type { ComponentProps } from 'react';
import { lazy, Suspense, useLayoutEffect, useState } from 'react';
import { fetchWebFile, WebFileApiError } from '../../api/client';
import { type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import { useDirtyGuard } from '../../state/DirtyGuardContext';
import { buildDiffRoute, diffViewKey } from '../../state/diffRoute';
import { cachedFileGrant, type FileOrigin, renewFileGrant } from '../../state/sourceFiles';
import type { ThemeMode } from '../../state/theme';
import type { Review } from '../../state/useReview';
import { useWorkspaceVisible } from '../../state/workspaceVisibility';
import type HostedReviewViewComponent from '../changes/HostedReviewView';
import type { useCheckout } from '../changes/useCheckout';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { ViewHeader } from '../ui/ViewHeader';

import { BrowserFilePreview, type BrowserPreviewProps, LazyFileViewer } from './BrowserFilePreview';

/** Hosted review loads separately from file and patch inspection. */
const HostedReviewView = lazy(() => import('../changes/HostedReviewView'));

/** Loads the patch view only when the center stage displays a comparison. */
const DiffView = lazy(() =>
  import('../changes/DiffView').then(({ DiffView }) => ({ default: DiffView })),
);

/** Titles available before the inspection chunks load. */
const titles = { stage: 'Inspection', file: 'File viewer', diff: 'Diff', hosted: 'Hosted review' };

/** Browser arguments excluding context supplied by the stage. */
type BrowserStageProps = Omit<BrowserPreviewProps, 'registeredBase' | 'onLoadedPath'>;

/** Checkout context used to resolve and page a comparison. */
interface StageDiff {
  /** Checkout whose diff is displayed. */
  target: WorkspaceTarget;
  /** Live checkout query backing diff paging and refresh. */
  checkout: ReturnType<typeof useCheckout>;
  /** Whether the root chat uses a linked worktree. */
  linkedRoot?: boolean;
  /** Active theme forwarded to syntax-highlighted diff rendering. */
  theme: ThemeMode;
  /** Whether paging omits committed branch changes. */
  uncommitted?: boolean;
  /** Active path filter for file paging. */
  search?: string;
  /** Requested list base, independent of the selected patch layer. */
  listBase?: string;
  /** Closes the diff and reveals the current file in Project Files. */
  onShowInFiles?: (path: string) => void;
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

/** Resolves the active inspection from the current route and transient viewer state. */
export function centerSurface(
  review: Pick<Review, 'files' | 'path'>,
  hosted: boolean,
  browser: boolean,
  diff: boolean,
) {
  if (hosted) return 'hosted';
  if (review.files.length) return 'link';
  if (browser) return 'browser';
  if (review.path && diff) return 'diff';
}

/** Hosts one inspection inline while its parent workspace remains mounted. */
export function CenterInspectionStage({
  review,
  taskId,
  sessionId,
  gitFilesTarget,
  registeredBase,
  browser,
  diff,
  hosted,
  onLoadedPath,
  exposed,
  focusExpanded,
  canToggleFocus,
  onToggleFocus,
}: {
  /** Query-backed inspection location and navigation. */
  review: Review;
  /** Managed task containing the source row. */
  taskId?: string;
  /** Inspected session containing the source row. */
  sessionId?: string;
  /** Git-capable Files checkout, independent of the Changes selection. */
  gitFilesTarget?: WorkspaceTarget;
  /** Registered working directory enabling relative-path copy buttons. */
  registeredBase?: string;
  /** Active preview opened from the Files panel, if any. */
  browser?: BrowserStageProps;
  /** Active checkout context for rendering git diffs inside this stage. */
  diff?: StageDiff;
  /** Optional independently hosted review form. */
  hosted?: ComponentProps<typeof HostedReviewViewComponent>;
  /** Reports the loaded absolute file path for active-row highlighting in Files. */
  onLoadedPath?: (path?: string) => void;
  /** Whether the visible stage can own keyboard shortcuts. */
  exposed?: boolean;
  /** Whether the center stage fills the workspace width. */
  focusExpanded?: boolean;
  /** Whether the center stage can change width. */
  canToggleFocus?: boolean;
  /** Toggles full-width inspection. */
  onToggleFocus?: () => void;
}) {
  const { confirmNavigation } = useDirtyGuard();
  const [positions] = useState(() => new Map<string, number>());
  const [sameFileLocator, setSameFileLocator] = useState<{
    key: string;
    lineStart?: number;
    lineEnd?: number;
  }>();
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
  const visible = useWorkspaceVisible();
  const { data, error } = useQuery({
    queryKey: ['fileLocation', key],
    enabled: visible && exposed !== false && files.length > 0,
    queryFn: ({ signal }) => resolve(signal),
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
  });

  const selection =
    review.diffSelection && diff
      ? { ...review.diffSelection, baseDir: registeredBase, uncommitted: diff.uncommitted }
      : undefined;
  const mode = centerSurface(review, !!hosted, !!browser?.stack.length, !!diff);
  const loadedIdentity =
    mode === 'link' ? key : mode === 'browser' ? browser?.stack.at(-1)?.requestId : undefined;
  useLayoutEffect(() => {
    if (loadedIdentity === undefined) return;
    return () => onLoadedPath?.(undefined);
  }, [loadedIdentity, onLoadedPath]);

  const nested = files.length > 1;
  const linkBack = () => confirmNavigation(nested ? review.back : review.closeFiles);
  const linkClose = nested ? () => confirmNavigation(review.closeFiles) : undefined;
  const focus = { focusExpanded, canToggleFocus, onToggleFocus };
  const linkFallbackNavigation = (
    <ViewHeader
      className="sf-viewer-header"
      heading={<strong>{titles.file}</strong>}
      onBack={linkBack}
      onClose={linkClose}
    />
  );
  const diffNavigation = (
    <ViewHeader
      heading={<strong>{titles.diff}</strong>}
      onBack={() => confirmNavigation(() => review.closeDiff())}
    />
  );
  const hostedNavigation = hosted && (
    <ViewHeader heading={<strong>{titles.hosted}</strong>} onBack={hosted.close} />
  );
  if (!mode) return null;

  return (
    <section className="sf-center-stage" aria-label={titles.stage}>
      {mode === 'link' &&
        (data ? (
          <ChunkErrorBoundary key={key} navigation={linkFallbackNavigation}>
            <Suspense fallback={<ChunkLoading navigation={linkFallbackNavigation} />}>
              <LazyFileViewer
                presentation="embedded"
                exposed={exposed}
                positions={positions}
                scrollKey={key}
                {...focus}
                token={data.token}
                lineStart={
                  sameFileLocator?.key === key ? sameFileLocator.lineStart : data.line_start
                }
                lineEnd={sameFileLocator?.key === key ? sameFileLocator.lineEnd : data.line_end}
                gitFilesTarget={gitFilesTarget}
                registeredBase={registeredBase}
                onLoadedPath={onLoadedPath}
                onClose={linkClose}
                onBack={linkBack}
                onNavigateFile={(next) => {
                  if (next.token === data.token) {
                    // Stay on the mounted file for same-token jumps so live unsaved edits are preserved.
                    setSameFileLocator({
                      key,
                      lineStart: next.lineStart,
                      lineEnd: next.lineEnd,
                    });
                    return;
                  }
                  confirmNavigation(() => review.nestedFile(next));
                }}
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
      {mode === 'browser' && browser && (
        <BrowserFilePreview
          {...browser}
          {...focus}
          gitFilesTarget={gitFilesTarget}
          exposed={exposed}
          registeredBase={registeredBase}
          onLoadedPath={onLoadedPath}
        />
      )}
      {mode === 'hosted' && hosted && (
        <ChunkErrorBoundary
          key={workspaceTargetKey(hosted.context.target)}
          navigation={hostedNavigation}
        >
          <Suspense fallback={<ChunkLoading navigation={hostedNavigation} />}>
            <HostedReviewView {...hosted} />
          </Suspense>
        </ChunkErrorBoundary>
      )}
      {mode === 'diff' && diff && (
        <ChunkErrorBoundary
          key={selection && diffViewKey(diff.target, selection)}
          navigation={diffNavigation}
          errorTitle="The diff preview could not be loaded."
        >
          <Suspense fallback={<ChunkLoading navigation={diffNavigation} />}>
            {selection ? (
              <DiffView
                {...diff}
                {...focus}
                selection={selection}
                exposed={exposed}
                selectDiff={(nextRoot, nextPath, scope) =>
                  confirmNavigation(() => review.diff(nextRoot, nextPath, scope))
                }
                onBack={() => confirmNavigation(() => review.closeDiff())}
                onOpenStandalone={() =>
                  window.open(
                    buildDiffRoute(diff.target, {
                      ...selection,
                      base: diff.listBase ?? selection.base,
                    }),
                    '_blank',
                    'noopener,noreferrer',
                  )
                }
              />
            ) : (
              <>
                {diffNavigation}
                <div role="alert" className="sf-empty-pad">
                  The diff selection is unavailable.
                </div>
              </>
            )}
          </Suspense>
        </ChunkErrorBoundary>
      )}
    </section>
  );
}
