import { LeftOutlined, ReloadOutlined, RightOutlined } from '@ant-design/icons';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Button, Spin } from 'antd';
import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { ApiError, fetchChanges, fetchDiff } from '../../api/client';
import type { Changes, Diff } from '../../api/types';
import type { TaskState } from '../../state/taskHistory';
import type { ThemeMode } from '../../state/theme';
import type { Review } from '../../state/useReview';
import { abbreviateHomePath } from '../../utils/format';
import { ChunkErrorBoundary } from '../ui/ChunkErrorBoundary';
import { DisclosureSummary } from '../ui/Disclosure';
import { IconButton, ViewHeader } from '../ui/ViewHeader';

// Diff paging describes the file action, never a pane transition.
const previousFileLabel = 'Previous file';
const nextFileLabel = 'Next file';
const refreshDiffLabel = 'Refresh diff';

// Branch label for a checkout with no named branch.
const detachedBranchLabel = 'Detached HEAD';

// Recovery copy for a failed deferred diff renderer.
const diffLoadError = 'The diff preview could not be loaded.';

// Loads the patch renderer only for textual hunks.
const PatchDiff = lazy(() =>
  import('@pierre/diffs/react').then(({ PatchDiff }) => ({ default: PatchDiff })),
);

// A project may span several checkouts, and a checkout may contain several chat directories.
export function useBranches() {
  const [{ roots, branches }, update] = useState(() => ({
    roots: new Map<string, string>(),
    branches: new Map<string, string>(),
  }));
  const remember = useCallback((data: Changes) => {
    update((previous) => {
      const roots = new Map(previous.roots);
      const branches = new Map(previous.branches);
      for (const space of data.workspaces) {
        if (space.root) roots.set(space.physical_cwd, space.root);
        else roots.delete(space.physical_cwd);
      }
      if (data.branch) branches.set(data.root, data.branch);
      else branches.delete(data.root);
      return { roots, branches };
    });
  }, []);
  return {
    remember,
    branch: (cwd?: string) => (cwd ? branches.get(roots.get(cwd) ?? cwd) : undefined),
  };
}

