import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Button, Spin } from 'antd';
import type { ComponentProps } from 'react';
import { lazy, Suspense, useLayoutEffect, useRef } from 'react';
import { useLocation } from 'react-router';
import { fetchWebFile, WebFileApiError } from '../../api/client';
import { type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import { buildDiffRoute } from '../../state/diffRoute';
import { useNavigationHistory } from '../../state/NavigationHistoryContext';
import { navigationDocumentKey } from '../../state/navigationHistory';
import { cachedFileGrant, type FileOrigin, renewFileGrant } from '../../state/sourceFiles';
import type { ThemeMode } from '../../state/theme';
import type { Review } from '../../state/useReview';
import { useWorkspaceVisible } from '../../state/workspaceVisibility';
import type { TreeScope } from '../changes/ChangesToolbar';
import type HostedReviewViewComponent from '../changes/HostedReviewView';
import { buildReviewContext } from '../changes/reviewPair';
import type { useCheckout } from '../changes/useCheckout';
import { ChunkErrorBoundary, ChunkLoading } from '../ui/ChunkErrorBoundary';
import { ViewHeader } from '../ui/ViewHeader';
import type { BrowserRequest } from './FileViewer';

/** Defer source rendering until a file is opened. */
const LazyFileViewer = lazy(() =>
  import('./FileViewer').then(({ FileViewer }) => ({ default: FileViewer })),
);
/** Recovery labels for unavailable inspections. */
const unavailable = {
  hosted: 'Hosted review is unavailable for this checkout.',
  file: 'File unavailable.',
  diff: 'The diff selection is unavailable.',
  denied: 'This checkout is no longer available.',
  retry: 'Retry',
};

/** Hosted review loads separately from file and patch inspection. */
const HostedReviewView = lazy(() => import('../changes/HostedReviewView'));

/** Loads the patch view only when the center stage displays a comparison. */
const DiffView = lazy(() =>
  import('../changes/DiffView').then(({ DiffView }) => ({ default: DiffView })),
);

/** Titles available before the inspection chunks load. */
const titles = { stage: 'Inspection', file: 'File viewer', diff: 'Diff', hosted: 'Hosted review' };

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

/** Hosts one inspection inline while its parent workspace remains mounted. */
export function CenterInspectionStage({
  review,
  taskId,
  sessionId,
  gitFilesTarget,
  registeredBase,
  filesTarget,
  revokedToken,
  denied,
  scope,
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
  /** Owner for browser requests, including non-Git directories. */
  filesTarget?: WorkspaceTarget;
  /** Grant invalidated by the workspace monitor. */ revokedToken?: string;
  /** The linked checkout no longer exists. */ denied?: boolean;
  /** Effective branch comparison. */ scope?: TreeScope;
  /** Active checkout context for rendering git diffs inside this stage. */
  diff?: StageDiff;
  /** Shell-owned drafts survive navigation away from the review form. */
  hosted?: Pick<ComponentProps<typeof HostedReviewViewComponent>, 'drafts' | 'updateDraft'>;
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
  const history = useNavigationHistory();
  const documentKey = navigationDocumentKey(useLocation());
  // Bind POST identity to the browser locator, not a hash or a visit.
  const requests = useRef(new Map<string, BrowserRequest>());
  const client = useQueryClient();
  const { query, files, inspection } = review;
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
    enabled: !denied && visible && exposed !== false && files.length > 0,
    queryFn: ({ signal }) => resolve(signal),
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
  });

  useLayoutEffect(() => {
    if (documentKey) return () => onLoadedPath?.(undefined);
  }, [documentKey, onLoadedPath]);
  if (!inspection) return null;
  const actions = { onBack: review.back, onClose: review.closeToRoot };
  const focus = { focusExpanded, canToggleFocus, onToggleFocus };
  const kind =
    inspection.kind === 'diff' || inspection.kind === 'hosted' ? inspection.kind : 'file';
  const navigation = (
    <ViewHeader
      className={kind === 'file' ? 'sf-viewer-header' : undefined}
      heading={<strong>{titles[kind]}</strong>}
      {...actions}
    />
  );
  const fallback = (message?: string, retry?: () => void) => (
    <>
      {navigation}
      <div className="sf-empty-pad">
        {message ? (
          <div role="alert">
            {message} {retry && <Button onClick={retry}>{unavailable.retry}</Button>}
          </div>
        ) : (
          <Spin />
        )}
      </div>
    </>
  );
  function content(inspection: NonNullable<Review['inspection']>) {
    if (denied) return fallback(unavailable.denied);
    if (inspection.kind === 'hosted') {
      if (!diff || !hosted) return fallback(unavailable.hosted);
      const { checkout, target } = diff;
      if (!checkout.isError && (checkout.isPending || checkout.isLoading)) return fallback();
      const context = buildReviewContext(target, checkout.data, scope ?? {}, {
        root: inspection.root,
        remote: inspection.remote,
        source_branch: inspection.sourceBranch,
        target_branch: inspection.targetBranch,
      });
      if (checkout.isError || !context)
        return fallback(
          checkout.error?.message ?? unavailable.hosted,
          () => void checkout.refresh(),
        );
      return (
        <HostedReviewView
          key={`${workspaceTargetKey(target)}:${history.visitId}`}
          {...hosted}
          context={context}
          close={review.back}
          onClose={review.closeToRoot}
          onPairChange={review.updateHostedPair}
        />
      );
    }
    if (inspection.kind === 'diff') {
      if (!diff) return fallback(unavailable.diff);
      const selection = {
        ...inspection.selection,
        baseDir: registeredBase,
        uncommitted: diff.uncommitted,
      };
      return (
        <DiffView
          {...diff}
          {...focus}
          {...actions}
          selection={selection}
          exposed={exposed}
          onJump={review.jumpSymbol}
          selectDiff={review.diff}
          onOpenStandalone={() =>
            window.open(
              buildDiffRoute(diff.target, { ...selection, base: diff.listBase ?? selection.base }),
              '_blank',
              'noopener,noreferrer',
            )
          }
        />
      );
    }
    const common = {
      ...focus,
      ...actions,
      presentation: 'embedded' as const,
      exposed,
      gitFilesTarget,
      registeredBase,
      onLoadedPath,
      revokedToken,
      onNavigateFile: review.nestedFile,
      onJump: review.jumpSymbol,
    };
    if (inspection.kind === 'browser') {
      if (!filesTarget) return fallback(unavailable.file);
      const { scope, path } = inspection;
      const identity = JSON.stringify([workspaceTargetKey(filesTarget), scope, path]);
      let browserRequest = requests.current.get(identity);
      if (!browserRequest) {
        browserRequest = { target: filesTarget, scope, path, requestId: requests.current.size + 1 };
        requests.current.set(identity, browserRequest);
      }
      return <LazyFileViewer key={documentKey} {...common} browserRequest={browserRequest} />;
    }
    if (inspection.kind === 'grant')
      return (
        <LazyFileViewer
          key={documentKey}
          {...common}
          token={inspection.token}
          lineStart={inspection.lineStart}
          lineEnd={inspection.lineEnd}
        />
      );
    if (!data) return fallback(error?.message);
    return (
      <LazyFileViewer
        key={documentKey}
        {...common}
        token={data.token}
        lineStart={data.line_start}
        lineEnd={data.line_end}
        recoverGrant={async (signal) => (await resolve(signal, true)).token}
      />
    );
  }
  return (
    <section className="sf-center-stage" aria-label={titles.stage}>
      <ChunkErrorBoundary key={documentKey} navigation={navigation}>
        <Suspense fallback={<ChunkLoading navigation={navigation} />}>
          {content(inspection)}
        </Suspense>
      </ChunkErrorBoundary>
    </section>
  );
}
