import { useQueryClient } from '@tanstack/react-query';
import { App as AntApp, Button } from 'antd';
import {
  createElement,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useLocation, useNavigate } from 'react-router';
import {
  ApiError,
  archiveProject,
  archiveTask,
  deleteProject,
  deleteTask,
  emptyArchive,
  fetchProjectSummary,
  removeManagedWorktree,
  restoreProject,
  restoreTask,
  WorkspaceApiError,
} from '../../api/client';
import type {
  ActiveWorkConflict,
  ProjectDeleteScope,
  ProjectSummary,
  TaskCard,
  WorktreeRemoveOptions,
} from '../../api/types';
import { useDirtyGuard } from '../../state/DirtyGuardContext';
import { useNavigationHistory } from '../../state/NavigationHistoryContext';
import { parseWorkbenchInspection } from '../../state/navigationHistory';
import { taskPath } from '../../state/useReview';
import type { useChatList } from './useChatList';

// The project shape shared by sidebar rows and authoritative project summaries.
export type LifecycleProject = TaskCard['project'];

/** Authoritative lifecycle counts shared by the menu and delete preview. */
export function projectSummaryQuery(key: string) {
  return { queryKey: ['projectSummary', key], queryFn: () => fetchProjectSummary(key) };
}

/** Explains how to unblock deletion without changing files on disk here. */
export function managedWorktreesBlock(count: number) {
  return `Remove ${count} managed ${count === 1 ? 'worktree' : 'worktrees'} in Project settings → Worktrees first.`;
}

/** Registered managed worktree eligible for removal alongside its last chat. */
export interface RemovableWorktree {
  /** Immutable registered worktree identifier. */
  id: string;
  /** Canonical directory path on disk. */
  path: string;
  /** Live branch label, when attached. */
  branch?: string;
}

/** Returns the managed worktree when deleting this chat leaves zero chats in it. */
export function taskRemovableWorktree(task: TaskCard): RemovableWorktree | undefined {
  const tree = task.worktree;
  if (!tree?.is_linked || tree.ownership !== 'managed' || !tree.id || tree.removed)
    return undefined;
  if (tree.chat_count !== 1) return undefined;
  return { id: tree.id, path: tree.path, branch: tree.branch };
}

/** Whether permanent deletion of this chat should offer managed worktree removal. */
export function canOfferWorktreeRemoval(task: TaskCard): boolean {
  return !!taskRemovableWorktree(task);
}

// Work counts shared by the authoritative preview and the conflict response.
type WorkCounts = Omit<ActiveWorkConflict, 'error'>;

/** Immutable scope snapshot captured when opening the Empty archive confirmation. */
interface EmptyArchiveScope {
  /** Number of archived chats advertised for the confirmed scope. */
  count: number;
  /** Active project group tokens at confirmation time (empty for unscoped global emptying). */
  groups: string[];
  /** Full human-readable group list displayed in confirmation copy. */
  fullScopeLabel: string;
  /** Server-provided archive snapshot fingerprint verified before deletion. */
  fingerprint?: string;
}

/** Active workspace owner identity used to decide whether a deletion invalidates open editors. */
interface ActiveOwnerContext {
  /** Selected root task ID, if resolved. */
  selected?: string;
  /** Whether the current route is a task or session route even before the root ID resolves. */
  onTaskRoute?: boolean;
  /** Project key of the active task, if known. */
  project?: string;
  /** Active /projects/:projectKey route key when inspecting a project workspace. */
  routeProjectKey?: string;
  /** Selected linked worktree ID when inspecting a project checkout on /projects/:projectKey. */
  selectedWorktreeId?: string;
  /** Selected physical checkout for path-based aliases. */ selectedWorktreePath?: string;
  /** Confirmed archive status of the active task, or undefined while unknown. */
  archived?: boolean;
}

/** Stable lifecycle confirmation kinds that permanently remove workspace owners. */
const PERMANENT_DELETE_KIND = {
  /** Permanent deletion of a single chat history and optional managed worktree. */
  deleteTask: 'deleteTask',
  /** Permanent deletion of a project or its archived chat histories. */
  deleteProject: 'deleteProject',
  /** Permanent removal of all archived chats in the confirmed scope. */
  empty: 'empty',
} as const;

