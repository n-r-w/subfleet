import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import * as api from '../api/client';
import type { ProjectGroupsResponse } from '../api/types';
import {
  PROJECT_GROUPS_STORAGE_KEY,
  UNGROUPED_PROJECT_GROUP_TOKEN,
  useCreateProjectGroup,
  useDeleteProjectGroup,
  useProjectGroupsScope,
  useUpdateProjectGeneral,
  useUpdateProjectGroup,
} from './useProjectGroups';

/** Module-level QueryClient provider wrapper for hook tests. */
function TestQueryProvider({ client, children }: { client: QueryClient; children: ReactNode }) {
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>;
}

/** Builds a clean QueryClient wrapper callback for renderHook. */
function createWrapper(client: QueryClient) {
  return ({ children }: { children: ReactNode }) => (
    <TestQueryProvider client={client}>{children}</TestQueryProvider>
  );
}

/** Sample catalog containing three groups sorted alphabetically. */
const sampleCatalog: ProjectGroupsResponse = {
  groups: [
    { id: 'grp_infra', name: 'Infra', project_count: 2, project_names: ['api', 'k8s'] },
    { id: 'grp_personal', name: 'Personal', project_count: 1, project_names: ['blog'] },
    { id: 'grp_work', name: 'Work', project_count: 2, project_names: ['api', 'web'] },
  ],
  ungrouped_count: 1,
  total_project_count: 4,
};

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  localStorage.clear();
});

describe('useProjectGroupsScope', () => {
  // Restores persisted tokens from localStorage in canonical normalized order and computes labels.
  it('persists normalized selections, computes labels, and handles toggle/selectOnly/reset', async () => {
    // Arrange pre-stored unsorted duplicate tokens and a live catalog response.
    localStorage.setItem(
      PROJECT_GROUPS_STORAGE_KEY,
      JSON.stringify(['grp_work', '  ', 'grp_infra', 'grp_work', UNGROUPED_PROJECT_GROUP_TOKEN]),
    );
    vi.spyOn(api, 'getProjectGroups').mockResolvedValue(sampleCatalog);
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });

    // Act by mounting the global group scope hook.
    const { result } = renderHook(() => useProjectGroupsScope(), {
      wrapper: createWrapper(client),
    });
    await waitFor(() => expect(result.current.groupsResolved).toBe(true));
    expect(result.current.catalog.isPending).toBe(false);

    // Assert canonical ordering, realGroupIds, compact/full labels, and OR/ungrouped matching.
    expect(result.current.selected).toEqual([
      'grp_infra',
      'grp_work',
      UNGROUPED_PROJECT_GROUP_TOKEN,
    ]);
    expect(result.current.scopeKey).toBe('grp_infra,grp_work,ungrouped');
    expect(result.current.active).toBe(true);
    expect(result.current.realGroupIds).toEqual(['grp_infra', 'grp_work']);
    expect(result.current.scopeLabel).toBe('Infra +2');
    expect(result.current.fullScopeLabel).toBe('Infra, Work, Ungrouped');
    expect(result.current.matches(['grp_work'])).toBe(true);
    expect(result.current.matches(['grp_personal'])).toBe(false);
    expect(result.current.matches([])).toBe(true);
    expect(result.current.matches(undefined)).toBe(true);

    // Act by toggling Ungrouped off to leave two groups.
    act(() => result.current.toggle(UNGROUPED_PROJECT_GROUP_TOKEN));
    // Assert two-group label and ungrouped exclusion.
    expect(result.current.selected).toEqual(['grp_infra', 'grp_work']);
    expect(result.current.scopeLabel).toBe('Infra, Work');
    expect(result.current.fullScopeLabel).toBe('Infra, Work');
    expect(result.current.matches([])).toBe(false);
    expect(JSON.parse(localStorage.getItem(PROJECT_GROUPS_STORAGE_KEY) ?? '[]')).toEqual([
      'grp_infra',
      'grp_work',
    ]);

    // Act by isolating a single group via selectOnly.
    act(() => result.current.selectOnly('grp_personal'));
    expect(result.current.selected).toEqual(['grp_personal']);
    expect(result.current.scopeLabel).toBe('Personal');
    expect(result.current.matches(['grp_personal'])).toBe(true);
    expect(result.current.matches(['grp_work'])).toBe(false);

    // Act by resetting back to All groups.
    act(() => result.current.reset());
    expect(result.current.selected).toEqual([]);
    expect(result.current.active).toBe(false);
    expect(result.current.scopeLabel).toBe('All groups');
    expect(result.current.fullScopeLabel).toBe('All groups');
    expect(result.current.matches([])).toBe(true);
    expect(result.current.matches(['grp_work'])).toBe(true);
  });

  // Deletes stale group IDs only after a fresh fetch completes while always preserving 'ungrouped'.
  it('prunes deleted group IDs after fetch while preserving ungrouped', async () => {
    // Arrange a stored selection containing a deleted group, a valid group, and ungrouped.
    localStorage.setItem(
      PROJECT_GROUPS_STORAGE_KEY,
      JSON.stringify(['grp_deleted', 'grp_work', UNGROUPED_PROJECT_GROUP_TOKEN]),
    );
    vi.spyOn(api, 'getProjectGroups').mockResolvedValue(sampleCatalog);
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });

    // Act by mounting and letting the catalog fetch complete.
    const { result } = renderHook(() => useProjectGroupsScope(), {
      wrapper: createWrapper(client),
    });
    await waitFor(() => expect(result.current.selected).toEqual(['grp_work', 'ungrouped']));

    // Assert localStorage was also cleaned up without dropping ungrouped.
    expect(JSON.parse(localStorage.getItem(PROJECT_GROUPS_STORAGE_KEY) ?? '[]')).toEqual([
      'grp_work',
      'ungrouped',
    ]);
    expect(result.current.realGroupIds).toEqual(['grp_work']);
  });

  // Does not prune stored IDs against stale cached data before a fresh mount fetch resolves.
  it('waits for a post-mount fetch before pruning stored group IDs', async () => {
    // Arrange cached catalog data lacking grp_work while the post-mount fetch is still pending.
    localStorage.setItem(PROJECT_GROUPS_STORAGE_KEY, JSON.stringify(['grp_work']));
    let resolveFetch!: (value: ProjectGroupsResponse) => void;
    vi.spyOn(api, 'getProjectGroups').mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveFetch = resolve;
        }),
    );
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    client.setQueryData(['projectGroups'], {
      groups: [],
      ungrouped_count: 0,
      total_project_count: 0,
    });

    // Act by mounting while the fresh fetch is still in flight.
    const { result } = renderHook(() => useProjectGroupsScope(), {
      wrapper: createWrapper(client),
    });

    // Assert stored selection is not prematurely pruned while fetching and hides raw group IDs.
    expect(result.current.selected).toEqual(['grp_work']);
    expect(result.current.groupsResolved).toBe(false);
    expect(result.current.scopeLabel).toBe('1 group');
    expect(result.current.fullScopeLabel).toBe('1 group');

    // Act by resolving the post-mount fetch without grp_work.
    await act(async () => {
      resolveFetch({ groups: [], ungrouped_count: 1, total_project_count: 1 });
    });

    // Assert stale ID is pruned once the fresh fetch settles.
    await waitFor(() => expect(result.current.selected).toEqual([]));
  });
});