// Loads checkout status and refreshes it when the task subtree records a new outcome.
export function useCheckout(
  snapshot: TaskState | undefined,
  session: string | undefined,
  enabled: boolean,
  remember: (data: Changes) => void,
  outcomeCursor: number | undefined,
) {
  const task = snapshot?.task.id;
  const query = useQuery({
    queryKey: ['changes', task, session, snapshot?.sessions.map((member) => member.id)],
    enabled: enabled && !!task,
    queryFn: async ({ signal }) => {
      const data = await fetchChanges(task as string, session, signal);
      if (!signal.aborted) remember(data);
      return data;
    },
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
  const last = useRef(outcomeCursor);
  useEffect(() => {
    if (enabled && task && last.current !== outcomeCursor) void refetch();
    last.current = outcomeCursor;
  }, [outcomeCursor, refetch, enabled, task]);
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

interface Props {
  checkout: ReturnType<typeof useCheckout>;
  review: Review;
  session?: string;
}

export function ChangeList({
  homePath,
  checkout,
  review,
  session,
  visiblePath,
  open,
  select,
}: {
  homePath?: string;
  visiblePath?: string;
  open: (root: string, path: string) => void;
  select: (session?: string) => void;
} & Props) {
  const { error, isFetching } = checkout;
  const data = error ? undefined : checkout.data;
  const detail = error instanceof ApiError ? error.review : undefined;
  const spaces = data?.workspaces ?? detail?.workspaces ?? [];
  const selected = spaces.find((s) => s.session_id === session);
  const cwd = selected?.physical_cwd ?? data?.root;
  const other = [];
  const removed = [];
  for (const space of spaces) {
    const id = space.session_id;
    if (!id || id === session || (space.physical_cwd === cwd && !space.problem)) continue;
    const label = space.physical_cwd
      ? abbreviateHomePath(space.physical_cwd, homePath)
      : 'Unknown directory';
    if (space.problem?.code === 'missing_directory') {
      removed.push(
        <div key={id} title={space.physical_cwd}>
          {label}
        </div>,
      );
    } else {
      other.push(
        <button
          type="button"
          key={id}
          title={space.physical_cwd}
          className="sf-card"
          onClick={() => select(id)}
        >
          {label}
          {space.problem && <small data-state="failed">{space.problem.error}</small>}
        </button>,
      );
    }
  }
  const initial = data?.initial_git_error ?? detail?.initial_git_error;
  const dirs = new Map<string, Changes['files']>();
  for (const file of data?.files ?? []) {
    const dir = file.path.slice(0, file.path.lastIndexOf('/') + 1) || './';
    const files = dirs.get(dir) ?? [];
    files.push(file);
    dirs.set(dir, files);
  }
  return (
    <div className="sf-scroll sf-changes">
      <div className="sf-row">
        <strong>
          {data ? data.branch || detachedBranchLabel : 'Changes'}
          {data?.unborn ? ' · No commits yet' : ''}
        </strong>
        {session && (
          <Button size="small" onClick={() => select(undefined)}>
            Main repo
          </Button>
        )}
        <IconButton
          label="Refresh changes"
          icon={<ReloadOutlined />}
          loading={isFetching}
          onClick={() => checkout.refetch()}
        />
      </div>
      {selected?.physical_cwd &&
        selected.physical_cwd !== visiblePath &&
        selected.physical_cwd !== data?.root && (
          <code title={selected.physical_cwd}>
            {abbreviateHomePath(selected.physical_cwd, homePath)}
          </code>
        )}
      {error && <Problem error={error} />}
      {initial && <div role="alert">{initial}</div>}
      {data && (
        <>
          {data.root !== visiblePath && (
            <code title={data.root}>{abbreviateHomePath(data.root, homePath)}</code>
          )}
          {selected?.shared && <div>Shared worktree · Includes changes by others.</div>}
          {data.restricted && <div>Restricted paths omitted by host policy.</div>}
          {!data.files.length && !data.restricted && <div>No local changes.</div>}
          {[...dirs].map(([dir, files]) => (
            <details open key={dir}>
              <DisclosureSummary>
                {dir}
                {files.length > 1 && <span className="sf-count">{files.length}</span>}
              </DisclosureSummary>
              {files.map((file) => (
                <button
                  key={file.path}
                  type="button"
                  className="sf-file-row"
                  aria-current={review.path === file.path && review.root === data.root}
                  title={[file.original, file.path].filter(Boolean).join(' → ')}
                  onClick={() => open(data.root, file.path)}
                >
                  <span>{file.path.slice(file.path.lastIndexOf('/') + 1)}</span>
                  <Layers file={file} />
                  {file.preview !== 'text' && <small>{previews[file.preview]}</small>}
                </button>
              ))}
            </details>
          ))}
        </>
      )}
      {other.length > 0 && (
        <>
          <h4>Other worktrees</h4>
          {other}
        </>
      )}
      {removed.length > 0 && (
        <details className="sf-removed-worktrees">
          <DisclosureSummary>
            Removed worktrees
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
  review,
  checkout,
  theme,
  back,
}: Props & { task: string; theme: ThemeMode; back?: () => void }) {
  const { path, root } = review;
  const basenameStart = (path?.lastIndexOf('/') ?? -1) + 1;
  const { data, error, refetch } = checkout;
  const files = data?.files ?? [];
  const index = files.findIndex((file) => file.path === path);
  const valid = !error && !!data && root === data.root && index >= 0;
  const branch = valid ? data.branch || detachedBranchLabel : undefined;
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
        onBack={back}
        heading={
          <>
            <strong title={`${root}/${path}`}>
              {!!basenameStart && (
                <span className="sf-diff-directory">{path?.slice(0, basenameStart)}</span>
              )}
              <span className="sf-diff-filename">{path?.slice(basenameStart)}</span>
            </strong>
            {branch && (
              <span className="sf-pill sf-diff-branch" title={branch}>
                {branch}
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
