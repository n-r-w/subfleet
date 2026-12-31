import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef } from 'react';
import {
  createProjectGroup,
  deleteProjectGroup,
  getProjectGroups,
  updateProjectGeneral,
  updateProjectGroup,
} from '../api/client';
import type {
  ProjectDetail,
  ProjectGroup,
  ProjectGroupDeleteResult,
  ProjectGroupsResponse,
  UpdateProjectGeneralRequest,
} from '../api/types';
import { invalidateRefreshSignal } from './fleetRefresh';
import { useManualRead } from './readFeedback';
import { useStoredValue } from './usePreference';

/** Reserved scope token representing projects without any assigned group. */
export const UNGROUPED_PROJECT_GROUP_TOKEN = 'ungrouped';
/** Browser-local storage key persisting the active global project-group selection. */
export const PROJECT_GROUPS_STORAGE_KEY = 'subfleet:project-groups';
/** Shared TanStack Query key for the project groups catalog. */
const PROJECT_GROUPS_QUERY_KEY = ['projectGroups'] as const;

/** Stable display labels used for unscoped and virtual group selections. */
export const ALL_PROJECT_GROUPS_LABEL = 'All groups';
export const UNGROUPED_PROJECT_GROUP_LABEL = 'Ungrouped';

/** Stable empty fallbacks preventing spurious state and memo identity churn. */
const EMPTY_SELECTION: string[] = [];
const EMPTY_GROUPS: readonly ProjectGroup[] = [];

/** Formats a compact count label while selected group names are pending or unresolved. */
export function formatGroupCount(count: number) {
  return count === 1 ? '1 group' : `${count} groups`;
}

/** Formats the shared empty-group heading displayed in Chats and Workspace board. */
export function formatNoProjectsInScope(scopeLabel: string) {
  return `No projects in ${scopeLabel}`;
}

/** Formats the compact trigger summary when three or more groups are selected. */
function formatCompactScopeLabel(first: string, extraCount: number) {
  return `${first} +${extraCount}`;
}

/** Normalizes, deduplicates, and canonically orders group tokens with 'ungrouped' last. */
export function normalizeProjectGroupTokens(tokens: readonly string[]): string[] {
  const realIds = new Set<string>();
  let includeUngrouped = false;
  for (const raw of tokens) {
    const token = raw.trim();
    if (!token) continue;
    if (token === UNGROUPED_PROJECT_GROUP_TOKEN) {
      includeUngrouped = true;
    } else {
      realIds.add(token);
    }
  }
  const sorted = [...realIds].sort((a, b) => a.localeCompare(b));
  if (includeUngrouped) sorted.push(UNGROUPED_PROJECT_GROUP_TOKEN);
  return sorted;
}

/** Parses persisted JSON group-token arrays safely, falling back to an empty selection. */
function parseStoredGroupTokens(raw: string): string[] {
  try {
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return EMPTY_SELECTION;
    const strings = parsed.filter((item): item is string => typeof item === 'string');
    return normalizeProjectGroupTokens(strings);
  } catch {
    return EMPTY_SELECTION;
  }
}

/** Serializes already-normalized group-token arrays for browser localStorage persistence. */
function serializeStoredGroupTokens(tokens: string[]): string {
  return JSON.stringify(tokens);
}

/** Narrow project-group catalog projection consumed by scope-aware UI surfaces. */
export interface ProjectGroupsCatalog {
  /** Durable project groups sorted alphabetically. */
  readonly groups: readonly ProjectGroup[];
  /** Distinct visible workspace projects with zero assigned groups. */
  readonly ungroupedCount: number;
  /** Total distinct visible workspace projects. */
  readonly totalProjectCount: number;
  /** True before the initial catalog read settles. */
  readonly isPending: boolean;
  /** True when the latest catalog read failed. */
  readonly isError: boolean;
  /** Detailed diagnostic only for an unsuccessful manual retry. */
  readonly error: Error | null;
  /** Retries the catalog query after a failure. */
  readonly refetch: () => Promise<unknown>;
}

/** Normalized global project-group scope state shared across workbench surfaces. */
export interface ProjectGroupsScope {
  /** Narrow catalog projection providing groups, counts, and loading/error states. */
  readonly catalog: ProjectGroupsCatalog;
  /** Canonical deduplicated, sorted active filter tokens (group IDs and/or 'ungrouped'). */
  readonly selected: string[];
  /** Stable serialized key representing the active scope for query partitioning. */
  readonly scopeKey: string;
  /** True when at least one group or 'ungrouped' is selected. */
  readonly active: boolean;
  /** Active non-virtual group IDs intersected with known catalog entries for Add project pre-fill. */
  readonly realGroupIds: string[];
  /** Compact trigger label summarizing the active scope without leaking raw IDs. */
  readonly scopeLabel: string;
  /** Full comma-separated human-readable list of all selected groups for tooltips and confirmations. */
  readonly fullScopeLabel: string;
  /** True when every selected group token has resolved to a human-readable label. */
  readonly groupsResolved: boolean;
  /** Toggles one group token in or out of the active selection. */
  readonly toggle: (token: string) => void;
  /** Replaces the active selection with a single group token. */
  readonly selectOnly: (token: string) => void;
  /** Clears all selected tokens back to All groups. */
  readonly reset: () => void;
  /** Evaluates whether a project's assigned group IDs belong to the active scope. */
  readonly matches: (groupIds?: readonly string[]) => boolean;
}

