import { useLocation, useNavigate } from 'react-router';
import type { DiffOptions } from '../api/client';
import type { FileRequest, FileTarget } from './sourceFiles';

/** URL keys owned by a single-file diff. */
const diffParams = ['diff', 'root', 'layer', 'base', 'commit'];

// Generic return target when a response cannot identify the original checkout.
const unknownRootLabel = 'chat checkout';

/** Names the root checkout for return navigation, including detached and non-Git roots. */
export function rootCheckoutLabel(branch?: string, path?: string) {
  return branch || path?.split('/').filter(Boolean).at(-1) || path || unknownRootLabel;
}

/** Builds the chat route without review state. */
export function taskPath(id: string) {
  return `/tasks/${encodeURIComponent(id)}`;
}

/** Right inspector views, independent of the active review and source links. */
type InspectorTab = 'activity' | 'changes' | 'files' | 'terminal';

/** Defaults missing or unsupported panel values to Activity. */
function inspectorTab(query: URLSearchParams): InspectorTab {
  const requested = query.get('panel');
  return requested === 'changes' || requested === 'files' || requested === 'terminal'
    ? requested
    : 'activity';
}

/** Carries the Inspector tab across chat selections without chat-specific review state. */
export function taskDestination(id: string, search: string) {
  const panel = inspectorTab(new URLSearchParams(search));
  return panel === 'activity' ? taskPath(id) : `${taskPath(id)}?panel=${panel}`;
}

// Only semantic opens push. The depth records how far back the original
// task is, so dismissing a nested review never traps Back at a direct URL.
export function useReview(task?: string, session?: string) {
  const location = useLocation();
  const navigate = useNavigate();
  const query = new URLSearchParams(location.search);
  const panel = inspectorTab(query);
  const worktree = query.get('worktree') || undefined;
  const base = task ? taskPath(task) : '/';
  const inspector = () => {
    const params = new URLSearchParams();
    if (panel !== 'activity') params.set('panel', panel);
    if (panel === 'changes' && worktree) params.set('worktree', worktree);
    return params;
  };
  const depth: number = location.state?.reviewDepth ?? 0;
  const fileDepth: number = location.state?.fileDepth ?? 0;
  const path = query.get('diff');
  const root = query.get('root');
  const files = query.getAll('file');
  const layer = query.get('layer');
  const diffLayer =
    layer === 'staged' ||
    layer === 'unstaged' ||
    layer === 'committed' ||
    layer === 'commit' ||
    layer === 'local'
      ? layer
      : undefined;
  const diffBase = query.get('base') || undefined;
  const diffCommit = query.get('commit') || undefined;
  function visit(
    pathname: string,
    params: URLSearchParams,
    replace = false,
    level = replace ? depth : depth + 1,
    fileLevel = 0,
  ) {
    void navigate(
      { pathname, search: params.toString() },
      { replace, state: { reviewDepth: level, fileDepth: fileLevel } },
    );
  }
  function select(target: string) {
    if (session === target && !path) return;
    visit(`${task ? base : ''}/sessions/${encodeURIComponent(target)}`, inspector());
  }
  function tab(next: InspectorTab) {
    // Terminal follows the viewed branch without adding another step to its Back history.
    if (session && next === 'terminal') {
      if (next === panel && !query.has('diff') && !query.has('root')) return;
      query.set('panel', next);
      query.delete('diff');
      query.delete('root');
      visit(location.pathname, query, true, depth, fileDepth);
      return;
    }
    if (!session && !path && next === panel) return;
    const params = new URLSearchParams();
    if (next !== 'activity') params.set('panel', next);
    if (next === 'changes' && worktree) params.set('worktree', worktree);
    visit(base, params, false, 0);
  }
  function selectWorktree(target?: string) {
    if (!session && !path && panel === 'changes' && worktree === target) return;
    const params = new URLSearchParams({ panel: 'changes' });
    if (target) params.set('worktree', target);
    visit(base, params, false, 0);
  }
  function diff(checkout: string, file: string, scope?: DiffOptions) {
    const params = new URLSearchParams({ panel: 'changes', root: checkout, diff: file });
    if (scope?.layer && scope.layer !== 'local') params.set('layer', scope.layer);
    if (scope?.base) params.set('base', scope.base);
    if (scope?.commit) params.set('commit', scope.commit);
    if (worktree) params.set('worktree', worktree);
    visit(base, params, !!path && root === checkout);
  }
  function openFile(request: FileRequest) {
    const params = new URLSearchParams(query);
    const source = request.sourceRef;
    for (const key of ['arg', 'item', 'slot', ...diffParams]) params.delete(key);
    params.set('source', String(source.cursor));
    params.set('file', source.rawTarget);
    if (source.kind === 'task') params.set('item', source.item);
    else if (source.slot !== 0) params.set('slot', String(source.slot));
    if (source.argKey !== undefined) params.set('arg', source.argKey);
    visit(location.pathname, params, false, depth + 1, 1);
  }
  function nestedFile(target: FileTarget) {
    if (!target.rawTarget) return;
    const params = new URLSearchParams(query);
    params.append('file', target.rawTarget);
    visit(location.pathname, params, false, depth + 1, fileDepth + 1);
  }
  function close() {
    if (depth) void navigate(-depth);
    else visit(base, inspector(), true, 0);
  }
  function back() {
    if (depth) {
      void navigate(-1);
      return;
    }
    const params = new URLSearchParams(query);
    if (files.length) {
      params.delete('file');
      for (const file of files.slice(0, -1)) params.append('file', file);
      if (files.length === 1)
        for (const key of ['arg', 'item', 'source', 'slot']) params.delete(key);
    } else if (path) {
      for (const key of diffParams) params.delete(key);
    } else return close();
    visit(location.pathname, params, true, 0);
  }
  function closeFiles() {
    // A cold URL can supply files that were never pushed into this tab's history.
    if (fileDepth && fileDepth >= files.length) void navigate(-fileDepth);
    else visit(location.pathname, inspector(), true, 0);
  }
  function closeDiff() {
    if (depth && path) {
      void navigate(-1);
      return;
    }
    const params = new URLSearchParams(query);
    for (const key of diffParams) params.delete(key);
    visit(location.pathname, params, true, 0);
  }
  return {
    panel,
    worktree,
    inTask: location.pathname.startsWith('/tasks/'),
    root,
    path,
    diffLayer: diffLayer as DiffOptions['layer'],
    diffBase,
    diffCommit,
    select,
    selectWorktree,
    tab,
    diff,
    closeDiff,
    back,
    close,
    files,
    openFile,
    nestedFile,
    closeFiles,
    query,
  };
}

/** Current review route and navigation actions. */
export type Review = ReturnType<typeof useReview>;