describe('project group mutations', () => {
  // Catalog CRUD mutations invalidate shared workspace refresh families while General only updates detail cache.
  it('invalidates workspace families for catalog CRUD and updates project detail cache on General save', async () => {
    // Arrange mocked API calls and a spy on QueryClient.invalidateQueries.
    vi.spyOn(api, 'createProjectGroup').mockResolvedValue({
      id: 'grp_new',
      name: 'New',
      project_count: 0,
    });
    vi.spyOn(api, 'updateProjectGroup').mockResolvedValue({
      id: 'grp_new',
      name: 'Renamed',
      project_count: 0,
    });
    vi.spyOn(api, 'deleteProjectGroup').mockResolvedValue({
      deleted_id: 'grp_new',
      cleared_count: 0,
    });
    vi.spyOn(api, 'updateProjectGeneral').mockResolvedValue({
      key: 'p1',
      name: 'Alpha',
      root_path: '/dev/alpha',
      is_git: true,
      explicit: true,
      has_setup_script: false,
      memory_excluded: false,
      ready_worktrees_count: 0,
      active_chats_count: 0,
      archived_chats_count: 0,
      group_ids: ['grp_new'],
    });
    const client = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
    const invalidate = vi.spyOn(client, 'invalidateQueries');
    const wrapper = createWrapper(client);

    // Act by creating a project group.
    const createHook = renderHook(() => useCreateProjectGroup(), { wrapper });
    await act(async () => {
      await createHook.result.current.mutateAsync('New');
    });
    // Assert creation invalidates catalog, outcomes, tasks, and board families.
    const invalidatedAfterCreate = invalidate.mock.calls.map(([f]) => f?.queryKey?.[0]);
    expect(invalidatedAfterCreate).toContain('projectGroups');
    expect(invalidatedAfterCreate).toContain('outcomes');
    expect(invalidatedAfterCreate).toContain('tasks');
    expect(invalidatedAfterCreate).toContain('board');

    // Act by renaming a project group.
    invalidate.mockClear();
    const updateHook = renderHook(() => useUpdateProjectGroup(), { wrapper });
    await act(async () => {
      await updateHook.result.current.mutateAsync({ id: 'grp_new', name: 'Renamed' });
    });
    // Assert rename invalidates projectGroups.
    expect(invalidate.mock.calls.map(([f]) => f?.queryKey?.[0])).toContain('projectGroups');

    // Act by saving Project settings > General.
    invalidate.mockClear();
    const generalHook = renderHook(() => useUpdateProjectGeneral(), { wrapper });
    await act(async () => {
      await generalHook.result.current.mutateAsync({
        projectKey: 'p1',
        patch: { group_ids: ['grp_new'] },
      });
    });
    // Assert General populates project detail cache without duplicating shell workspace invalidation.
    expect(client.getQueryData(['project', 'p1'])).toMatchObject({ group_ids: ['grp_new'] });
    expect(invalidate).not.toHaveBeenCalled();

    // Act by deleting a project group.
    invalidate.mockClear();
    const deleteHook = renderHook(() => useDeleteProjectGroup(), { wrapper });
    await act(async () => {
      await deleteHook.result.current.mutateAsync('grp_new');
    });
    // Assert deletion invalidates projectGroups.
    expect(invalidate.mock.calls.map(([f]) => f?.queryKey?.[0])).toContain('projectGroups');
  });
});
