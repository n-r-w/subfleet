import { useMemo } from 'react';
import { useLocation, useNavigate } from 'react-router';
import type { DiffOptions } from '../api/client';
import { workbenchDiffSelection } from './diffRoute';
import type { FileRequest, FileTarget } from './sourceFiles';

/** URL keys owned by a single-file diff. */
const diffParams = ['diff', 'root', 'layer', 'base', 'commit'];

/** Transcript-link selector and source row parameters. */
const fileParams = ['file', 'source', 'item', 'slot', 'arg'];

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
type InspectorTab = 'activity' | ProjectInspectorTab;

/** Inspector tabs that can operate without a chat. */
export type ProjectInspectorTab = 'changes' | 'files' | 'terminal';

/** Reads the linked checkout selector independently of Git capabilities. */
export function projectCheckout(query: URLSearchParams) {
  return query.get('checkout') || undefined;
}

/** Project routing context once its checkout capabilities are known. */
interface ProjectRoute {
  /** Immutable project identity. */
  projectKey: string;
  /** Whether the project offers Changes. */
  isGit: boolean;
}

/** Carries compatible Inspector state onto a different project. */
export function projectDestination(
  project: ProjectRoute,
  search: string,
  settings?: { /** Same-project checkout. */ checkout?: string },
) {
  const panel = compatiblePanel(new URLSearchParams(search).get('panel'), project);
  const params = new URLSearchParams();
  if (panel) params.set('panel', panel);
  if (settings?.checkout) params.set('checkout', settings.checkout);
  if (settings) params.set('tab', 'general');
  return `${projectPath(project.projectKey)}${params.size ? `?${params}` : ''}`;
}

/** Builds a project route without an open preview. */
function projectPath(key: string) {
  return `/projects/${encodeURIComponent(key)}`;
}

/** Default Inspector tab when the URL has no compatible selection. */
function defaultPanel(project?: ProjectRoute): InspectorTab {
  return project ? (project.isGit ? 'changes' : 'files') : 'activity';
}

/** Keeps explicitly requested tabs only where that Inspector offers them. */
function compatiblePanel(
  requested: string | null,
  project?: ProjectRoute,
): InspectorTab | undefined {
  return requested === 'files' ||
    requested === 'terminal' ||
    (requested === 'activity' && !project) ||
    (requested === 'changes' && (!project || project.isGit))
    ? requested
    : undefined;
}

/** Carries the Inspector tab across chat selections without chat-specific review state. */
export function taskDestination(id: string, search: string) {
  const panel = compatiblePanel(new URLSearchParams(search).get('panel'));
  return panel && panel !== 'activity' ? `${taskPath(id)}?panel=${panel}` : taskPath(id);
}

// Only semantic opens push. The depth records how far back the original
// task is, so dismissing a nested review never traps Back at a direct URL.
export function useReview(task?: string, session?: string, project?: ProjectRoute) {
  const location = useLocation();
  const navigate = useNavigate();
  const projectKey = project?.projectKey;
  const projectGit = project?.isGit;
  return useMemo(
    () =>
      createReviewRoute(
        location,
        navigate,
        task,
        session,
        projectKey === undefined
          ? undefined
          : {
              projectKey,
              isGit: projectGit === true,
            },
      ),
    [location, navigate, task, session, projectKey, projectGit],
  );
}

