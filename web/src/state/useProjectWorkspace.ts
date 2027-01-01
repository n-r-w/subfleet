import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useEffectEvent, useRef, useState } from 'react';
import { useNavigate } from 'react-router';
import { ApiError } from '../api/client';
import { type WorkspaceTarget, workspaceTargetKey } from '../api/types';
import { checkoutLaunchPreset } from '../components/chats/checkoutLaunchPreset';
import { projectSummaryQuery } from '../components/chats/useTaskLifecycle';
import {
  isSelectableWorktree,
  useWorktreeOverview,
  worktreeCountsQuery,
  worktreeStatusQuery,
} from '../components/projects/worktreeOverview';
import { useNavigationHistory } from './NavigationHistoryContext';
import { isWorkspaceFileQuery } from './useFileBrowser';
import { useWorkspaceVisible, workspaceVisible } from './workspaceVisibility';

/** Route selection and transient state owned by the Workbench. */
interface ProjectWorkspaceOptions {
  /** Project selected in the route, if any. */
  projectKey?: string;
  /** Registered linked checkout selected in the route. */
  worktreeId?: string;
  /** Whether project checkout labels are visible. */
  exposed: boolean;
  /** Removes affected tree and host browsing state. */
  purgeScopes: (matches: (key: string) => boolean) => void;
  /** Replaces the checkout selection with main. */
  resetCheckout: () => void;
  /** Keep a denied inspection reachable until dismissal. */ hasActiveInspection?: boolean;
}

/** A single authoritative roster for header selection, Inspector and worktree management. */
export function useProjectRoster(
  key: string,
  enabled: boolean,
  isGit: boolean,
  exposed: boolean,
  selected?: string,
) {
  const counts = useQuery({ ...worktreeCountsQuery(key), enabled });
  const status = useQuery({ ...worktreeStatusQuery(key), enabled: enabled && isGit });
  const inventory = useWorktreeOverview(
    key,
    exposed && isGit,
    isGit && !status.isError ? status.data : undefined,
    counts.data,
    selected,
  );
  return { counts, status, inventory };
}

/** Observes project registration and checkout membership for the active workspace. */
export function useProjectWorkspace(options: ProjectWorkspaceOptions) {
  const { projectKey, worktreeId } = options;
  const client = useQueryClient();
  const navigate = useNavigate();
  const history = useNavigationHistory();
  const key = projectKey ?? '';
  const visible = useWorkspaceVisible();
  const summary = useQuery({
    ...projectSummaryQuery(key),
    enabled: visible && !!projectKey,
  });
  const registered = summary.data?.registered === true;
  const project = registered ? summary.data?.project : undefined;
  const roster = useProjectRoster(
    key,
    visible && !!project,
    !!project?.is_git,
    options.exposed,
    worktreeId,
  );
  const { counts, status, inventory } = roster;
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
  // A monitor deletion is authoritative even before the next inventory read.
  const [removedCheckout, setRemovedCheckout] = useState<string>();
  const checkoutGone =
    (!!worktreeId && !!target && removedCheckout === workspaceTargetKey(target)) ||
    (!!worktreeId &&
      summary.isSuccess &&
      registered &&
      counts.isSuccess &&
      counts.isFetchedAfterMount &&
      counts.fetchStatus === 'idle' &&
      !counts.data.worktrees.some((tree) => isSelectableWorktree(tree) && tree.id === worktreeId));
  // Scope cleanup to the confirmed target, even when it is no longer being viewed.
  function purge(
    affected: WorkspaceTarget,
    wholeProject: boolean,
    keepInspection = options.hasActiveInspection,
  ) {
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
    if (
      affected.kind !== 'project' ||
      affected.projectKey !== projectKey ||
      (!wholeProject && worktreeId !== affected.worktreeId)
    )
      return;
    if (wholeProject)
      void navigate('/', { replace: true, state: history.buildSemanticReplaceState() });
    else if (!keepInspection) options.resetCheckout();
  }
  /** Reconciles a confirmed deletion without relying on a follow-up summary. */
  function purgeProject(key: string) {
    purge({ kind: 'project', projectKey: key }, true);
  }
  const reconcile = useEffectEvent(purge);
  useEffect(() => {
    if (!projectKey) return;
    if (projectGone) reconcile({ kind: 'project', projectKey }, true);
    else if (checkoutGone)
      reconcile({ kind: 'project', projectKey, worktreeId }, false, options.hasActiveInspection);
  }, [projectKey, worktreeId, projectGone, checkoutGone, options.hasActiveInspection]);

  const previousMissing = useRef<{ projectKey: string; ids: Set<string | undefined> }>(undefined);
  useEffect(() => {
    if (previousMissing.current?.projectKey !== projectKey) previousMissing.current = undefined;
    const data = inventory;
    if (!projectKey || !data) return;
    const before = previousMissing.current?.ids;
    const ids = new Set<string | undefined>();
    const affected = new Set<string>();
    // Invalidate infinite-lived listings only for checkouts that go missing or return.
    for (const { id, missing_on_disk } of [data.main_checkout, ...data.worktrees]) {
      if (missing_on_disk) ids.add(id);
      if (!!missing_on_disk !== (before?.has(id) ?? false)) {
        affected.add(workspaceTargetKey({ kind: 'project', projectKey, worktreeId: id }));
      }
    }
    previousMissing.current = { projectKey, ids };
    if (!affected.size) return;
    const queries = {
      predicate: ({ queryKey }: { queryKey: readonly unknown[] }) =>
        isWorkspaceFileQuery(queryKey, (key) => affected.has(key)),
    };
    // Cancel pending cold listings first so an older response cannot outlive the availability change.
    void client.cancelQueries(queries).then(() =>
      client.invalidateQueries({
        ...queries,
        refetchType: workspaceVisible() ? 'active' : 'none',
      }),
    );
  }, [client, inventory, projectKey]);

  return {
    checkoutGone,
    summary,
    roster,
    counts,
    status,
    project,
    main,
    worktrees,
    selected,
    target,
    launch,
    purgeProject,
    purgeCheckout: (key: string, id: string) => {
      if (key === projectKey && id === worktreeId)
        setRemovedCheckout(
          workspaceTargetKey({ kind: 'project', projectKey: key, worktreeId: id }),
        );
      else purge({ kind: 'project', projectKey: key, worktreeId: id }, false);
    },
  };
}