/** Permanent deletion actions whose execution can invalidate mounted file or diff editors. */
type PermanentDeleteAction =
  | {
      /** Permanent deletion of a single chat history and optional managed worktree. */
      kind: typeof PERMANENT_DELETE_KIND.deleteTask;
      /** Task card targeted for permanent deletion. */
      task: TaskCard;
    }
  | {
      /** Permanent deletion of a project or its archived chat histories. */
      kind: typeof PERMANENT_DELETE_KIND.deleteProject;
      /** Authoritative project summary captured when opening confirmation. */
      summary: ProjectSummary;
      /** Whether deletion targets all project history or archived chats only. */
      scope: ProjectDeleteScope;
    }
  | {
      /** Permanent removal of all archived chats in the confirmed scope. */
      kind: typeof PERMANENT_DELETE_KIND.empty;
    };

/** Reports whether a lifecycle confirmation performs permanent deletion. */
function isPermanentDelete(
  action: LifecycleConfirmation,
): action is LifecycleConfirmation & PermanentDeleteAction {
  return (
    action.kind === PERMANENT_DELETE_KIND.deleteTask ||
    action.kind === PERMANENT_DELETE_KIND.deleteProject ||
    action.kind === PERMANENT_DELETE_KIND.empty
  );
}

/** Reports whether removing a managed worktree invalidates the currently inspected project checkout. */
function removesActiveWorktree(
  projectKey: string,
  worktreeId: string,
  worktreePath: string,
  owner: ActiveOwnerContext,
): boolean {
  return (
    Boolean(owner.routeProjectKey) &&
    owner.routeProjectKey === projectKey &&
    (owner.selectedWorktreeId === worktreeId || owner.selectedWorktreePath === worktreePath)
  );
}

/**
 * Reports whether permanently deleting the target can affect the currently active workspace owner.
 * Skips provably disjoint targets while staying conservative whenever owner identity or archive status is unknown.
 */
function affectsActiveOwner(
  action: PermanentDeleteAction,
  owner: ActiveOwnerContext,
  worktreeOptions?: WorktreeRemoveOptions,
): boolean {
  switch (action.kind) {
    case PERMANENT_DELETE_KIND.deleteTask: {
      if (owner.routeProjectKey) {
        if (!worktreeOptions) return false;
        const worktree = taskRemovableWorktree(action.task);
        return Boolean(
          worktree &&
            removesActiveWorktree(action.task.project.key, worktree.id, worktree.path, owner),
        );
      }
      if (owner.selected) return owner.selected === action.task.id;
      return Boolean(owner.onTaskRoute);
    }
    case PERMANENT_DELETE_KIND.deleteProject: {
      const targetKey = action.summary.project.key;
      if (owner.routeProjectKey) {
        return action.scope === 'all' && owner.routeProjectKey === targetKey;
      }
      if (!owner.selected && !owner.onTaskRoute) return false;
      if (owner.project !== undefined && owner.project !== targetKey) return false;
      if (action.scope === 'archived') return owner.archived !== false;
      return true;
    }
    case PERMANENT_DELETE_KIND.empty:
      if (owner.routeProjectKey) return false;
      if (!owner.selected && !owner.onTaskRoute) return false;
      return owner.archived !== false;
  }
}

// What a confirmation authorizes and what its preview can say about the scope.
export type LifecycleConfirmation =
  | {
      kind: 'archiveTask' | typeof PERMANENT_DELETE_KIND.deleteTask;
      task: TaskCard;
      counts?: WorkCounts;
    }
  | {
      kind: 'archiveProject' | typeof PERMANENT_DELETE_KIND.deleteProject;
      summary: ProjectSummary;
      scope: ProjectDeleteScope;
      counts: WorkCounts;
    }
  | ({
      /** Permanent removal of all archived chats in the confirmed scope. */
      kind: typeof PERMANENT_DELETE_KIND.empty;
      /** Committed global group scope key captured when opening confirmation. */
      scopeKey?: string;
    } & EmptyArchiveScope)
  | {
      kind: 'worktreeRemovalFailed';
      task: TaskCard;
      worktree: RemovableWorktree;
      error: unknown;
      options: WorktreeRemoveOptions;
      attempt: number;
    }
  | {
      kind: 'worktreeBranchWarning';
      task: TaskCard;
      worktree: RemovableWorktree;
      branchDeleted: boolean;
      error: string;
    };