/** Derives inspection state and navigation actions from one router location. */
function createReviewRoute(
  location: ReturnType<typeof useLocation>,
  navigate: ReturnType<typeof useNavigate>,
  task?: string,
  session?: string,
  project?: ProjectRoute,
) {
  const query = new URLSearchParams(location.search);
  const explicitPanel = compatiblePanel(query.get('panel'), project);
  const panel = explicitPanel ?? defaultPanel(project);
  const worktree = project ? undefined : query.get('worktree') || undefined;
  const checkout = project ? projectCheckout(query) : undefined;
  const base = project ? projectPath(project.projectKey) : task ? taskPath(task) : '/';
  const inspector = (tab = explicitPanel) => {
    const params = new URLSearchParams();
    if (tab && tab !== 'activity') params.set('panel', tab);
    if (worktree) params.set('worktree', worktree);
    const projectTab = project && query.get('tab');
    if (projectTab) params.set('tab', projectTab);
    if (checkout) params.set('checkout', checkout);
    return params;
  };
  const depth: number = location.state?.reviewDepth ?? 0;
  const fileDepth: number = location.state?.fileDepth ?? 0;
  const path = query.get('diff');
  const files = project ? [] : query.getAll('file');
  const diffBase = query.get('base') || undefined;
  const diffCommit = query.get('commit') || undefined;
  const diffSelection = workbenchDiffSelection(
    query.get('root'),
    path,
    query.get('layer'),
    diffBase,
    diffCommit,
  );
  function visit(
    pathname: string,
    params: URLSearchParams,
    replace = false,
    // A cold session URL has no parent entry to pop back to.
    level = replace ? depth : depth ? depth + 1 : 0,
    fileLevel = 0,
  ) {
    void navigate(
      { pathname, search: params.toString() },
      { replace, state: { reviewDepth: level, fileDepth: fileLevel } },
    );
  }
  function select(target: string) {
    if (session === target && !path) return;
    // A replaced inspection is reachable through browser history, not as the subagent's parent.
    const hasParent = depth > 0 || (!session && !path && !files.length);
    visit(
      `${task ? base : ''}/sessions/${encodeURIComponent(target)}`,
      inspector(),
      false,
      hasParent ? depth + 1 : 0,
    );
  }
  function tab(next: InspectorTab) {
    const persisted = next === 'activity' ? undefined : next;
    // Persist an explicit project tab even if it matches a provisional default before metadata loads.
    if ((next === panel && explicitPanel === persisted) || !compatiblePanel(next, project)) return;
    const params = new URLSearchParams(query);
    if (next === 'activity') params.delete('panel');
    else params.set('panel', next);
    void navigate(
      { pathname: location.pathname, search: params.toString(), hash: location.hash },
      {
        replace: true,
        state: location.state,
      },
    );
  }
  function selectWorktree(target?: string) {
    if (!session && !path && panel === 'changes' && worktree === target) return;
    const params = new URLSearchParams({ panel: 'changes' });
    if (target) params.set('worktree', target);
    visit(base, params, false, 0);
  }
  function selectCheckout(id?: string, replace = false) {
    if (!project || id === checkout) return;
    const params = inspector();
    if (id) params.set('checkout', id);
    else params.delete('checkout');
    visit(base, params, replace, 0);
  }
  function diff(directory: string, file: string, scope?: DiffOptions) {
    const params = inspector();
    params.set('root', directory);
    params.set('diff', file);
    if (scope?.layer && scope.layer !== 'local') params.set('layer', scope.layer);
    if (scope?.base) params.set('base', scope.base);
    if (scope?.commit) params.set('commit', scope.commit);
    visit(location.pathname, params, !!path || files.length > 0);
  }
  function openFile(request: FileRequest) {
    const params = new URLSearchParams(query);
    const source = request.sourceRef;
    for (const key of [...fileParams, ...diffParams]) params.delete(key);
    params.set('source', String(source.cursor));
    params.set('file', source.rawTarget);
    if (source.kind === 'task') params.set('item', source.item);
    else if (source.slot !== 0) params.set('slot', String(source.slot));
    if (source.argKey !== undefined) params.set('arg', source.argKey);
    const replace = !!path || files.length > 0;
    visit(location.pathname, params, replace, undefined, replace ? 0 : 1);
  }
  function nestedFile(target: FileTarget) {
    if (!target.rawTarget || files.at(-1) === target.rawTarget) return;
    const params = new URLSearchParams(query);
    params.append('file', target.rawTarget);
    visit(location.pathname, params, false, undefined, fileDepth + 1);
  }
  function close() {
    if (depth) void navigate(-depth);
    else visit(base, inspector(), true, 0);
  }
  function back() {
    if (!files.length) return close();
    if (files.length === 1) return closeFiles();
    if (fileDepth) {
      void navigate(-1);
      return;
    }
    const params = new URLSearchParams(query);
    params.delete('file');
    for (const file of files.slice(0, -1)) params.append('file', file);
    visit(location.pathname, params, true);
  }
  function closeFiles() {
    // A cold URL can supply files that were never pushed into this tab's history.
    if (fileDepth && fileDepth >= files.length) void navigate(-fileDepth);
    else visit(location.pathname, inspector(), true);
  }
  function closeDiff(nextPanel?: 'files') {
    const params = new URLSearchParams(query);
    for (const key of diffParams) params.delete(key);
    if (nextPanel) params.set('panel', nextPanel);
    visit(location.pathname, params, true);
  }
  function clearInspection() {
    if (!path && !files.length) return;
    visit(location.pathname, inspector());
  }
  return {
    panel,
    worktree,
    checkout,
    selectCheckout,
    inTask: location.pathname.startsWith('/tasks/'),
    path,
    diffSelection,
    diffBase,
    diffCommit,
    select,
    selectWorktree,
    tab,
    diff,
    closeDiff,
    clearInspection,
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
