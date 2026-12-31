import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import * as api from '../../api/client';
import type { ProjectGroupsResponse } from '../../api/types';
import {
  ALL_PROJECT_GROUPS_LABEL,
  type ProjectGroupsScope,
  useProjectGroupsScope,
} from '../../state/useProjectGroups';
import { ProjectGroupPicker } from './ProjectGroupPicker';
import { ProjectGroupSwitcher } from './ProjectGroupSwitcher';

/** Sample catalog used across switcher and picker scenarios. */
const sampleCatalog: ProjectGroupsResponse = {
  groups: [
    { id: 'grp_infra', name: 'Infra', project_count: 2, project_names: ['api', 'k8s'] },
    { id: 'grp_personal', name: 'Personal', project_count: 1, project_names: ['blog'] },
    { id: 'grp_work', name: 'Work', project_count: 3, project_names: ['api', 'docs', 'web'] },
  ],
  ungrouped_count: 2,
  total_project_count: 6,
};

/** Mounts ProjectGroupSwitcher wired to the real useProjectGroupsScope hook. */
function LiveSwitcher({ onManageGroups = vi.fn() }: { onManageGroups?: () => void }) {
  const scope = useProjectGroupsScope();
  return <ProjectGroupSwitcher scope={scope} onManageGroups={onManageGroups} />;
}

/** Builds a fixed ProjectGroupsScope fixture with spy callbacks for isolated presentation tests. */
function fixedScope(overrides: Partial<ProjectGroupsScope> = {}): ProjectGroupsScope {
  return {
    catalog: {
      groups: sampleCatalog.groups,
      ungroupedCount: sampleCatalog.ungrouped_count,
      totalProjectCount: sampleCatalog.total_project_count,
      isPending: false,
      isError: false,
      error: null,
      refetch: vi.fn().mockResolvedValue(undefined),
    },
    selected: [],
    scopeKey: '',
    active: false,
    realGroupIds: [],
    scopeLabel: ALL_PROJECT_GROUPS_LABEL,
    fullScopeLabel: ALL_PROJECT_GROUPS_LABEL,
    groupsResolved: true,
    toggle: vi.fn(),
    selectOnly: vi.fn(),
    reset: vi.fn(),
    matches: () => true,
    ...overrides,
  };
}

/** Controlled host for testing ProjectGroupPicker selection and link flows. */
function PickerHost({
  client,
  initialIds = ['grp_work'],
  onManageGroups,
}: {
  client: QueryClient;
  initialIds?: string[];
  onManageGroups: () => void;
}) {
  const [ids, setIds] = useState<string[]>(initialIds);
  return (
    <QueryClientProvider client={client}>
      <ConfigProvider theme={{ token: { motion: false } }}>
        <ProjectGroupPicker
          value={ids}
          onChange={setIds}
          ariaLabel="Project groups"
          onManageGroups={onManageGroups}
        />
      </ConfigProvider>
    </QueryClientProvider>
  );
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  localStorage.clear();
});

