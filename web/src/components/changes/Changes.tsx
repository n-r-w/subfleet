import { LeftOutlined, ReloadOutlined, RightOutlined } from '@ant-design/icons';
import { hashKey, useQuery } from '@tanstack/react-query';
import { Spin } from 'antd';
import { lazy, Suspense, useEffect, useLayoutEffect, useRef } from 'react';
import {
  ApiError,
  type ChangesOptions,
  type DiffOptions,
  fetchChanges,
  fetchDiff,
} from '../../api/client';
import { type Diff, type WorkspaceTarget, workspaceTargetKey } from '../../api/types';
import type { TaskState } from '../../state/taskHistory';
import type { ThemeMode } from '../../state/theme';
import type { Review } from '../../state/useReview';
import { isInsideDirectory, normalizePosixPath } from '../../utils/fileReferences';
import { detachedCheckoutLabel } from '../../utils/format';
import { FileTypeIcon } from '../files/FileTypeIcon';
import { PathCopyButtons } from '../files/PathCopyButtons';
import { ChunkErrorBoundary } from '../ui/ChunkErrorBoundary';
import { DisclosureSummary } from '../ui/Disclosure';
import { WorktreeLabel } from '../ui/EntityIcon';
import { IconButton, ViewHeader } from '../ui/ViewHeader';
import { diffFiles, formatRefLabel, matchesPath } from './changeFiles';

// Diff paging describes the file action, never a pane transition.
const previousFileLabel = 'Previous file';
const nextFileLabel = 'Next file';
const refreshDiffLabel = 'Refresh diff';

// Recovery copy for a failed deferred diff renderer.
const diffLoadError = 'The diff preview could not be loaded.';

// Loads the patch renderer only for textual hunks.
const PatchDiff = lazy(() =>
  import('@pierre/diffs/react').then(({ PatchDiff }) => ({ default: PatchDiff })),
);

// Loads checkout status and refreshes it when the task subtree records a new outcome.
export function useCheckout(
  target: WorkspaceTarget | undefined,
  snapshot: TaskState | undefined,
  enabled: boolean,
  outcomeCursor: number | undefined,
  scope?: ChangesOptions,
) {
  const targetKey = target && workspaceTargetKey(target);
  const queryKey = [
    'changes',
    targetKey,
    snapshot?.sessions.map((member) => member.id),
    scope?.base,
    scope?.commit,
  ];
  const key = hashKey(queryKey);
  const activeKey = enabled && target ? key : undefined;
  const query = useQuery({
    queryKey,
    enabled: activeKey !== undefined,
    queryFn: ({ signal }) => {
      if (!target) throw Error('Checkout is unavailable.');
      return fetchChanges(target, scope, signal);
    },
    placeholderData: (previous, query) => (query?.queryKey[1] === targetKey ? previous : undefined),
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: true,
  });
  const { refetch } = query;
  useEffect(() => {
    if (!enabled || !targetKey) return;
    const refresh = () => void refetch();
    window.addEventListener('focus', refresh);
    return () => window.removeEventListener('focus', refresh);
  }, [enabled, targetKey, refetch]);
  const waitingForInitialRead = query.data === undefined && query.fetchStatus !== 'idle';
  const last = useRef({ key: activeKey, cursor: outcomeCursor });
  useEffect(() => {
    // TanStack reuses a cold read across tab changes. Keep its cursor until that read ends.
    const sameCheckout = last.current.key === key;
    if (sameCheckout && waitingForInitialRead) return;
    const needsRefresh =
      activeKey !== undefined && sameCheckout && last.current.cursor !== outcomeCursor;
    last.current = { key: activeKey, cursor: outcomeCursor };
    if (needsRefresh) void refetch();
  }, [activeKey, key, outcomeCursor, refetch, waitingForInitialRead]);
  return query;
}

type FileChange = Diff['file'];

const statuses: Record<string, string> = {
  M: 'Modified',
  A: 'Added',
  D: 'Deleted',
  R: 'Renamed',
  C: 'Copied',
  U: 'Unmerged',
  T: 'Type changed',
};
const previews = {
  text: 'Text',
  binary: 'Binary',
  oversized: 'Too large',
  conflict: 'Conflict',
  submodule: 'Submodule',
  inaccessible: 'Cannot read',
};
/** Combined layer badges for legacy local diffs and file rows. */
export function Layers({
  file,
  layer,
  committed,
}: {
  /** Local diff layers. */ file: FileChange;
  /** Requested layer selector. */ layer?: DiffOptions['layer'];
  /** Status and counts for a historical diff. */ committed?: Diff['committed_layer'];
}) {
  return (
    <>
      {(['index', 'worktree', 'committed'] as const).map((key) => {
        if (
          key === 'committed'
            ? !committed
            : layer &&
              layer !== 'local' &&
              key !== (layer === 'staged' ? 'index' : layer === 'unstaged' ? 'worktree' : undefined)
        )
          return null;
        const item = key === 'committed' ? committed : file[key];
        if (!item) return null;
        const { status, lines } = item;
        if (!status) return null;
        const staged = key === 'index';
        const title =
          status === '?'
            ? 'Untracked'
            : `${staged ? 'Staged' : key === 'committed' ? 'Committed' : 'Unstaged'} · ${statuses[status] ?? status}`;
        return (
          <span className="sf-layer" key={key}>
            <span
              className={staged ? 'sf-git-st staged' : 'sf-git-st'}
              title={title}
              data-status={status}
            >
              {status === '?' ? 'U' : status}
            </span>
            {!!lines?.added && <b data-state="completed">+{lines.added}</b>}
            {!!lines?.removed && <b data-state="failed">−{lines.removed}</b>}
          </span>
        );
      })}
    </>
  );
}

