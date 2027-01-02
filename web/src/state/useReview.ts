import { useMemo } from 'react';
import { useLocation, useNavigate } from 'react-router';
import type { DiffOptions } from '../api/client';
import { formatLineHash } from '../api/lineHash';
import type { ReviewSelection } from '../components/changes/reviewPair';
import type { CodeLocation } from '../components/codenav/types';
import { worktreePathParam } from './diffRoute';
import { useNavigationHistory } from './NavigationHistoryContext';
import {
  buildWorkbenchSearch,
  parseCheckoutSelection,
  parseWorkbenchInspection,
  type WorkbenchInspection,
} from './navigationHistory';
import type { EntryPosition } from './navigationPositions';
import type { FileLinkTarget, FileRequest } from './sourceFiles';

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

/** An explicit task override, independent of the current transcript. */
export type TaskSelection = Exclude<
  ReturnType<typeof parseCheckoutSelection>,
  undefined | { kind: 'id' }
>;
/** Project selection defaults to main. */
export interface ProjectSelection {
  /** Registered checkout. */ worktreeId?: string;
  /** Linked physical checkout. */ worktreePath?: string;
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
  settings?: {
    /** Same-project checkout. */ checkout?: string;
    /** Physical checkout. */ worktreePath?: string;
  },
) {
  const panel = compatiblePanel(new URLSearchParams(search).get('panel'), project);
  const params = new URLSearchParams();
  if (panel) params.set('panel', panel);
  if (settings?.checkout) params.set('checkout', settings.checkout);
  else if (settings?.worktreePath) params.set(worktreePathParam, settings.worktreePath);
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

/** Route-backed workspace preferences and chronological inspection actions. */
export function useReview(task?: string, session?: string, project?: ProjectRoute) {
  const location = useLocation();
  const navigate = useNavigate();
  const history = useNavigationHistory();
  const projectKey = project?.projectKey;
  const projectGit = project?.isGit;
  return useMemo(
    () =>
      createReviewRoute(
        location,
        navigate,
        history,
        task,
        session,
        projectKey === undefined
          ? undefined
          : {
              projectKey,
              isGit: projectGit === true,
            },
      ),
    [location, navigate, history, task, session, projectKey, projectGit],
  );
}

/** Derives inspection state and navigation actions from one router location. */
function createReviewRoute(
  location: ReturnType<typeof useLocation>,
  navigate: ReturnType<typeof useNavigate>,
  history: ReturnType<typeof useNavigationHistory>,
  task?: string,
  session?: string,
  project?: ProjectRoute,
) {
  const query = new URLSearchParams(location.search);
  const explicitPanel = compatiblePanel(query.get('panel'), project);
  const panel = explicitPanel ?? defaultPanel(project);
  const selected = parseCheckoutSelection(location.pathname, query);
  const explicitSelection = !project && selected?.kind !== 'id' ? selected : undefined;
  const worktree = explicitSelection?.kind === 'session' ? explicitSelection.sessionId : undefined;
  const checkout = selected?.kind === 'id' ? selected.worktreeId : undefined;
  const worktreePath = selected?.kind === 'path' ? selected.worktreePath : undefined;
  const base = project ? projectPath(project.projectKey) : task ? taskPath(task) : '/';
  const inspector = (includeSelection = true, detail = !!session) => {
    const params = new URLSearchParams();
    if (explicitPanel && explicitPanel !== 'activity') params.set('panel', explicitPanel);
    const projectTab = project && query.get('tab');
    if (projectTab) params.set('tab', projectTab);
    if (!includeSelection) return params;
    if (worktree) params.set('worktree', worktree);
    if (worktreePath) params.set(worktreePathParam, worktreePath);
    if (detail && explicitSelection?.kind === 'root') params.set('checkout', 'root');
    if (checkout) params.set('checkout', checkout);
    return params;
  };
  const inspection = parseWorkbenchInspection(location);
  const files = inspection?.kind === 'link' ? inspection.files : [];
  const diffSelection = inspection?.kind === 'diff' ? inspection.selection : undefined;
  const anchors = () => history.getLiveWorkbenchAnchors(task ? taskPath(task) : undefined);
  const { pathname, search } = location;
  function visit(
    pathname: string,
    params: URLSearchParams | string,
    replace = false,
    run?: () => void,
  ) {
    const state = replace ? history.buildSemanticReplaceState() : history.buildPushState();
    if (run)
      history.stageCommand({
        action: replace ? 'REPLACE' : 'PUSH',
        targetVisitId: state.nav.visitId,
        run,
      });
    void navigate({ pathname, search: params.toString() }, { state, replace });
  }
  function select(target: string, run?: () => void) {
    if (session === target && !inspection) return;
    visit(`${task ? base : ''}/sessions/${encodeURIComponent(target)}`, inspector(), false, run);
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
        state: history.buildPreferenceReplaceState(location),
      },
    );
  }
  function selectTaskCheckout(next: TaskSelection, replace = false, run?: () => void) {
    const params = inspector(false);
    if (next.kind === 'session') params.set('worktree', next.sessionId);
    else if (next.kind === 'path') params.set(worktreePathParam, next.worktreePath);
    else if (session) params.set('checkout', 'root');
    visit(pathname, params, replace, run);
  }
  function selectProjectCheckout(next: ProjectSelection, replace = false, run?: () => void) {
    if (!project) return;
    const params = inspector(false);
    if (next.worktreeId) params.set('checkout', next.worktreeId);
    else if (next.worktreePath) params.set(worktreePathParam, next.worktreePath);
    visit(pathname, params, replace, run);
  }
  function diff(root: string, path: string, scope?: DiffOptions, run?: () => void) {
    visit(
      pathname,
      buildWorkbenchSearch(search, {
        kind: 'diff',
        selection: { root, path, ...scope, layer: scope?.layer ?? 'local' },
      }),
      false,
      run,
    );
  }
  function openBrowserFile(
    scope: 'project' | 'host',
    path: string,
    options?: {
      /** Optional destination inspector. */ panel?: 'files';
      /** Apply tree changes only upon arrival. */ onCommit?: () => void;
    },
  ) {
    const params = new URLSearchParams(
      buildWorkbenchSearch(search, { kind: 'browser', scope, path }),
    );
    if (options?.panel) params.set('panel', options.panel);
    visit(pathname, params, false, options?.onCommit);
  }
  function openFile({ sourceRef: s }: FileRequest, run?: () => void) {
    visit(
      pathname,
      buildWorkbenchSearch(search, {
        kind: 'link',
        source: String(s.cursor),
        item: s.kind === 'task' ? s.item : undefined,
        slot: s.kind === 'session' && s.slot ? String(s.slot) : undefined,
        arg: s.argKey,
        files: [s.rawTarget],
      }),
      false,
      run,
    );
  }
  function nestedFile({ sameDocument, rawTarget, token, lineStart, lineEnd }: FileLinkTarget) {
    if (!sameDocument && inspection?.kind === 'link' && rawTarget) {
      visit(
        pathname,
        buildWorkbenchSearch(search, { ...inspection, files: [...files, rawTarget] }),
      );
      return;
    }
    const hash = formatLineHash({ lineStart, lineEnd });
    const state = history.buildPushState(
      lineStart ? { kind: 'lines', lineStart, lineEnd } : undefined,
    );
    void navigate(
      {
        pathname,
        search: sameDocument
          ? search
          : buildWorkbenchSearch(search, { kind: 'grant', token, lineStart, lineEnd }),
        hash,
      },
      { state },
    );
  }
  function jumpSymbol(destination: CodeLocation, snapshot: EntryPosition) {
    const state = history.stageSymbolJump(destination, snapshot);
    void navigate(
      {
        pathname,
        search: destination.same_file
          ? search
          : buildWorkbenchSearch(search, { kind: 'grant', token: destination.token }),
      },
      { state },
    );
  }
  function hosted(pair: ReviewSelection): WorkbenchInspection {
    return {
      kind: 'hosted',
      root: pair.root,
      remote: pair.remote,
      sourceBranch: pair.source_branch,
      targetBranch: pair.target_branch,
    };
  }
  function openHostedReview(pair: ReviewSelection) {
    visit(pathname, buildWorkbenchSearch(search, hosted(pair)));
  }
  function updateHostedPair(pair: ReviewSelection) {
    void navigate(
      { pathname, search: buildWorkbenchSearch(search, hosted(pair)) },
      { replace: true, state: history.buildPreferenceReplaceState(location) },
    );
  }
  function replaceToBase() {
    visit(base, inspector(true, false), true);
  }
  function backToParent() {
    if (inspection?.kind === 'link' && files.length > 1)
      visit(
        pathname,
        buildWorkbenchSearch(search, { ...inspection, files: files.slice(0, -1) }),
        true,
      );
    else if (inspection) visit(pathname, inspector(), true);
    else if (session) replaceToBase();
  }
  function closeToRoot() {
    const { rootClosePopOffset, canStepBack } = anchors();
    if (rootClosePopOffset !== null) void navigate(-rootClosePopOffset);
    else visit(base, inspector(true, false), !canStepBack);
  }
  function closeInspection(run?: () => void) {
    const { basePopOffset, canStepBack } = anchors();
    if (basePopOffset === null) return visit(pathname, inspector(), !canStepBack, run);
    const { entries, cursor } = history.trail;
    const targetVisitId = entries[cursor - basePopOffset]?.visitId;
    if (run && targetVisitId) history.stageCommand({ targetVisitId, action: 'POP', run });
    void navigate(-basePopOffset);
  }
  return {
    inspection,
    panel,
    checkout,
    selectProjectCheckout,
    projectSelection: { worktreeId: checkout, worktreePath: project ? worktreePath : undefined },
    diffSelection,
    diffBase: diffSelection?.base,
    select,
    selectTaskCheckout,
    explicitSelection,
    tab,
    diff,
    historyActions: {
      back: history.controls.back ?? (inspection || session ? backToParent : undefined),
      forward: history.controls.forward,
    },
    closeToRoot,
    closeInspection,
    openFile,
    openBrowserFile,
    nestedFile,
    jumpSymbol,
    openHostedReview,
    updateHostedPair,
  };
}

/** Current review route and navigation actions. */
export type Review = ReturnType<typeof useReview>;
