import type { QueryClient } from '@tanstack/react-query';
import { useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from 'react';
import type { MonitorRemoval, WebFileResponse } from '../../api/types';
import { type TasksDeleted, workspaceTargetKey } from '../../api/types';
import { isFileGrantQuery, purgeFileGrantQueries } from '../../state/fileQueries';
import { type SessionDetailCache, visibleTranscriptEntries } from '../../state/sessionCache';
import { sessionEntryDetailFamily, taskActivityDetailFamily } from '../../state/sourceFiles';
import type { TaskState } from '../../state/taskHistory';
import { isWorkspaceFileQuery, matchesRemovedWorkspace } from '../../state/useFileBrowser';
import type { Workbench } from '../../state/useWorkbench';
import type { SidebarView, useTaskLifecycle } from '../chats/useTaskLifecycle';
import type { useShellConversation } from './useShellConversation';
import type { useShellLayout } from './useShellLayout';
import type { useShellWorkspace } from './useShellWorkspace';

/** Cancels and removes cached tool payloads belonging to a removed session. */
function purgeSessionEntryDetails(client: QueryClient, sessionId: string) {
  const filters = { queryKey: [...sessionEntryDetailFamily, sessionId] };
  void client.cancelQueries(filters);
  client.removeQueries(filters);
}
/** Reconcile local, fleet and monitor removals against mounted views and inactive caches. */
export function useShellRemovals(
  conversation: ReturnType<typeof useShellConversation>,
  layout: ReturnType<typeof useShellLayout>,
  workspace: ReturnType<typeof useShellWorkspace>,
  lifecycle: ReturnType<typeof useTaskLifecycle>,
  work: Workbench,
  refreshWorkspace: () => void,
  retireCoveredAttention: (ids: string[]) => void,
) {
  const {
    sessionId,
    locationKey,
    setLeavingDeleted,
    positions,
    queryClient,
    detailNotFound,
    id,
    chatList,
    fileAvailability,
    historyPositions,
    snapshot,
    taskGroups,
    sessionGroups,
    taskNotFound,
  } = conversation;
  const { centerStageActive } = layout;
  const { projectWorkspace, route, checkoutTarget, fileBrowser, scopeKey } = workspace;
  const [revokedToken, setRevokedToken] = useState<string>();
  const [deniedScope, setDeniedScope] = useState<string>();
  useEffect(() => {
    if (!sessionId || !detailNotFound) return;
    purgeSessionEntryDetails(queryClient, sessionId);
  }, [detailNotFound, queryClient, sessionId]);
  const removedPositions = useRef(new Set<string>());
  // The list and selected route can still expose stale IDs until a hidden tab refreshes.
  const unpairedStreamDeletes = useRef(new Map<string, 'fleet' | 'monitor'>());

  // A confirmed deletion has the same effects regardless of its source.
  function reconcileDeleted(
    ids: string[],
    previous?: SidebarView,
    {
      refresh = true,
    }: {
      /** Refreshes inventory after local deletion. */
      refresh?: boolean;
    } = {},
  ) {
    if (!ids.length) return;
    retireCoveredAttention(ids);
    const deleted = new Set(ids);
    if (id && deleted.has(id)) {
      setLeavingDeleted(locationKey);
      lifecycle.redirectRemoved(ids, previous);
    }
    work.purgeTasks(ids);
    const matchesFiles = (key: string) =>
      ids.some((task_id) => matchesRemovedWorkspace(key, { kind: 'task', task_id }));
    fileBrowser.purgeScopes(matchesFiles);
    const sessions = new Set<string>(ids);
    if (sessionId && id && deleted.has(id)) sessions.add(sessionId);
    for (const task of ids) {
      const cached = queryClient.getQueryData<TaskState>(['task', task]);
      for (const session of cached?.sessions ?? []) sessions.add(session.id);
      for (const row of cached?.timeline ?? []) {
        const chat = row.chat;
        for (const link of chat?.file_links ?? []) fileAvailability.invalidate(link.token);
        for (const links of Object.values(chat?.tool_arg_links ?? {})) {
          for (const link of links) fileAvailability.invalidate(link.token);
        }
      }
      historyPositions.delete(task);
      taskGroups.delete(task);
    }
    for (const [key, group] of sessionGroups) {
      if (sessions.has(key) || deleted.has(group.root)) sessionGroups.delete(key);
    }
    const sessionQueries = queryClient.getQueriesData<SessionDetailCache>({
      queryKey: ['sessionDetail'],
    });
    for (const [[, key], cached] of sessionQueries) {
      if (typeof key === 'string' && cached && deleted.has(cached.session.root_orchestrator_id)) {
        sessions.add(key);
        for (const entry of visibleTranscriptEntries(cached)) {
          for (const link of entry.file_links ?? []) fileAvailability.invalidate(link.token);
          for (const arg of entry.tool_args ?? []) {
            for (const link of arg.file_links ?? []) fileAvailability.invalidate(link.token);
          }
        }
      }
    }
    const predicate = ({
      queryKey,
      meta,
    }: {
      queryKey: readonly unknown[];
      meta?: Record<string, unknown>;
    }) => {
      const [family, key] = queryKey;
      if (family === taskActivityDetailFamily[0] || family === sessionEntryDetailFamily[0])
        return (
          (typeof meta?.taskId === 'string' && deleted.has(meta.taskId)) ||
          (family === sessionEntryDetailFamily[0] && typeof key === 'string' && sessions.has(key))
        );
      return (
        typeof key === 'string' &&
        (family === 'sessionDetail' || family === 'sessionPage'
          ? sessions.has(key)
          : family === 'task' || family === 'taskPage' || family === 'stopScope'
            ? deleted.has(key)
            : isWorkspaceFileQuery(queryKey, matchesFiles))
      );
    };
    void queryClient.cancelQueries({ predicate });
    queryClient.removeQueries({ predicate });
    for (const session of sessions) {
      positions.delete(session);
      if (session === sessionId) removedPositions.current.add(session);
    }
    if (refresh) lifecycle.refresh();
  }
  // Registry-only deletions have no task-deletion event to reconcile.
  function reconcileProjectDeleted(key: string, ids: string[], previous: SidebarView) {
    const selected = id && snapshot?.task.project.key === key ? id : undefined;
    reconcileDeleted(selected && !ids.includes(selected) ? [...ids, selected] : ids, previous);
    projectWorkspace.purgeProject(key);
    refreshWorkspace();
  }
  // Pair the two stream deliveries without repeating journal, navigation, or cache cleanup.
  function reconcileStreamDeleted(ids: string[], source: 'fleet' | 'monitor') {
    const pending = unpairedStreamDeletes.current;
    const fresh = [...new Set(ids)].filter((taskId) => {
      const earlier = pending.get(taskId);
      if (earlier && earlier !== source) pending.delete(taskId);
      return !earlier;
    });
    if (!fresh.length) return;
    if (source === 'monitor' && !hasTrackedTask(fresh)) return;
    for (const taskId of fresh) pending.set(taskId, source);
    reconcileDeleted(fresh, undefined, { refresh: false });
  }

  // Monitor frames may describe owners the full Workbench has never opened or listed.
  function hasTrackedTask(ids: string[]) {
    const deleted = new Set(ids);
    if ((id && deleted.has(id)) || (snapshot && deleted.has(snapshot.task.id))) return true;
    if (ids.some((taskId) => work.tracksTask(taskId))) return true;
    return queryClient
      .getQueryCache()
      .findAll()
      .some(({ queryKey, state }) => {
        const [family, key] = queryKey;
        if (family === 'tasks') {
          const list = state.data as typeof chatList.list.data;
          return list?.pages.some((page) => page.tasks.some(({ task }) => deleted.has(task.id)));
        }
        if (family === 'sessionDetail') {
          const cached = state.data as SessionDetailCache | undefined;
          return !!cached && deleted.has(cached.session.root_orchestrator_id);
        }
        return (
          ((family === 'task' || family === 'taskPage' || family === 'stopScope') &&
            typeof key === 'string' &&
            deleted.has(key)) ||
          isWorkspaceFileQuery(queryKey, (key) =>
            ids.some((task_id) => matchesRemovedWorkspace(key, { kind: 'task', task_id })),
          )
        );
      });
  }

  // Fleet deletion also clears recovery state that has not finished loading locally.
  function onTasksDeleted(event: TasksDeleted) {
    reconcileStreamDeleted(event.task_ids, 'fleet');
  }
  // Keep the route mounted so the denied viewer retains its navigation.
  function onGrantInvalid(token: string) {
    fileAvailability.invalidate(token);
    setRevokedToken(token);
    const filters = {
      predicate: ({
        queryKey,
        state,
      }: {
        queryKey: readonly unknown[];
        state: { data: unknown };
      }) =>
        !isFileGrantQuery(queryKey, token) &&
        (queryKey[0] === 'browserFile' ||
          queryKey[0] === 'webFile' ||
          queryKey[0] === 'fileLocation') &&
        (state.data as { token?: string } | undefined)?.token === token,
    };

    void queryClient.cancelQueries(filters);
    // Active browser/link observers need the revoked identity to render the denial.
    // These queries are evicted on unmount (gcTime: 0).
    queryClient.removeQueries({
      ...filters,
      predicate: (query) => query.getObserversCount() === 0 && filters.predicate(query),
    });
  }
  // Cancel in-flight reads before dropping their owner-scoped cache entries.
  function purgeScopedQueries(matches: (key: string) => boolean) {
    const filters = {
      predicate: ({ queryKey }: { queryKey: readonly unknown[] }) =>
        isWorkspaceFileQuery(queryKey, matches),
    };
    void queryClient.cancelQueries(filters);
    queryClient.removeQueries(filters);
  }

  // Apply committed ownership changes to mounted state and to inactive cache entries.
  function onMonitorRemoved(items: MonitorRemoval[]) {
    const revoked = new Set<string>();
    for (const [queryKey, file] of queryClient.getQueriesData<WebFileResponse>({
      predicate: ({ queryKey }) => queryKey[0] === 'webFile' || queryKey[0] === 'browserFile',
    })) {
      if (
        file &&
        isWorkspaceFileQuery(
          queryKey,
          (key) => items.some((item) => matchesRemovedWorkspace(key, item)),
          file.origin,
        )
      )
        revoked.add(file.token);
    }
    for (const token of revoked) {
      onGrantInvalid(token);
      purgeFileGrantQueries(queryClient, token);
    }
    const deletedTaskIds: string[] = [];
    for (const item of items) {
      const { project_key, worktree_id, task_id, session_id } = item;
      if (item.kind === 'project' && project_key) projectWorkspace.purgeProject(project_key);
      else if (item.kind === 'checkout' && project_key && worktree_id) {
        projectWorkspace.purgeCheckout(project_key, worktree_id);
        // A task-root alias must not retire unrelated session and path scopes.
        const aliases = new Set(
          queryClient
            .getQueriesData<TaskState>({ queryKey: ['task'] })
            .flatMap(([, state]) =>
              state?.task.project.key === project_key && state.task.worktree?.id === worktree_id
                ? [workspaceTargetKey({ kind: 'task', taskId: state.task.id })]
                : [],
            ),
        );
        const matches = (key: string) => aliases.has(key);
        fileBrowser.purgeScopes(matches);
        purgeScopedQueries(matches);
        if (aliases.has(scopeKey)) setDeniedScope(scopeKey);
      } else if (item.kind === 'task' && task_id) {
        deletedTaskIds.push(task_id);
      } else if (item.kind === 'member' && session_id) {
        purgeSessionEntryDetails(queryClient, session_id);
        const matches = (key: string) => matchesRemovedWorkspace(key, item);
        fileBrowser.purgeScopes(matches);
        purgeScopedQueries(matches);
        if (
          route.explicitSelection?.kind === 'session' &&
          route.explicitSelection.sessionId === session_id
        )
          route.selectTaskCheckout({ kind: 'root' });
        else if (checkoutTarget && matches(scopeKey) && centerStageActive) setDeniedScope(scopeKey);
      }
    }
    reconcileStreamDeleted(deletedTaskIds, 'monitor');
  }
  // Transcript cleanup saves its last position on unmount; that final write is also discarded.
  useLayoutEffect(() => {
    for (const session of removedPositions.current) {
      if (session === sessionId) continue;
      positions.delete(session);
      removedPositions.current.delete(session);
    }
  }, [positions, sessionId]);
  const reconcileMissing = useEffectEvent((missing: string) => reconcileDeleted([missing]));
  useEffect(() => {
    if (id && taskNotFound) reconcileMissing(id);
  }, [id, taskNotFound]);
  return {
    reconcileDeleted,
    reconcileProjectDeleted,
    onTasksDeleted,
    onMonitorRemoved,
    onGrantInvalid,
    deniedScope,
    revokedToken,
  };
}