describe('ProjectGroupSwitcher', () => {
  // Group selection, isolation, filtering, reset, and settings navigation.
  it('supports multi-select, Only isolation, Ungrouped, search, reset, and Manage groups navigation', async () => {
    // Arrange the switcher wired to the real scope hook and a mocked catalog response.
    vi.spyOn(api, 'getProjectGroups').mockResolvedValue(sampleCatalog);
    const onManageGroups = vi.fn();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={client}>
        <ConfigProvider theme={{ token: { motion: false } }}>
          <LiveSwitcher onManageGroups={onManageGroups} />
        </ConfigProvider>
      </QueryClientProvider>,
    );

    // Assert the unfiltered icon has no count.
    const trigger = screen.getByRole('button', { name: 'Project groups: All groups' });
    expect(trigger).toHaveTextContent(/^$/);

    // Act by opening the popover and selecting Work and Infra.
    fireEvent.click(trigger);
    const dialog = await screen.findByRole('dialog', { name: 'Project groups' });
    await waitFor(() => expect(dialog).toBeVisible());
    const searchInput = within(dialog).getByRole('searchbox', { name: 'Filter groups' });
    expect(searchInput).toHaveFocus();
    await waitFor(() =>
      expect(within(dialog).getByRole('button', { name: /All groups/ })).toHaveTextContent('6'),
    );

    fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Work' }));
    fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Infra' }));

    // Assert the badge counts groups and the tooltip lists their names.
    expect(trigger).toHaveTextContent(/^2$/);
    expect(trigger).toHaveAttribute('title', 'Project groups: Infra, Work');

    // Act by filtering groups in the search input and confirming empty state on non-match.
    fireEvent.change(searchInput, { target: { value: 'zz-nope' } });
    expect(screen.getByText('No matching groups')).toBeVisible();
    fireEvent.change(searchInput, { target: { value: 'ungroup' } });
    expect(screen.getByRole('checkbox', { name: 'Ungrouped' })).toBeVisible();

    // Act by clicking Only on Ungrouped to isolate it and close the popover.
    fireEvent.click(screen.getByRole('button', { name: 'Only Ungrouped' }));
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Project groups' })).toBeNull(),
    );
    expect(trigger).toHaveAccessibleName('Project groups: Ungrouped');
    expect(trigger).toHaveTextContent(/^1$/);

    // Act by resetting inside the popover.
    fireEvent.click(trigger);
    fireEvent.click(await screen.findByRole('button', { name: 'Reset' }));
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Project groups' })).toBeNull(),
    );
    expect(trigger).toHaveAccessibleName('Project groups: All groups');
    expect(trigger).toHaveTextContent(/^$/);

    // Act by reopening and clicking Manage groups… link.
    fireEvent.click(trigger);
    fireEvent.click(await screen.findByRole('button', { name: 'Manage groups…' }));
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Project groups' })).toBeNull(),
    );
    expect(onManageGroups).toHaveBeenCalledOnce();
  });

  // Escape dismisses the open popover and restores keyboard focus to the trigger button.
  it('closes on Escape and restores focus to the trigger', async () => {
    // Arrange an open popover with a fixed scope.
    render(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <ProjectGroupSwitcher scope={fixedScope()} onManageGroups={vi.fn()} />
      </ConfigProvider>,
    );
    const trigger = screen.getByRole('button', { name: 'Project groups: All groups' });
    fireEvent.click(trigger);
    await screen.findByRole('dialog', { name: 'Project groups' });

    // Act by pressing Escape.
    fireEvent.keyDown(document, { key: 'Escape' });

    // Assert popover closes and focus returns to trigger.
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Project groups' })).toBeNull(),
    );
    expect(trigger).toHaveFocus();
  });

  // Error state surfaces retry without losing footer Manage groups access.
  it('shows Retry on catalog error and empty hint when catalog has no groups', async () => {
    // Arrange an errored catalog projection with a refetch spy.
    const refetch = vi.fn().mockResolvedValue(undefined);
    const errorScope = fixedScope({
      catalog: {
        groups: [],
        ungroupedCount: 0,
        totalProjectCount: 0,
        isPending: false,
        isError: true,
        error: null,
        refetch,
      },
    });
    const { rerender } = render(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <ProjectGroupSwitcher scope={errorScope} onManageGroups={vi.fn()} />
      </ConfigProvider>,
    );

    // Act by opening the popover and clicking Retry.
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: All groups' }));
    await waitFor(() => expect(screen.getByText('Data unavailable')).toBeVisible());
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(refetch).toHaveBeenCalledOnce();

    // Act by switching to an empty catalog with zero ungrouped projects.
    rerender(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <ProjectGroupSwitcher
          scope={fixedScope({
            catalog: {
              groups: [],
              ungroupedCount: 0,
              totalProjectCount: 0,
              isPending: false,
              isError: false,
              error: null,
              refetch,
            },
          })}
          onManageGroups={vi.fn()}
        />
      </ConfigProvider>,
    );

    // Assert calm empty-catalog feedback renders.
    await waitFor(() => expect(screen.getByText('No project groups yet')).toBeVisible());
  });
});