/** Reads the durable project groups catalog. */
export function useProjectGroups(enabled = true) {
  return useQuery<ProjectGroupsResponse>({
    queryKey: PROJECT_GROUPS_QUERY_KEY,
    queryFn: ({ signal }) => getProjectGroups(signal),
    enabled,
  });
}

/** Shared mutation helper invalidating the canonical workspace refresh families on commit. */
function useWorkspaceGroupMutation<Result, Variables>(
  mutationFn: (variables: Variables) => Promise<Result>,
) {
  const client = useQueryClient();
  return useMutation<Result, Error, Variables>({
    mutationFn,
    onSuccess: () => {
      invalidateRefreshSignal(client, 'workspace');
    },
  });
}

/** Creates a project group and invalidates dependent workspace projections. */
export function useCreateProjectGroup() {
  return useWorkspaceGroupMutation<ProjectGroup, string>((name) => createProjectGroup(name));
}

/** Renames a project group and invalidates dependent workspace projections. */
export function useUpdateProjectGroup() {
  return useWorkspaceGroupMutation<ProjectGroup, { id: string; name: string }>(({ id, name }) =>
    updateProjectGroup(id, name),
  );
}

/** Deletes a project group and invalidates dependent workspace projections. */
export function useDeleteProjectGroup() {
  return useWorkspaceGroupMutation<ProjectGroupDeleteResult, string>((id) =>
    deleteProjectGroup(id),
  );
}

/** Atomically updates a project's display name and/or group memberships. */
export function useUpdateProjectGeneral() {
  const client = useQueryClient();
  return useMutation<
    ProjectDetail,
    Error,
    { projectKey: string; patch: UpdateProjectGeneralRequest }
  >({
    mutationFn: ({ projectKey, patch }) => updateProjectGeneral(projectKey, patch),
    onSuccess: (project, { projectKey }) => {
      // Populate the project detail cache immediately; the hosting shell owns the single workspace refresh.
      client.setQueryData(['project', projectKey], project);
    },
  });
}

/** Resolves selected tokens into human-readable labels in catalog alphabetical order without raw IDs. */
function resolveScopeLabels(
  selected: readonly string[],
  groups: readonly ProjectGroup[] | undefined,
): { scopeLabel: string; fullScopeLabel: string; groupsResolved: boolean } {
  if (selected.length === 0) {
    return {
      scopeLabel: ALL_PROJECT_GROUPS_LABEL,
      fullScopeLabel: ALL_PROJECT_GROUPS_LABEL,
      groupsResolved: true,
    };
  }
  const selectedSet = new Set(selected);
  const labels: string[] = [];
  const resolvedIds = new Set<string>();
  for (const group of groups ?? []) {
    if (selectedSet.has(group.id)) {
      labels.push(group.name);
      resolvedIds.add(group.id);
    }
  }
  let unresolvedCount = 0;
  for (const token of selected) {
    if (token !== UNGROUPED_PROJECT_GROUP_TOKEN && !resolvedIds.has(token)) {
      unresolvedCount += 1;
    }
  }
  if (unresolvedCount > 0) {
    const countLabel = formatGroupCount(selected.length);
    return {
      scopeLabel: countLabel,
      fullScopeLabel: countLabel,
      groupsResolved: false,
    };
  }
  if (selectedSet.has(UNGROUPED_PROJECT_GROUP_TOKEN)) {
    labels.push(UNGROUPED_PROJECT_GROUP_LABEL);
  }
  const full = labels.join(', ');
  if (labels.length === 1) {
    return {
      scopeLabel: labels[0] ?? ALL_PROJECT_GROUPS_LABEL,
      fullScopeLabel: full,
      groupsResolved: true,
    };
  }
  if (labels.length === 2) {
    return { scopeLabel: full, fullScopeLabel: full, groupsResolved: true };
  }
  return {
    scopeLabel: formatCompactScopeLabel(labels[0] ?? ALL_PROJECT_GROUPS_LABEL, labels.length - 1),
    fullScopeLabel: full,
    groupsResolved: true,
  };
}