/** An empty-project confirmation cannot authorize permanent deletion of chat history. */
export function requiresEmptyProject(action: LifecycleConfirmation) {
  return (
    action.kind === 'deleteProject' &&
    action.scope === 'all' &&
    action.summary.active_count === 0 &&
    action.summary.archived_count === 0
  );
}

// The shell's lifecycle controls, shared by menus that can unmount on refresh.
export type TaskLifecycle = ReturnType<typeof useTaskLifecycle>;

// A rendered sidebar and selection at the moment before mutation invalidation.
export type SidebarView = {
  /** Selected root task, including while inspecting a descendant. */
  selected?: string;
  /** Project of a selected task that may be filtered out or collapsed. */
  project?: string;
  /** Only rows actually rendered, in visual order. */
  rows: TaskCard[];
};

// Prefer the closest surviving row in the same project, breaking ties forward.
function neighbor(view: SidebarView, available: (id: string) => boolean) {
  const index = view.rows.findIndex(({ id }) => id === view.selected);
  const project = view.rows[index]?.project.key ?? view.project;
  let nearest: TaskCard | undefined;
  let sameProject: TaskCard | undefined;
  for (let distance = index < 0 ? 1 : 0; distance <= view.rows.length; distance++) {
    for (const candidate of [view.rows[index + distance], view.rows[index - distance]]) {
      if (!candidate || candidate.id === view.selected || !available(candidate.id)) continue;
      nearest ??= candidate;
      if (candidate.project.key === project) sameProject ??= candidate;
    }
    if (sameProject) break;
  }
  return sameProject ?? nearest;
}

// A card signals activity, but its working status cannot distinguish chat execution from subagents.
export function itemHasActiveWork(task: TaskCard) {
  return !task.archived && (task.status === 'working' || task.waiting || task.active_count > 0);
}

// Exclusion conflicts can carry zero counters without requiring a stop.
function hasWork(counts: WorkCounts) {
  return (
    counts.running_chats > 0 || counts.active_subagents > 0 || counts.external_active_sessions > 0
  );
}

// A live conflict supersedes the earlier item or project preview.
export function requiresStop(action: LifecycleConfirmation) {
  if (
    action.kind === 'empty' ||
    action.kind === 'worktreeRemovalFailed' ||
    action.kind === 'worktreeBranchWarning'
  )
    return false;
  if (action.counts) return hasWork(action.counts);
  return 'task' in action && itemHasActiveWork(action.task);
}