describe('ProjectGroupPicker', () => {
  // Renders sibling removable tags, dialog disclosure semantics, Escape focus restore, and Manage groups link.
  it('supports sibling tag removal, named dialog multi-select, Escape focus restore, and Manage groups link', async () => {
    // Arrange a controlled picker backed by the project groups catalog.
    vi.spyOn(api, 'getProjectGroups').mockResolvedValue(sampleCatalog);
    const onManageGroups = vi.fn();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });

    render(<PickerHost client={client} onManageGroups={onManageGroups} />);

    // Assert disclosure button carries dialog semantics and selected tag remove button is a sibling, not a descendant.
    const disclosure = await screen.findByRole('button', { name: 'Project groups' });
    expect(disclosure).toHaveAttribute('aria-haspopup', 'dialog');
    expect(disclosure).toHaveAttribute('aria-expanded', 'false');
    const removeWork = await screen.findByRole('button', { name: 'Remove Work' });
    expect(removeWork).toBeVisible();
    expect(disclosure.contains(removeWork)).toBe(false);

    // Act by opening the picker dialog and adding Infra.
    fireEvent.click(disclosure);
    const dialog = await screen.findByRole('dialog', { name: 'Project groups' });
    expect(disclosure).toHaveAttribute('aria-expanded', 'true');
    expect(disclosure).toHaveAttribute('aria-controls', dialog.id);
    const search = within(dialog).getByRole('searchbox', { name: 'Filter groups' });
    fireEvent.change(search, { target: { value: 'inf' } });
    fireEvent.click(within(dialog).getByRole('checkbox', { name: 'Infra' }));
    expect(screen.getByRole('button', { name: 'Remove Infra' })).toBeVisible();

    // Act by pressing Escape to close dialog and restore disclosure focus.
    fireEvent.keyDown(document, { key: 'Escape' });
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Project groups' })).toBeNull(),
    );
    expect(disclosure).toHaveAttribute('aria-expanded', 'false');
    expect(disclosure).toHaveFocus();

    // Act by removing both tags inline and confirming dialog stays closed and placeholder returns.
    fireEvent.click(screen.getByRole('button', { name: 'Remove Work' }));
    fireEvent.click(screen.getByRole('button', { name: 'Remove Infra' }));
    expect(screen.queryByRole('dialog', { name: 'Project groups' })).toBeNull();
    expect(screen.getByText('Select project groups…')).toBeVisible();

    // Act by opening with ArrowDown on the disclosure button and clicking Manage groups in Settings….
    disclosure.focus();
    fireEvent.keyDown(disclosure, { key: 'ArrowDown' });
    fireEvent.click(await screen.findByRole('button', { name: 'Manage groups in Settings…' }));
    expect(onManageGroups).toHaveBeenCalledOnce();
  });

  // Never exposes raw group IDs while catalog names are still pending.
  it('shows a count label instead of raw group IDs while catalog is loading', () => {
    // Arrange a pending catalog fetch with two pre-selected group IDs.
    vi.spyOn(api, 'getProjectGroups').mockReturnValue(new Promise(() => {}));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });

    // Act by rendering the picker before the catalog resolves.
    render(
      <PickerHost
        client={client}
        initialIds={['grp_infra', 'grp_work']}
        onManageGroups={vi.fn()}
      />,
    );

    // Assert a clean group count renders with zero raw grp_ identifiers.
    const disclosure = screen.getByRole('button', { name: 'Project groups' });
    expect(disclosure).toHaveTextContent('2 groups');
    expect(document.body.textContent).not.toContain('grp_infra');
    expect(document.body.textContent).not.toContain('grp_work');
  });
});
