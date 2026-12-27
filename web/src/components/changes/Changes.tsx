import { ArrowLeftOutlined, LeftOutlined, ReloadOutlined, RightOutlined } from '@ant-design/icons';
import { hashKey, keepPreviousData, useQuery } from '@tanstack/react-query';
import { Button, Spin } from 'antd';
import { lazy, Suspense, useEffect, useLayoutEffect, useRef } from 'react';
import { ApiError, fetchChanges, fetchDiff } from '../../api/client';
import type { Changes, Diff } from '../../api/types';
import type { TaskState } from '../../state/taskHistory';
import type { ThemeMode } from '../../state/theme';
import { type Review, rootCheckoutLabel } from '../../state/useReview';
import { isInsideDirectory, normalizePosixPath } from '../../utils/fileReferences';
import { abbreviateHomePath, detachedCheckoutLabel } from '../../utils/format';
import { FileRowMenu } from '../files/FileRowMenu';
import { FileTypeIcon } from '../files/FileTypeIcon';
import { PathCopyButtons } from '../files/PathCopyButtons';
import { ActionRow } from '../ui/ActionRow';
import { ChunkErrorBoundary } from '../ui/ChunkErrorBoundary';
import { Chevron, DisclosureSummary } from '../ui/Disclosure';
import { WorktreeLabel } from '../ui/EntityIcon';
import { IconButton, ViewHeader } from '../ui/ViewHeader';

// Diff paging describes the file action, never a pane transition.
const previousFileLabel = 'Previous file';
const nextFileLabel = 'Next file';
const refreshDiffLabel = 'Refresh diff';

// Branch label for a checkout with no named branch.

// Review navigation labels for the root and delegated checkouts.
const changesLabel = 'Changes';
const unknownDirectory = 'Unknown directory';
const subagentCheckoutsLabel = 'Subagent checkouts';
const removedCheckoutsLabel = 'Removed subagent checkouts';
const sessionCountLabel = (count: number) => `${count} sessions`;
const returnCheckoutPrefix = 'Back to';

// Recovery copy for a failed deferred diff renderer.
const diffLoadError = 'The diff preview could not be loaded.';

// Loads the patch renderer only for textual hunks.
const PatchDiff = lazy(() =>
  import('@pierre/diffs/react').then(({ PatchDiff }) => ({ default: PatchDiff })),
);

