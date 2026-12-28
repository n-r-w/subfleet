import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useEffectEvent, useRef } from 'react';
import { useNavigate } from 'react-router';
import { ApiError, getProjectWorktrees } from '../api/client';
import { type ProjectWorktrees, type WorkspaceTarget, workspaceTargetKey } from '../api/types';
import { checkoutLaunchPreset } from '../components/chats/checkoutLaunchPreset';
import { projectSummaryQuery } from '../components/chats/useTaskLifecycle';
import { isSelectableWorktree, worktreeOverview } from '../components/projects/worktreeOverview';
import { isWorkspaceFileQuery } from './useFileBrowser';

/** Route selection and transient state owned by the Workbench. */
interface ProjectWorkspaceOptions {
  /** Project selected in the route, if any. */
  projectKey?: string;
  /** Registered linked checkout selected in the route. */
  worktreeId?: string;
  /** Removes affected browser state and closes any affected preview. */
  purgeScopes: (matches: (key: string) => boolean) => void;
  /** Replaces the checkout selection with main. */
  resetCheckout: () => void;
  /** Closes the hosted review for the affected checkout or project. */
  clearHostedReview: () => void;
}

/** Observes project registration and checkout membership for the active workspace. */
export function useProjectWorkspace(options: ProjectWorkspaceOptions) {
  const { projectKey, worktreeId } = options;
  const client = useQueryClient();
  const navigate = useNavigate();
  const key = projectKey ?? '';
  const summary = useQuery({ ...projectSummaryQuery(key), enabled: !!projectKey, retry: false });
  const registered = summary.data?.registered === true;
  const project = registered ? summary.data?.project : undefined;
  const counts = useQuery({
    queryKey: ['worktreeCounts', key],
    queryFn: ({ signal }) => getProjectWorktrees(key, false, signal),
    enabled: !!projectKey && registered,
    retry: false,
  });
  const status = useQuery({
    queryKey: ['worktrees', key, 'status'],
    queryFn: ({ signal }) => getProjectWorktrees(key, true, signal),
    enabled: !!projectKey && project?.is_git === true,
    staleTime: Infinity,
    refetchOnMount: 'always',
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    retry: false,
  });
  const inventory = worktreeOverview(
    !project?.is_git || status.isError ? undefined : status.data,
    counts.data,
  );
  const worktrees = inventory?.worktrees.filter(isSelectableWorktree) ?? [];
  const main = inventory?.main_checkout;
  const selected = worktreeId ? worktrees.find(({ id }) => id === worktreeId) : main;
  const target: WorkspaceTarget | undefined = projectKey
    ? { kind: 'project', projectKey, worktreeId }
    : undefined;
  const launch =
    project && selected && projectKey
      ? checkoutLaunchPreset({
          projectKey,
          cwd: selected.path,
          missingOnDisk: selected.missing_on_disk,
          ...(worktreeId
            ? { kind: 'linked', worktreeId }
            : { kind: project.is_git ? 'main' : 'folder' }),
        })
      : undefined;

  // Cached data can keep the view usable, but only a settled current observation can dismiss it.
  const projectGone =
    summary.isFetchedAfterMount &&
    summary.fetchStatus === 'idle' &&
    ((summary.isSuccess && !registered) ||
      (summary.error instanceof ApiError && summary.error.status === 404));
  const checkoutGone =
    !!worktreeId &&
    summary.isSuccess &&
    registered &&
    counts.isSuccess &&
    counts.isFetchedAfterMount &&
    counts.fetchStatus === 'idle' &&
    !counts.data.worktrees.some((tree) => isSelectableWorktree(tree) && tree.id === worktreeId);
  // Scope cleanup to the confirmed target, even when it is no longer being viewed.
  function purge(affected: WorkspaceTarget, wholeProject: boolean) {
    const affectedKey = workspaceTargetKey(affected);
    const matches = (key: string) =>
      key === affectedKey || (wholeProject && key.startsWith(`${affectedKey}:`));
    const queries = {
      predicate: ({ queryKey }: { queryKey: readonly unknown[] }) =>
        isWorkspaceFileQuery(queryKey, matches),
    };
    void client.cancelQueries(queries);
    client.removeQueries(queries);
    options.purgeScopes(matches);
    if (affected.kind !== 'project' || affected.projectKey !== projectKey) return;
    options.clearHostedReview();
    if (wholeProject) void navigate('/', { replace: true });
    else options.resetCheckout();
  }
  /** Reconciles a confirmed deletion without relying on a follow-up summary. */
  function purgeProject(key: string) {
    purge({ kind: 'project', projectKey: key }, true);
  }
  const reconcile = useEffectEvent(purge);
  useEffect(() => {
    if (!projectKey) return;
    if (projectGone) reconcile({ kind: 'project', projectKey }, true);
    else if (checkoutGone) reconcile({ kind: 'project', projectKey, worktreeId }, false);
  }, [projectKey, worktreeId, projectGone, checkoutGone]);

  const previousInventory = useRef<{ key: string; data: ProjectWorktrees }>(undefined);
  useEffect(() => {
    const data = counts.data;
    if (!projectKey || !data) return;
    const previous = previousInventory.current;
    previousInventory.current = { key: projectKey, data };
    const before = previous?.key === projectKey ? previous.data : undefined;
    const availability = new Map(
      before &&
        [before.main_checkout, ...before.worktrees].map((tree) => [
          tree.id,
          !!tree.missing_on_disk,
        ]),
    );
    // A confirmed loss or return of the directory makes even infinite-lived listings stale.
    for (const tree of [data.main_checkout, ...data.worktrees]) {
      if (!tree.missing_on_disk && !availability.get(tree.id)) continue;
      const targetKey = workspaceTargetKey({ kind: 'project', projectKey, worktreeId: tree.id });
      void client.invalidateQueries({
        predicate: ({ queryKey: [family, key] }) =>
          key === targetKey && (family === 'projectFiles' || family === 'projectSearch'),
      });
    }
  }, [client, counts.data, projectKey]);

  return {
    summary,
    counts,
    status,
    project,
    main,
    worktrees,
    selected,
    target,
    launch,
    purgeProject,
  };
}