function reviewMessage(code: string) {
  const labels: Record<string, string> = {
    missing_directory: 'Directory not found',
    unknown_directory: 'Unknown directory',
    not_repository: 'Not a Git repository',
    git_unavailable: 'Git unavailable',
    protected: 'Checkout unavailable',
    stale: 'Checkout changed. Refresh changes.',
  };
  return labels[code] ?? 'Could not read changes';
}
/** Shows a review read failure and exposes its original diagnostic. */
export function Problem({ error }: { error: Error }) {
  const problem = error instanceof ApiError ? error.review : undefined;
  return (
    <div role="alert">
      {problem ? (
        <>
          {reviewMessage(problem.code)}
          <details>
            <DisclosureSummary>Technical details</DisclosureSummary>
            {error.message}
          </details>
        </>
      ) : (
        error.message
      )}
    </div>
  );
}

/** Identifies the selected file and layer, independent of the preview surface. */
export function diffViewKey(target: WorkspaceTarget, review: Review) {
  return JSON.stringify([
    workspaceTargetKey(target),
    review.root,
    review.path,
    review.diffLayer,
    review.diffBase,
    review.diffCommit,
  ]);
}

/** Checkout and navigation context shared by the Changes list and diff. */
export interface CheckoutProps {
  /** Status query for the selected checkout. */
  checkout: ReturnType<typeof useCheckout>;
  /** Current review route and navigation actions. */
  review: Review;
  /** Checkout selected by the operator. */
  target: WorkspaceTarget;
  /** Whether the chat itself runs in a linked worktree. */
  linkedRoot?: boolean;
  /** Registered chat directory preferred for relative references it contains. */
  registeredBase?: string;
}

/** Group shown for files directly under the checkout root. */
const rootGroup = './';

/** Resolves checkout references identically for the Changes rows and the diff header. */
export function checkoutReference(root: string, path: string, registeredBase?: string) {
  const absPath = normalizePosixPath(path === rootGroup ? root : `${root}/${path}`);
  const baseDir =
    registeredBase && isInsideDirectory(absPath, registeredBase) ? registeredBase : root;
  return { absPath, baseDir };
}

// Renders the available patch layers without replacing file navigation on failure.
function Patch({
  diff,
  theme,
  heading,
  base,
  layer,
}: {
  diff: Diff;
  theme: ThemeMode;
  /** Resolved historical heading. */
  heading?: string;
  /** Full comparison ref for the heading tooltip. */
  base?: string;
  layer: NonNullable<DiffOptions['layer']>;
}) {
  const { file } = diff;
  const patches = [
    ['index', diff.index],
    ['worktree', diff.worktree],
    ['committed', diff.committed],
  ] as const;
  // Local API reads can return both patches even when the drawer requests one layer.
  const selected =
    layer === 'staged'
      ? 'index'
      : layer === 'unstaged'
        ? 'worktree'
        : layer !== 'local'
          ? 'committed'
          : undefined;
  const both = !selected && !!diff.index && !!diff.worktree;
  return (
    <>
      {heading && <h4 title={base}>{heading}</h4>}
      <div className="sf-row">
        {file.original && <span>From {file.original}</span>}
        <Layers file={file} layer={layer} committed={diff.committed_layer} />
      </div>
      {file.diagnostic && <div role="alert">{file.diagnostic}</div>}
      {file.preview !== 'text' ? (
        <p>Preview unavailable: {previews[file.preview].toLowerCase()}</p>
      ) : (
        patches.map(([key, patch]) => {
          if (!patch || (selected && key !== selected)) return null;
          return (
            <section key={key}>
              {both && (
                <h4>
                  {key === 'index'
                    ? 'Staged'
                    : file.worktree.status === '?'
                      ? 'Untracked'
                      : 'Unstaged'}
                </h4>
              )}
              {patch.includes('\n@@ ') ? (
                <Suspense fallback={<Spin />}>
                  <PatchDiff
                    patch={patch}
                    options={{
                      themeType: theme,
                      diffStyle: 'unified',
                      overflow: 'wrap',
                      preferredHighlighter: 'shiki-js',
                      disableFileHeader: true,
                    }}
                  />
                </Suspense>
              ) : (
                <pre className="sf-plain-text">{patch}</pre>
              )}
            </section>
          );
        })
      )}
    </>
  );
}