// Owns lifecycle operation state and activation; storage and cache eviction stay at the shell.
export function useTaskLifecycle({
  chatList,
  selected,
  onTaskRoute,
  project,
  routeProjectKey,
  selectedWorktreeId,
  selectedWorktreePath,
  archived,
  projectGroupScopeKey,
  dismiss,
  reconcileDeleted,
  reconcileProjectDeleted,
  onWorkspaceChanged,
}: {
  chatList: ReturnType<typeof useChatList>;
  selected?: string;
  /** Whether the active route targets a task or session even before its root task ID resolves. */
  onTaskRoute?: boolean;
  project?: string;
  /** Active /projects/:projectKey route parameter when inspecting a project workspace. */
  routeProjectKey?: string;
  /** Selected linked worktree ID when inspecting a project checkout on /projects/:projectKey. */
  selectedWorktreeId?: string;
  /** Selected physical checkout for path-based aliases. */ selectedWorktreePath?: string;
  archived?: boolean;
  /** Canonical active global group scope key; changing it cancels any open Empty archive dialog. */
  projectGroupScopeKey?: string;
  dismiss: () => void;
  reconcileDeleted: (ids: string[], previous?: SidebarView) => void;
  /** Refreshes project/navigation state even when there were no chats. */
  reconcileProjectDeleted: (key: string, ids: string[], previous: SidebarView) => void;
  /** Refreshes workspace and project worktree state after disk changes. */
  onWorkspaceChanged?: () => void;
}) {
  const client = useQueryClient();
  const navigate = useNavigate();
  const location = useLocation();
  const history = useNavigationHistory();
  const { confirmNavigation, hasDirty } = useDirtyGuard();
  const { notification: notice } = AntApp.useApp();
  const [confirmation, setConfirmation] = useState<LifecycleConfirmation>();
  const [busy, setBusy] = useState(false);
  const [deletingActiveOwner, setDeletingActiveOwner] = useState(false);
  const busyRef = useRef(false);
  const view = useRef<SidebarView>({ rows: [] });
  const latest = useRef({
    chatList,
    selected,
    onTaskRoute,
    project,
    routeProjectKey,
    selectedWorktreeId,
    selectedWorktreePath,
    archived,
    projectGroupScopeKey,
    reconcileDeleted,
    reconcileProjectDeleted,
    onWorkspaceChanged,
    dismiss,
    locationKey: location.key,
    location,
    history,
  });
  const requestId = useRef(0);
  const [request, setRequest] = useState<{
    token: number;
    task: string;
    kind: 'focus' | 'rename';
    from: string;
  }>();
  const requestMatches =
    request &&
    (location.key === request.from || location.state?.lifecycleRequest === request.token) &&
    selected === request.task;
  useEffect(() => {
    if (request && location.key !== request.from && !requestMatches) setRequest(undefined);
  }, [location.key, request, requestMatches]);

  // Cancel any open Empty archive confirmation if the operator changes global groups in TopBar.
  const lastGroupScopeKey = useRef(projectGroupScopeKey);
  useEffect(() => {
    if (lastGroupScopeKey.current === projectGroupScopeKey) return;
    lastGroupScopeKey.current = projectGroupScopeKey;
    if (!busyRef.current) {
      setConfirmation((prev) => (prev?.kind === 'empty' ? undefined : prev));
    }
  }, [projectGroupScopeKey]);

  const sidebar = useRef<{
    /** Last committed view of the selected root. */
    view: SidebarView;
    /** Active filter identity, distinct from list data refreshes. */
    filters: typeof chatList.filters;
    /** List pages before the latest render. */
    pages: typeof chatList.list.data;
    /** Last confirmed state for the selected root. */
    archived?: boolean;
    /** Visible order before a list refresh removed the selected row. */
    beforeRemoval?: SidebarView;
  }>(undefined);
  const archiveRedirect = useRef<string>(undefined);
  const pendingArchive = useRef<{
    /** The navigation entry that was showing an active task. */
    key: string;
    /** Rows to rank before the active refresh changed their order or membership. */
    before: SidebarView;
  }>(undefined);
  useLayoutEffect(() => {
    const current = {
      selected,
      project,
      rows: chatList.sections.flatMap(({ visible }) => visible),
    };
    view.current = current;
    latest.current = {
      chatList,
      selected,
      onTaskRoute,
      project,
      routeProjectKey,
      selectedWorktreeId,
      selectedWorktreePath,
      archived,
      projectGroupScopeKey,
      reconcileDeleted,
      reconcileProjectDeleted,
      onWorkspaceChanged,
      dismiss,
      locationKey: location.key,
      location,
      history,
    };
    const previous = sidebar.current?.view.selected === selected ? sidebar.current : undefined;
    const sameFilters = previous?.filters === chatList.filters;
    const visible = current.rows.some(({ id }) => id === selected);
    // The list can finish refreshing before the snapshot proves why the row vanished.
    const beforeRemoval =
      sameFilters && !visible
        ? (previous.beforeRemoval ??
          (previous.pages !== chatList.list.data &&
          previous.view.rows.some(({ id }) => id === selected)
            ? previous.view
            : undefined))
        : undefined;
    sidebar.current = {
      view: current,
      filters: chatList.filters,
      pages: chatList.list.data,
      archived: archived ?? previous?.archived,
      beforeRemoval,
    };
    if (archiveRedirect.current !== location.key) archiveRedirect.current = undefined;
    if (pendingArchive.current?.key !== location.key || chatList.archived || archived === false)
      pendingArchive.current = undefined;
    if (
      selected &&
      !chatList.archived &&
      !previous?.filters.archived &&
      archived &&
      previous?.archived === false &&
      archiveRedirect.current !== location.key
    ) {
      pendingArchive.current = { key: location.key, before: beforeRemoval ?? previous.view };
      // A detail-only notification can confirm the archive before a list refresh starts.
      if (!chatList.list.isFetching && !beforeRemoval && previous.pages === chatList.list.data) {
        void chatList.list.refetch({ cancelRefetch: false });
        return;
      }
    }
    const pending = pendingArchive.current;
    if (!pending || chatList.list.isFetching || !selected) return;
    pendingArchive.current = undefined;
    // Rank from the old order, but use only rows actually visible in the settled active list.
    const survivors = new Set(chatList.list.isSuccess ? current.rows.map(({ id }) => id) : []);
    redirectArchived(pending.before, (id) => survivors.has(id));
  });

  function requestActivation(task: string, kind: 'focus' | 'rename') {
    const token = ++requestId.current;
    const { history, location } = latest.current;
    const run = () => {
      setRequest({ token, task, kind, from: location.key });
      latest.current.dismiss();
    };
    if (location.pathname === taskPath(task) && !parseWorkbenchInspection(location)) return run();
    const state = history.buildPushState(undefined, { lifecycleRequest: token });
    history.stageCommand({ targetVisitId: state.nav.visitId, run });
    void navigate(taskPath(task), { state });
  }

  // Completing an activation must not clear a different request that replaced it.
  const clearRequest = useCallback(() => {
    setRequest((current) => (current === request ? undefined : current));
  }, [request]);

  function refresh(ids: string[] = []) {
    void client.invalidateQueries({ queryKey: ['tasks'] });
    void client.invalidateQueries({ queryKey: ['outcomes'] });
    for (const id of ids) void client.invalidateQueries({ queryKey: ['task', id] });
  }

  function redirectRemoved(ids: string[], previous = view.current) {
    const removed = new Set(ids);
    const current = view.current;
    if (!current.selected || !removed.has(current.selected)) return;
    redirectNeighbor(previous, (id) => !removed.has(id));
  }

  function redirectNeighbor(previous: SidebarView, available: (id: string) => boolean) {
    const current = view.current;
    const list = previous.selected === current.selected ? previous : current;
    const next = neighbor(list, available);
    void navigate(next ? taskPath(next.id) : '/', {
      replace: true,
      state: latest.current.history.buildSemanticReplaceState(),
    });
  }

  function redirectArchived(previous: SidebarView, available: (id: string) => boolean) {
    const key = latest.current.locationKey;
    if (archiveRedirect.current === key) return;
    archiveRedirect.current = key;
    redirectNeighbor(previous, available);
  }

  async function restore(target: TaskCard | LifecycleProject, batch?: string[]) {
    try {
      const single = 'project' in target;
      const result = await (single ? restoreTask(target.id) : restoreProject(target.key, batch));
      const current = view.current.selected;
      const id = current && result.task_ids.includes(current) ? current : result.task_ids[0];
      if (id) {
        latest.current.chatList.activeWorkspace(single ? target.project.key : target.key);
        requestActivation(id, 'focus');
      }
      refresh(result.task_ids);
    } catch (error) {
      report(error);
    }
  }

  function report(error: unknown) {
    notice.error({
      title: 'Could not update lifecycle',
      description: String(error instanceof Error ? error.message : error),
    });
  }

  function undo(target: TaskCard | LifecycleProject, ids: string[]) {
    if (!ids.length) return;
    const key = `archive-${++requestId.current}`;
    const title = 'project' in target ? target.title : target.name;
    const label = `Archived “${title}”`;
    notice.success({
      key,
      title: createElement('span', { className: 'sf-notice-title-clamp', title: label }, label),
      duration: 8,
      actions: createElement(
        Button,
        {
          size: 'small',
          onClick: () => {
            notice.destroy(key);
            void restore(target, ids);
          },
        },
        'Undo',
      ),
    });
  }

  function reportMutationFailure(error: unknown) {
    setConfirmation(undefined);
    report(error);
    // Stopping can have completed before a later step failed.
    refresh();
  }

  function notifyWorktreeChange(projectKey: string) {
    void client.invalidateQueries({ queryKey: ['worktrees'] });
    void client.invalidateQueries({ queryKey: ['worktreeCounts'] });
    void client.invalidateQueries(projectSummaryQuery(projectKey));
    latest.current.onWorkspaceChanged?.();
  }

  async function removeWorktreeAfterDelete(
    task: TaskCard,
    worktree: RemovableWorktree,
    options: WorktreeRemoveOptions,
    attempt: number,
  ) {
    try {
      const removed = await removeManagedWorktree(task.project.key, worktree.id, options);
      notifyWorktreeChange(task.project.key);
      if (removed.branch_delete_error) {
        setConfirmation({
          kind: 'worktreeBranchWarning',
          task,
          worktree,
          branchDeleted: removed.branch_deleted,
          error: removed.branch_delete_error,
        });
        return;
      }
      setConfirmation(undefined);
    } catch (error) {
      notifyWorktreeChange(task.project.key);
      setConfirmation({
        kind: 'worktreeRemovalFailed',
        task,
        worktree,
        error,
        options,
        attempt,
      });
    }
  }

  /** Reads the latest committed active workspace owner identity for deletion-scope checks. */
  function currentOwner(): ActiveOwnerContext {
    return {
      selected: latest.current.selected,
      onTaskRoute: latest.current.onTaskRoute,
      project: latest.current.project,
      routeProjectKey: latest.current.routeProjectKey,
      selectedWorktreeId: latest.current.selectedWorktreeId,
      selectedWorktreePath: latest.current.selectedWorktreePath,
      archived: latest.current.archived,
    };
  }

  async function run(
    action: LifecycleConfirmation,
    stopActive: boolean,
    worktreeOptions?: WorktreeRemoveOptions,
  ) {
    if (busyRef.current) return;
    if (action.kind === 'worktreeRemovalFailed' || action.kind === 'worktreeBranchWarning') return;
    const previous = view.current;
    const blocksActiveWorkspace =
      isPermanentDelete(action) && affectsActiveOwner(action, currentOwner(), worktreeOptions);
    busyRef.current = true;
    setBusy(true);
    if (blocksActiveWorkspace) setDeletingActiveOwner(true);
    try {
      switch (action.kind) {
        case 'archiveTask':
        case 'archiveProject': {
          const single = 'task' in action;
          const result = await (single
            ? archiveTask(action.task.id, stopActive)
            : archiveProject(action.summary.project.key, stopActive));
          const removed = new Set(result.task_ids);
          const current = view.current.selected;
          if (current && removed.has(current)) redirectArchived(previous, (id) => !removed.has(id));
          refresh(result.task_ids);
          if (!stopActive) undo(single ? action.task : action.summary.project, result.task_ids);
          break;
        }
        case 'deleteTask':
        case 'deleteProject':
        case 'empty': {
          const result = await (action.kind === 'deleteTask'
            ? deleteTask(action.task.id, stopActive)
            : action.kind === 'deleteProject'
              ? deleteProject(
                  action.summary.project.key,
                  action.scope,
                  stopActive,
                  requiresEmptyProject(action),
                )
              : action.kind === 'empty'
                ? emptyArchive(
                    action.groups.length > 0
                      ? { group: action.groups, scope_fingerprint: action.fingerprint }
                      : { scope_fingerprint: action.fingerprint },
                  )
                : emptyArchive());
          if (action.kind === 'deleteProject' && result.project_deleted)
            latest.current.reconcileProjectDeleted(
              action.summary.project.key,
              result.deleted_ids,
              previous,
            );
          else latest.current.reconcileDeleted(result.deleted_ids, previous);
          if (action.kind === 'deleteTask' && worktreeOptions) {
            const worktree = taskRemovableWorktree(action.task);
            if (worktree) {
              await removeWorktreeAfterDelete(action.task, worktree, worktreeOptions, 1);
              return;
            }
          }
          break;
        }
      }
      setConfirmation(undefined);
    } catch (error) {
      if (action.kind === 'empty' && error instanceof ApiError && error.status === 409) {
        // Scope contents shifted since opening confirmation; dismiss and refresh Archive for review.
        setConfirmation(undefined);
        void client.invalidateQueries({ queryKey: ['tasks'] });
        reportMutationFailure(error);
        return;
      }
      if (
        action.kind === 'deleteProject' &&
        error instanceof WorkspaceApiError &&
        error.code === 'project_membership_changed' &&
        requiresEmptyProject(action)
      ) {
        try {
          const summary = await client.fetchQuery(projectSummaryQuery(action.summary.project.key));
          setConfirmation({ ...action, summary, counts: summary });
        } catch (summaryError) {
          reportMutationFailure(summaryError);
        }
        return;
      }
      if (
        action.kind === 'deleteProject' &&
        error instanceof WorkspaceApiError &&
        error.code === 'managed_worktrees_remaining'
      ) {
        const key = action.summary.project.key;
        void client.invalidateQueries(projectSummaryQuery(key));
        const count = error.workspace.managed_worktrees_count;
        reportMutationFailure(
          count === undefined
            ? error
            : new Error(`${error.message}\n${managedWorktreesBlock(count)}`),
        );
        return;
      }
      const counts = error instanceof ApiError ? error.activeWork : undefined;
      if (action.kind !== 'empty' && counts && hasWork(counts) && !stopActive) {
        try {
          // A project retry may act on a different set of histories than the initial preview.
          if ('summary' in action) {
            const summary = await client.fetchQuery(
              projectSummaryQuery(action.summary.project.key),
            );
            setConfirmation({
              ...action,
              summary,
              counts: {
                ...(hasWork(summary) ? summary : counts),
                // Preserve both the original stop requirement and any external CLI warning.
                external_active_sessions:
                  summary.external_active_sessions || counts.external_active_sessions,
              },
            });
          } else setConfirmation({ ...action, counts });
          return;
        } catch (summaryError) {
          reportMutationFailure(summaryError);
          return;
        }
      }
      reportMutationFailure(error);
    } finally {
      busyRef.current = false;
      setBusy(false);
      setDeletingActiveOwner(false);
    }
  }

  async function executeWorktreeRetry(
    target: Extract<LifecycleConfirmation, { kind: 'worktreeRemovalFailed' }>,
    options: WorktreeRemoveOptions,
  ) {
    if (busyRef.current) return;
    const blocksActiveWorkspace = removesActiveWorktree(
      target.task.project.key,
      target.worktree.id,
      target.worktree.path,
      currentOwner(),
    );
    busyRef.current = true;
    setBusy(true);
    if (blocksActiveWorkspace) setDeletingActiveOwner(true);
    try {
      await removeWorktreeAfterDelete(target.task, target.worktree, options, target.attempt + 1);
    } finally {
      busyRef.current = false;
      setBusy(false);
      setDeletingActiveOwner(false);
    }
  }

  function retryWorktreeRemoval(options: WorktreeRemoveOptions) {
    if (busyRef.current || confirmation?.kind !== 'worktreeRemovalFailed') return;
    const target = confirmation;
    const dispatch = () => {
      void executeWorktreeRetry(target, options);
    };
    if (
      removesActiveWorktree(
        target.task.project.key,
        target.worktree.id,
        target.worktree.path,
        currentOwner(),
      ) &&
      hasDirty()
    ) {
      confirmNavigation(dispatch);
      return;
    }
    dispatch();
  }

  async function item(
    kind: 'archiveTask' | typeof PERMANENT_DELETE_KIND.deleteTask,
    task: TaskCard,
  ) {
    const action = { kind, task } as const;
    // Defer dirty confirmation to the modal's final confirm when a second confirmation dialog is required.
    if (
      requiresStop(action) ||
      (kind === PERMANENT_DELETE_KIND.deleteTask && canOfferWorktreeRemoval(task))
    ) {
      setConfirmation(action);
      return;
    }
    if (
      action.kind === PERMANENT_DELETE_KIND.deleteTask &&
      affectsActiveOwner({ kind: PERMANENT_DELETE_KIND.deleteTask, task }, currentOwner()) &&
      hasDirty()
    ) {
      confirmNavigation(() => {
        void run(action, false);
      });
      return;
    }
    await run(action, false);
  }

  async function projectAction(
    kind: 'archiveProject' | 'deleteProject',
    project: LifecycleProject,
    scope: ProjectDeleteScope = 'all',
  ) {
    if (busyRef.current) return;
    busyRef.current = true;
    let summary: ProjectSummary;
    try {
      summary = await client.fetchQuery(projectSummaryQuery(project.key));
    } catch (error) {
      report(error);
      return;
    } finally {
      busyRef.current = false;
    }
    if (kind === 'deleteProject' && scope === 'all' && summary.managed_worktrees_count > 0) {
      report(new Error(managedWorktreesBlock(summary.managed_worktrees_count)));
      return;
    }
    const counts =
      scope === 'all'
        ? summary
        : { running_chats: 0, active_subagents: 0, external_active_sessions: 0 };
    const action = { kind, summary, scope, counts } as const;
    if (kind === 'archiveProject' && !requiresStop(action)) await run(action, false);
    else setConfirmation(action);
  }

  function empty(scope: EmptyArchiveScope) {
    const capturedScopeKey = latest.current.projectGroupScopeKey;
    const openConfirmation = () => {
      // Drop delayed Empty archive confirmation when the committed group scope changed while prompting.
      if (latest.current.projectGroupScopeKey !== capturedScopeKey) return;
      setConfirmation({
        kind: PERMANENT_DELETE_KIND.empty,
        count: scope.count,
        groups: [...scope.groups],
        fullScopeLabel: scope.fullScopeLabel,
        fingerprint: scope.fingerprint,
        scopeKey: capturedScopeKey,
      });
    };
    if (affectsActiveOwner({ kind: PERMANENT_DELETE_KIND.empty }, currentOwner()) && hasDirty()) {
      confirmNavigation(openConfirmation);
      return;
    }
    openConfirmation();
  }

  /** Confirms the active lifecycle modal, checking dirty edits right before permanent deletion runs. */
  function confirm(worktreeOptions?: WorktreeRemoveOptions) {
    if (!confirmation || busyRef.current) return;
    const dispatch = () => {
      if (
        confirmation.kind === PERMANENT_DELETE_KIND.empty &&
        confirmation.scopeKey !== latest.current.projectGroupScopeKey
      ) {
        setConfirmation(undefined);
        return;
      }
      void run(confirmation, requiresStop(confirmation), worktreeOptions);
    };
    if (
      isPermanentDelete(confirmation) &&
      affectsActiveOwner(confirmation, currentOwner(), worktreeOptions)
    ) {
      // Removing the current registration also unmounts project settings.
      confirmNavigation(
        dispatch,
        undefined,
        confirmation.kind === PERMANENT_DELETE_KIND.deleteProject,
      );
      return;
    }
    dispatch();
  }

  // Row menus retain their handlers across inventory-neutral updates without retaining old state.
  const handlers = {
    item,
    projectAction,
    empty,
    restore,
    redirectRemoved,
    refresh,
    requestActivation,
    confirm,
    retryWorktreeRemoval,
  };
  const actionsRef = useRef(handlers);
  useLayoutEffect(() => {
    actionsRef.current = handlers;
  });
  const actions = useMemo(
    () => ({
      item: (...args: Parameters<typeof item>) => actionsRef.current.item(...args),
      projectAction: (...args: Parameters<typeof projectAction>) =>
        actionsRef.current.projectAction(...args),
      restore: (...args: Parameters<typeof restore>) => actionsRef.current.restore(...args),
      redirectRemoved: (...args: Parameters<typeof redirectRemoved>) =>
        actionsRef.current.redirectRemoved(...args),
      refresh: (ids?: string[]) => actionsRef.current.refresh(ids),
      requestRename: (id: string) => actionsRef.current.requestActivation(id, 'rename'),
      empty: (scope: EmptyArchiveScope) => actionsRef.current.empty(scope),
      cancel: () => {
        if (!busyRef.current) setConfirmation(undefined);
      },
      confirm: (worktreeOptions?: WorktreeRemoveOptions) =>
        actionsRef.current.confirm(worktreeOptions),
      retryWorktreeRemoval: (options: WorktreeRemoveOptions) =>
        actionsRef.current.retryWorktreeRemoval(options),
    }),
    [],
  );
  const activate = requestMatches ? request.kind : undefined;
  return useMemo(
    () => ({
      confirmation,
      busy,
      deletingActiveOwner,
      ...actions,
      focus: activate === 'focus' ? clearRequest : undefined,
      rename: activate === 'rename' ? clearRequest : undefined,
    }),
    [confirmation, busy, deletingActiveOwner, activate, clearRequest, actions],
  );
}
