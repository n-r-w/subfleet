import {
  replaceEqualDeep,
  type UseQueryResult,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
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
import { useStoredValue } from './usePreference';

/** Reserved scope token representing projects without any assigned group. */
export const UNGROUPED_PROJECT_GROUP_TOKEN = 'ungrouped';
/** Browser-local storage key persisting the active global project-group selection. */
export const PROJECT_GROUPS_STORAGE_KEY = 'subfleet:project-groups';
/** Shared TanStack Query key for the project groups catalog. */
export const PROJECT_GROUPS_QUERY_KEY = ['projectGroups'] as const;

/** Stable display labels used for unscoped and virtual group selections. */
export const ALL_PROJECT_GROUPS_LABEL = 'All groups';
export const UNGROUPED_PROJECT_GROUP_LABEL = 'Ungrouped';

/** Stable empty selection fallback preventing spurious storage hook resets. */
const EMPTY_SELECTION: string[] = [];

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

/** Serializes canonical group-token arrays for browser localStorage persistence. */
function serializeStoredGroupTokens(tokens: string[]): string {
  return JSON.stringify(normalizeProjectGroupTokens(tokens));
}

/** Normalized global project-group scope state shared across workbench surfaces. */
export interface ProjectGroupsScope {
  /** Catalog query providing groups, counts, and loading/error states. */
  catalog: UseQueryResult<ProjectGroupsResponse>;
  /** Canonical deduplicated, sorted active filter tokens (group IDs and/or 'ungrouped'). */
  selected: string[];
  /** Stable serialized key representing the active scope for query partitioning. */
  scopeKey: string;
  /** True when at least one group or 'ungrouped' is selected. */
  active: boolean;
  /** Active non-virtual group IDs intersected with known catalog entries for Add project pre-fill. */
  realGroupIds: string[];
  /** Compact trigger label summarizing the active scope. */
  scopeLabel: string;
  /** Full comma-separated human-readable list of all selected groups for tooltips and confirmations. */
  fullScopeLabel: string;
  /** Toggles one group token in or out of the active selection. */
  toggle: (token: string) => void;
  /** Replaces the active selection with a single group token. */
  selectOnly: (token: string) => void;
  /** Clears all selected tokens back to All groups. */
  reset: () => void;
  /** Evaluates whether a project's assigned group IDs belong to the active scope. */
  matches: (groupIds?: readonly string[]) => boolean;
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
  onSuccessExtra?: (result: Result, variables: Variables) => void,
) {
  const client = useQueryClient();
  return useMutation<Result, Error, Variables>({
    mutationFn,
    onSuccess: (result, variables) => {
      onSuccessExtra?.(result, variables);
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
  return useWorkspaceGroupMutation<
    ProjectDetail,
    { projectKey: string; patch: UpdateProjectGeneralRequest }
  >(
    ({ projectKey, patch }) => updateProjectGeneral(projectKey, patch),
    (project, { projectKey }) => {
      client.setQueryData(['project', projectKey], project);
    },
  );
}

/** Resolves selected tokens into human-readable group labels in catalog alphabetical order. */
function resolveSelectedLabels(
  selected: readonly string[],
  groups: readonly ProjectGroup[] | undefined,
): string[] {
  if (selected.length === 0) return [];
  const selectedSet = new Set(selected);
  const labels: string[] = [];
  const seen = new Set<string>();
  for (const group of groups ?? []) {
    if (selectedSet.has(group.id)) {
      labels.push(group.name);
      seen.add(group.id);
    }
  }
  for (const token of selected) {
    if (token === UNGROUPED_PROJECT_GROUP_TOKEN || seen.has(token)) continue;
    labels.push(token);
  }
  if (selectedSet.has(UNGROUPED_PROJECT_GROUP_TOKEN)) {
    labels.push(UNGROUPED_PROJECT_GROUP_LABEL);
  }
  return labels;
}

/** Owns the browser-local global project-group scope with automatic stale-ID pruning. */
export function useProjectGroupsScope(): ProjectGroupsScope {
  const [stored, setStored] = useStoredValue<string[]>(
    PROJECT_GROUPS_STORAGE_KEY,
    EMPTY_SELECTION,
    parseStoredGroupTokens,
    serializeStoredGroupTokens,
    false,
  );
  const selected = useMemo(() => normalizeProjectGroupTokens(stored), [stored]);
  const catalog = useProjectGroups(true);
  const groups = catalog.data?.groups;

  useEffect(() => {
    // Wait for a fresh post-mount fetch before pruning so stale cache cannot drop valid IDs.
    if (
      selected.length === 0 ||
      !catalog.isSuccess ||
      !catalog.isFetchedAfterMount ||
      catalog.isFetching
    ) {
      return;
    }
    const valid = new Set(catalog.data.groups.map((group) => group.id));
    const pruned = selected.filter(
      (token) => token === UNGROUPED_PROJECT_GROUP_TOKEN || valid.has(token),
    );
    if (pruned.length !== selected.length) {
      setStored(pruned);
    }
  }, [
    catalog.data,
    catalog.isFetchedAfterMount,
    catalog.isFetching,
    catalog.isSuccess,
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

  const { scopeLabel, fullScopeLabel } = useMemo(() => {
    const labels = resolveSelectedLabels(selected, groups);
    if (labels.length === 0) {
      return { scopeLabel: ALL_PROJECT_GROUPS_LABEL, fullScopeLabel: ALL_PROJECT_GROUPS_LABEL };
    }
    const full = labels.join(', ');
    if (labels.length === 1) {
      return { scopeLabel: labels[0] ?? ALL_PROJECT_GROUPS_LABEL, fullScopeLabel: full };
    }
    if (labels.length === 2) {
      return { scopeLabel: full, fullScopeLabel: full };
    }
    return { scopeLabel: `${labels[0]} +${labels.length - 1}`, fullScopeLabel: full };
  }, [groups, selected]);

  const handlersRef = useRef({
    selected,
    selectedSet,
    setStored,
  });
  useLayoutEffect(() => {
    handlersRef.current = { selected, selectedSet, setStored };
  });

  // Keep action identities stable across renders even though useStoredValue returns a fresh setter.
  const actions = useMemo(
    () => ({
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

  const next: ProjectGroupsScope = {
    catalog,
    selected,
    scopeKey,
    active,
    realGroupIds,
    scopeLabel,
    fullScopeLabel,
    ...actions,
    matches,
  };
  // Query observers return fresh wrappers even when all fields are unchanged; preserve identity for memoized consumers.
  const previous = useRef(next);
  const view = replaceEqualDeep(previous.current, next);
  useLayoutEffect(() => {
    previous.current = view;
  }, [view]);
  return view;
}