// Keeps file navigation outside the deferred patch renderer.
export function DiffView({
  target,
  linkedRoot,
  review,
  checkout,
  theme,
  registeredBase,
  onClose,
  uncommitted,
  search,
}: CheckoutProps & {
  /** Restricts paging to uncommitted layers. */
  uncommitted?: boolean;
  /** Restricts file navigation to matching paths. */
  search?: string;
  /** Color scheme used by the patch renderer. */
  theme: ThemeMode;
  /** Closes the unified right drawer showing this diff. */
  onClose?: () => void;
}) {
  const { path, root } = review;
  const session = target.kind === 'task' ? target.sessionId : undefined;
  const basenameStart = (path?.lastIndexOf('/') ?? -1) + 1;
  const filename = path?.slice(basenameStart) ?? '';
  const reference = root && path ? checkoutReference(root, path, registeredBase) : undefined;
  const { data, error, refetch } = checkout;
  const layer = review.diffLayer ?? 'local';
  const base = review.diffBase;
  const commit = review.diffCommit;
  const resolvedBase = data?.committed?.base_ref;
  const identities = data ? diffFiles(data, uncommitted, layer, commit) : [];
  const matches = (file: (typeof identities)[number]) =>
    file.path === path &&
    file.layer === layer &&
    file.base === (base ?? (layer === 'committed' ? resolvedBase : undefined));
  const files = search ? identities.filter((file) => matchesPath(file.path, search)) : identities;
  const index = files.findIndex(matches);
  const heading =
    layer === 'staged'
      ? 'Staged'
      : layer === 'unstaged'
        ? 'Unstaged'
        : layer === 'committed'
          ? resolvedBase
            ? `Committed (${formatRefLabel(resolvedBase)})`
            : 'Committed'
          : layer === 'commit' && data?.selected_commit
            ? `${data.selected_commit.short_oid} ${data.selected_commit.subject}`
            : undefined;
  const valid =
    !error &&
    !checkout.isPlaceholderData &&
    !!data &&
    root === data.root &&
    identities.some(matches);
  const branch = valid ? data.branch || detachedCheckoutLabel : undefined;
  const query = useQuery({
    queryKey: [
      'diff',
      workspaceTargetKey(target),
      root,
      path,
      layer,
      base,
      commit,
      checkout.dataUpdatedAt,
    ],
    queryFn: ({ signal }) => {
      if (!root || !path) throw Error('Diff is unavailable.');
      return fetchDiff(
        target,
        root,
        path,
        layer === 'local' ? undefined : { layer, base, commit },
        signal,
      );
    },
    enabled: valid,
    gcTime: 0,
    retry: false,
  });
  const stale = query.error instanceof ApiError && query.error.review?.code === 'stale';
  const retried = useRef(false);
  useEffect(() => {
    if (stale && !retried.current) {
      retried.current = true;
      void refetch();
    }
  }, [stale, refetch]);
  const focus = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    focus.current?.focus({ preventScroll: true });
  }, []);
  const page = (i: number) => {
    const file = files[i];
    if (file && data) review.diff(data.root, file.path, file);
  };
  return (
    <section aria-label="Diff" tabIndex={-1} ref={focus} className="sf-diff">
      <ViewHeader
        className="sf-diff-head"
        onClose={onClose}
        heading={
          <>
            {filename && <FileTypeIcon kind="file" name={filename} size={16} />}
            <strong title={reference?.absPath ?? path ?? undefined}>
              {!!basenameStart && (
                <span className="sf-diff-directory">{path?.slice(0, basenameStart)}</span>
              )}
              <span className="sf-diff-filename">{filename}</span>
            </strong>
            <PathCopyButtons {...reference} />
            {branch && (
              <span className="sf-pill sf-diff-branch" title={branch}>
                {session || linkedRoot ? <WorktreeLabel>{branch}</WorktreeLabel> : branch}
              </span>
            )}
          </>
        }
        tools={
          <>
            <IconButton
              disabled={!valid || index <= 0}
              label={previousFileLabel}
              icon={<LeftOutlined />}
              onClick={() => page(index - 1)}
            />
            <IconButton
              disabled={!valid || index < 0 || index === files.length - 1}
              label={nextFileLabel}
              icon={<RightOutlined />}
              onClick={() => page(index + 1)}
            />
            <IconButton
              icon={<ReloadOutlined />}
              loading={checkout.isFetching || query.isFetching}
              label={refreshDiffLabel}
              onClick={() => refetch()}
            />
          </>
        }
      />
      <div className="sf-scroll sf-diff-body">
        {error ? (
          <Problem error={error} />
        ) : data && !valid && !checkout.isPlaceholderData ? (
          <div role="alert">Checkout or file changed. Return to Changes and select again.</div>
        ) : query.error ? (
          <Problem error={query.error} />
        ) : query.data ? (
          <ChunkErrorBoundary errorTitle={diffLoadError}>
            <Patch
              diff={query.data}
              theme={theme}
              heading={heading}
              layer={layer}
              base={layer === 'committed' ? resolvedBase : undefined}
            />
          </ChunkErrorBoundary>
        ) : (
          <Spin />
        )}
      </div>
    </section>
  );
}