// Loads checkout status and refreshes it when the task subtree records a new outcome.
export function useCheckout(
  snapshot: TaskState | undefined,
  session: string | undefined,
  enabled: boolean,
  outcomeCursor: number | undefined,
) {
  const task = snapshot?.task.id;
  const queryKey = ['changes', task, session, snapshot?.sessions.map((member) => member.id)];
  const key = hashKey(queryKey);
  const activeKey = enabled && task ? key : undefined;
  const query = useQuery({
    queryKey,
    enabled: activeKey !== undefined,
    queryFn: ({ signal }) => fetchChanges(task as string, session, signal),
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: true,
  });
  const { refetch } = query;
  useEffect(() => {
    if (!enabled || !task) return;
    const refresh = () => void refetch();
    window.addEventListener('focus', refresh);
    return () => window.removeEventListener('focus', refresh);
  }, [enabled, task, refetch]);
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
function Layers({ file }: { file: FileChange }) {
  return (
    <>
      {(['index', 'worktree'] as const).map((key) => {
        const { status, lines } = file[key];
        if (!status) return null;
        const staged = key === 'index';
        const title =
          status === '?'
            ? 'Untracked'
            : `${staged ? 'Staged' : 'Unstaged'} · ${statuses[status] ?? status}`;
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
function Problem({ error }: { error: Error }) {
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

/** Checkout and navigation context shared by the Changes list and diff. */
interface Props {
  /** Status query for the selected checkout. */
  checkout: ReturnType<typeof useCheckout>;
  /** Current review route and navigation actions. */
  review: Review;
  /** Subagent checkout selection, if not reviewing the chat checkout. */
  session?: string;
  /** Whether the chat itself runs in a linked worktree. */
  linkedRoot?: boolean;
  /** Registered chat directory preferred for relative references it contains. */
  registeredBase?: string;
}

/** Group shown for files directly under the checkout root. */
const rootGroup = './';

/** Resolves checkout references identically for the Changes rows and the diff header. */
function checkoutReference(root: string, path: string, registeredBase?: string) {
  const absPath = normalizePosixPath(path === rootGroup ? root : `${root}/${path}`);
  const baseDir =
    registeredBase && isInsideDirectory(absPath, registeredBase) ? registeredBase : root;
  return { absPath, baseDir };
}

/** Lists changed files with independent review and reference-copy actions. */
export function ChangeList({
  homePath,
  checkout,
  review,
  session,
  linkedRoot,
  registeredBase,
  open,
  select,
}: {
  /** Home directory used to abbreviate checkout labels. */
  homePath?: string;
  /** Opens or toggles review for this checkout-relative path. */
  open: (root: string, path: string) => void;
  /** Selects a delegated checkout or returns to the chat checkout. */
  select: (session?: string) => void;
} & Props) {
  const { error, isFetching } = checkout;
  const data = error ? undefined : checkout.data;
  const detail = error instanceof ApiError ? error.review : undefined;
  const spaces = data?.workspaces ?? detail?.workspaces ?? [];
  const selected = spaces.find((s) => s.session_id === session);
  const rootBranch = data?.root_branch ?? detail?.root_branch;
  const rootPath = data?.root_path ?? detail?.root_path;
  const activeBranch = session
    ? data
      ? data.branch
      : selected?.branch
    : (rootBranch ?? data?.branch);
  const activePath = session
    ? (data?.root ?? selected?.root ?? selected?.physical_cwd)
    : (rootPath ?? data?.root);
  const other = [];
  const removed = [];
  for (const space of spaces) {
    const id = space.session_id;
    if (!id || id === session) continue;
    const path = space.root ?? space.physical_cwd;
    const identity = (
      <span className="sf-checkout-label">
        {space.branch && (
          <strong title={space.branch}>
            <WorktreeLabel>
              <span className="sf-link-text">{space.branch}</span>
            </WorktreeLabel>
          </strong>
        )}
        <code className="sf-link-text" title={path}>
          {path ? abbreviateHomePath(path, homePath) : unknownDirectory}
        </code>
        {(space.session_count ?? 0) > 1 && (
          <small title={sessionCountLabel(space.session_count ?? 0)}>×{space.session_count}</small>
        )}
      </span>
    );
    if (space.problem?.code === 'missing_directory') {
      removed.push(<div key={id}>{identity}</div>);
    } else {
      other.push(
        <button
          type="button"
          key={id}
          title={space.physical_cwd}
          className="sf-changes-checkout"
          onClick={() => select(id)}
        >
          {identity}
          {space.problem && <small data-state="failed">{space.problem.error}</small>}
        </button>,
      );
    }
  }
  const initial = data?.initial_git_error ?? detail?.initial_git_error;
  const dirs = new Map<string, Changes['files']>();
  for (const file of data?.files ?? []) {
    const dir = file.path.slice(0, file.path.lastIndexOf('/') + 1) || rootGroup;
    const files = dirs.get(dir) ?? [];
    files.push(file);
    dirs.set(dir, files);
  }
  const heading = `${activeBranch || (data ? detachedCheckoutLabel : changesLabel)}${data?.unborn ? ' · No commits yet' : ''}`;
  const rootLabel = rootCheckoutLabel(rootBranch, rootPath);
  const backLabel = `${returnCheckoutPrefix} ${rootLabel}`;
  return (
    <div className="sf-scroll sf-changes">
      {session && (
        <div className="sf-row">
          <Button
            type="text"
            size="small"
            className="sf-inline-action sf-changes-back"
            icon={<ArrowLeftOutlined aria-hidden />}
            aria-label={backLabel}
            title={backLabel}
            onClick={() => select(undefined)}
          >
            {linkedRoot && (rootBranch || rootPath) ? (
              <span className="sf-link-label">
                <span className="sf-link-text">{returnCheckoutPrefix}</span>{' '}
                <WorktreeLabel>
                  <span className="sf-link-text">{rootLabel}</span>
                </WorktreeLabel>
              </span>
            ) : (
              backLabel
            )}
          </Button>
        </div>
      )}
      <div className="sf-row">
        <strong className="sf-changes-branch sf-project-ellipsis" title={heading}>
          {(session || linkedRoot) && (activeBranch || data) ? (
            <WorktreeLabel>{heading}</WorktreeLabel>
          ) : (
            heading
          )}
        </strong>
        <IconButton
          label="Refresh changes"
          icon={<ReloadOutlined />}
          loading={isFetching}
          onClick={() => checkout.refetch()}
        />
      </div>
      {activePath && <code title={activePath}>{abbreviateHomePath(activePath, homePath)}</code>}
      {error && <Problem error={error} />}
      {initial && <div role="alert">{initial}</div>}
      {data && (
        <>
          {selected?.shared && <div>Shared worktree · Includes changes by others.</div>}
          {data.restricted && <div>Restricted paths omitted by host policy.</div>}
          {!data.files.length && !data.restricted && <div>No local changes.</div>}
          {[...dirs].map(([dir, files]) => {
            const folderName =
              dir === rootGroup ? '' : (dir.replace(/\/$/, '').split('/').pop() ?? '');
            return (
              <details open key={JSON.stringify([session, data.root, dir])}>
                <ActionRow as="summary" className="sf-changes-directory sf-changes-action-row">
                  <Chevron />
                  <span className="sf-changes-folder-open" aria-hidden="true">
                    <FileTypeIcon kind="dir" name={folderName} open size={16} />
                  </span>
                  <span className="sf-changes-folder-closed" aria-hidden="true">
                    <FileTypeIcon kind="dir" name={folderName} open={false} size={16} />
                  </span>
                  <span className="sf-changes-dir-name">{dir}</span>
                  {files.length > 1 && <span className="sf-count">{files.length}</span>}
                  <FileRowMenu {...checkoutReference(data.root, dir, registeredBase)} isDir />
                </ActionRow>
                {files.map((file) => {
                  const basename = file.path.slice(file.path.lastIndexOf('/') + 1);
                  return (
                    <ActionRow className="sf-changes-action-row sf-changes-file" key={file.path}>
                      <button
                        type="button"
                        className="sf-file-row"
                        aria-current={review.path === file.path && review.root === data.root}
                        title={[file.original, file.path].filter(Boolean).join(' → ')}
                        onClick={() => open(data.root, file.path)}
                      >
                        <FileTypeIcon kind="file" name={basename} size={16} />
                        <span className="sf-file-row-name">{basename}</span>
                        <Layers file={file} />
                        {file.preview !== 'text' && <small>{previews[file.preview]}</small>}
                      </button>
                      <FileRowMenu {...checkoutReference(data.root, file.path, registeredBase)} />
                    </ActionRow>
                  );
                })}
              </details>
            );
          })}
        </>
      )}
      {other.length > 0 && (
        <>
          <h4>{subagentCheckoutsLabel}</h4>
          {other}
        </>
      )}
      {removed.length > 0 && (
        <details className="sf-removed-worktrees">
          <DisclosureSummary>
            {removedCheckoutsLabel}
            {removed.length > 1 && <span className="sf-count">{removed.length}</span>}
          </DisclosureSummary>
          {removed}
        </details>
      )}
    </div>
  );
}

// Renders the available patch layers without replacing file navigation on failure.
function Patch({ diff, theme }: { diff: Diff; theme: ThemeMode }) {
  const { file } = diff;
  const both = !!diff.index && !!diff.worktree;
  return (
    <>
      <div className="sf-row">
        {file.original && <span>From {file.original}</span>}
        <Layers file={file} />
      </div>
      {file.diagnostic && <div role="alert">{file.diagnostic}</div>}
      {file.preview !== 'text' ? (
        <p>Preview unavailable: {previews[file.preview].toLowerCase()}</p>
      ) : (
        (['index', 'worktree'] as const).map((key) => {
          const patch = diff[key];
          if (!patch) return null;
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
  task,
  session,
  linkedRoot,
  review,
  checkout,
  theme,
  registeredBase,
  onClose,
}: Props & {
  /** Task whose checkout is being reviewed. */
  task: string;
  /** Color scheme used by the patch renderer. */
  theme: ThemeMode;
  /** Closes the unified right drawer showing this diff. */
  onClose?: () => void;
}) {
  const { path, root } = review;
  const basenameStart = (path?.lastIndexOf('/') ?? -1) + 1;
  const filename = path?.slice(basenameStart) ?? '';
  const reference = root && path ? checkoutReference(root, path, registeredBase) : undefined;
  const { data, error, refetch } = checkout;
  const files = data?.files ?? [];
  const index = files.findIndex((file) => file.path === path);
  const valid = !error && !!data && root === data.root && index >= 0;
  const branch = valid ? data.branch || detachedCheckoutLabel : undefined;
  const query = useQuery({
    queryKey: ['diff', task, session, root, path, checkout.dataUpdatedAt],
    queryFn: ({ signal }) => fetchDiff(task, session, root as string, path as string, signal),
    enabled: valid,
    placeholderData: keepPreviousData,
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
    if (file && data) review.diff(data.root, file.path);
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
              disabled={!valid || index === 0}
              label={previousFileLabel}
              icon={<LeftOutlined />}
              onClick={() => page(index - 1)}
            />
            <IconButton
              disabled={!valid || index === files.length - 1}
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
        ) : data && !valid ? (
          <div role="alert">Checkout or file changed. Return to Changes and select again.</div>
        ) : query.error ? (
          <Problem error={query.error} />
        ) : query.data ? (
          <ChunkErrorBoundary errorTitle={diffLoadError}>
            <Patch diff={query.data} theme={theme} />
          </ChunkErrorBoundary>
        ) : (
          <Spin />
        )}
      </div>
    </section>
  );
}