/** Owns the browser-local global project-group scope with automatic stale-ID pruning. */
export function useProjectGroupsScope(): ProjectGroupsScope {
  const [selected, setStored] = useStoredValue<string[]>(
    PROJECT_GROUPS_STORAGE_KEY,
    EMPTY_SELECTION,
    parseStoredGroupTokens,
    serializeStoredGroupTokens,
    false,
  );
  const catalogQuery = useProjectGroups(true);
  const manual = useManualRead(catalogQuery.refetch);
  const groups = catalogQuery.data?.groups;

  useEffect(() => {
    // Wait for a fresh post-mount fetch before pruning so stale cache cannot drop valid IDs.
    if (
      selected.length === 0 ||
      !catalogQuery.isSuccess ||
      !catalogQuery.isFetchedAfterMount ||
      catalogQuery.isFetching
    ) {
      return;
    }
    const valid = new Set(catalogQuery.data.groups.map((group) => group.id));
    const pruned = selected.filter(
      (token) => token === UNGROUPED_PROJECT_GROUP_TOKEN || valid.has(token),
    );
    if (pruned.length !== selected.length) {
      setStored(pruned);
    }
  }, [
    catalogQuery.data,
    catalogQuery.isFetchedAfterMount,
    catalogQuery.isFetching,
    catalogQuery.isSuccess,
    selected,
    setStored,
  ]);

  const scopeKey = useMemo(() => selected.join(','), [selected]);
  const active = selected.length > 0;
  const selectedSet = useMemo(() => new Set(selected), [selected]);

  const realGroupIds = useMemo(() => {
    const nonVirtual = selected.filter((token) => token !== UNGROUPED_PROJECT_GROUP_TOKEN);
    if (!groups) return nonVirtual;
    const valid = new Set(groups.map((group) => group.id));
    return nonVirtual.filter((id) => valid.has(id));
  }, [groups, selected]);

  const { scopeLabel, fullScopeLabel, groupsResolved } = useMemo(
    () => resolveScopeLabels(selected, groups),
    [groups, selected],
  );

  const handlersRef = useRef({
    selected,
    selectedSet,
    setStored,
    refetch: manual.refresh,
  });
  useLayoutEffect(() => {
    handlersRef.current = { selected, selectedSet, setStored, refetch: manual.refresh };
  });

  // Keep action identities stable across renders even though useStoredValue returns a fresh setter.
  const actions = useMemo(
    () => ({
      refetch: () => handlersRef.current.refetch(),
      toggle: (token: string) => {
        const normalized = token.trim();
        if (!normalized) return;
        const {
          selected: current,
          selectedSet: currentSet,
          setStored: persist,
        } = handlersRef.current;
        const next = currentSet.has(normalized)
          ? current.filter((item) => item !== normalized)
          : normalizeProjectGroupTokens([...current, normalized]);
        persist(next);
      },
      selectOnly: (token: string) => {
        const normalized = token.trim();
        if (!normalized) return;
        handlersRef.current.setStored([normalized]);
      },
      reset: () => {
        const { selected: current, setStored: persist } = handlersRef.current;
        if (current.length > 0) persist(EMPTY_SELECTION);
      },
    }),
    [],
  );

  const catalog = useMemo<ProjectGroupsCatalog>(
    () => ({
      groups: groups ?? EMPTY_GROUPS,
      ungroupedCount: catalogQuery.data?.ungrouped_count ?? 0,
      totalProjectCount: catalogQuery.data?.total_project_count ?? 0,
      isPending: catalogQuery.isPending,
      isError: catalogQuery.isError,
      error: catalogQuery.error === manual.failure ? catalogQuery.error : null,
      refetch: actions.refetch,
    }),
    [
      actions.refetch,
      catalogQuery.data?.total_project_count,
      catalogQuery.data?.ungrouped_count,
      catalogQuery.error,
      manual.failure,
      catalogQuery.isError,
      catalogQuery.isPending,
      groups,
    ],
  );

  const matches = useCallback(
    (groupIds?: readonly string[]) => {
      if (!active) return true;
      if (!groupIds || groupIds.length === 0) {
        return selectedSet.has(UNGROUPED_PROJECT_GROUP_TOKEN);
      }
      return groupIds.some((id) => selectedSet.has(id));
    },
    [active, selectedSet],
  );

  return useMemo<ProjectGroupsScope>(
    () => ({
      catalog,
      selected,
      scopeKey,
      active,
      realGroupIds,
      scopeLabel,
      fullScopeLabel,
      groupsResolved,
      toggle: actions.toggle,
      selectOnly: actions.selectOnly,
      reset: actions.reset,
      matches,
    }),
    [
      actions.reset,
      actions.selectOnly,
      actions.toggle,
      active,
      catalog,
      fullScopeLabel,
      groupsResolved,
      matches,
      realGroupIds,
      scopeKey,
      scopeLabel,
      selected,
    ],
  );
}
