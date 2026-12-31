import { QueryClient, QueryClientProvider, type UseQueryResult } from '@tanstack/react-query';
import {
  cleanup,
  createEvent,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import * as api from '../../api/client';
import type { ProjectGroupsResponse } from '../../api/types';
import {
  ALL_PROJECT_GROUPS_LABEL,
  normalizeProjectGroupTokens,
  type ProjectGroupsScope,
  UNGROUPED_PROJECT_GROUP_LABEL,
  UNGROUPED_PROJECT_GROUP_TOKEN,
} from '../../state/useProjectGroups';
import { ProjectGroupPicker } from './ProjectGroupPicker';
import { ProjectGroupSwitcher, type ProjectGroupSwitcherMode } from './ProjectGroupSwitcher';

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

/** Interactive test harness wrapping ProjectGroupSwitcher with controlled scope state. */
function SwitcherHarness({
  initialSelected = [],
  mode = 'full',
  catalogData = sampleCatalog,
  isPending = false,
  isError = false,
  refetch = vi.fn(),
  onManageGroups = vi.fn(),
}: {
  initialSelected?: string[];
  mode?: ProjectGroupSwitcherMode;
  catalogData?: ProjectGroupsResponse;
  isPending?: boolean;
  isError?: boolean;
  refetch?: () => void;
  onManageGroups?: () => void;
}) {
  const [selected, setSelected] = useState<string[]>(() =>
    normalizeProjectGroupTokens(initialSelected),
  );
  const labels = selected.map((token) =>
    token === UNGROUPED_PROJECT_GROUP_TOKEN
      ? UNGROUPED_PROJECT_GROUP_LABEL
      : (catalogData.groups.find((g) => g.id === token)?.name ?? token),
  );
  const fullScopeLabel = labels.length === 0 ? ALL_PROJECT_GROUPS_LABEL : labels.join(', ');
  const scopeLabel =
    labels.length === 0
      ? ALL_PROJECT_GROUPS_LABEL
      : labels.length <= 2
        ? fullScopeLabel
        : `${labels[0]} +${labels.length - 1}`;
  const scope: ProjectGroupsScope = {
    catalog: {
      data: isPending || isError ? undefined : catalogData,
      isPending,
      isError,
      error: isError ? new Error('Catalog unavailable') : null,
      refetch,
    } as unknown as UseQueryResult<ProjectGroupsResponse>,
    selected,
    scopeKey: selected.join(','),
    active: selected.length > 0,
    realGroupIds: selected.filter((t) => t !== UNGROUPED_PROJECT_GROUP_TOKEN),
    scopeLabel,
    fullScopeLabel,
    toggle: (token) =>
      setSelected((prev) =>
        prev.includes(token)
          ? prev.filter((item) => item !== token)
          : normalizeProjectGroupTokens([...prev, token]),
      ),
    selectOnly: (token) => setSelected([token]),
    reset: () => setSelected([]),
    matches: () => true,
  };
  return (
    <ConfigProvider theme={{ token: { motion: false } }}>
      <ProjectGroupSwitcher scope={scope} mode={mode} onManageGroups={onManageGroups} />
    </ConfigProvider>
  );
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
});

describe('ProjectGroupSwitcher', () => {
  // Multi-select checkboxes, Only isolation, Ungrouped, search filter, Reset, clear button, and Manage groups link.
  it('supports multi-select, Only isolation, Ungrouped, search, reset, and Manage groups navigation', async () => {
    // Arrange the switcher in full mode with an observable Manage groups callback.
    const onManageGroups = vi.fn();
    render(<SwitcherHarness onManageGroups={onManageGroups} />);

    // Assert default unscoped trigger renders All groups without clear button.
    const trigger = screen.getByRole('button', { name: 'Project groups: All groups' });
    expect(trigger).toHaveTextContent('All groups');
    expect(screen.queryByRole('button', { name: 'Show all project groups' })).toBeNull();

    // Act by opening the popover and selecting Work and Infra.
    fireEvent.click(trigger);
    const dialog = await screen.findByRole('dialog', { name: 'Project groups' });
    await waitFor(() => expect(dialog).toBeVisible());
    const searchInput = within(dialog).getByRole('searchbox', { name: 'Filter groups' });
    expect(searchInput).toHaveFocus();
    expect(within(dialog).getByRole('button', { name: /All groups/ })).toHaveTextContent('6');

    fireEvent.click(screen.getByRole('checkbox', { name: 'Work' }));
    fireEvent.click(screen.getByRole('checkbox', { name: 'Infra' }));

    // Assert trigger displays both selected groups and exposes the external clear button.
    expect(trigger).toHaveTextContent('Infra, Work');
    expect(trigger).toHaveAttribute('data-filtered', 'true');
    expect(trigger).toHaveAttribute('title', 'Project groups: Infra, Work');
    const clearBtn = screen.getByRole('button', { name: 'Show all project groups' });
    expect(clearBtn).toBeVisible();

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
    expect(trigger).toHaveTextContent('Ungrouped');

    // Act by clearing via the external × button.
    fireEvent.click(screen.getByRole('button', { name: 'Show all project groups' }));
    expect(trigger).toHaveTextContent('All groups');
    expect(screen.queryByRole('button', { name: 'Show all project groups' })).toBeNull();

    // Act by reopening, selecting Personal, then clicking Reset inside footer.
    fireEvent.click(trigger);
    fireEvent.click(await screen.findByRole('checkbox', { name: 'Personal' }));
    fireEvent.click(screen.getByRole('button', { name: 'Reset' }));
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Project groups' })).toBeNull(),
    );
    expect(trigger).toHaveTextContent('All groups');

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
    // Arrange an open popover.
    render(<SwitcherHarness />);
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

  // Compact icon and no-reset modes omit the external reset control while exposing full accessible scope info.
  it('renders compact icon and no-reset modes accurately', () => {
    // Arrange an active two-group selection in icon mode.
    const { rerender } = render(
      <SwitcherHarness initialSelected={['grp_infra', 'grp_work']} mode="icon" />,
    );
    const iconTrigger = screen.getByRole('button', { name: 'Project groups: Infra, Work' });
    expect(iconTrigger).toHaveAttribute('data-filtered', 'true');
    expect(iconTrigger).toHaveAttribute('title', 'Project groups: Infra, Work');
    expect(iconTrigger).toHaveTextContent('2');
    expect(iconTrigger).not.toHaveTextContent('Infra');
    expect(screen.queryByRole('button', { name: 'Show all project groups' })).toBeNull();

    // Act by stepping up to no-reset mode (480px..539px).
    rerender(<SwitcherHarness initialSelected={['grp_infra', 'grp_work']} mode="no-reset" />);
    const labeledTrigger = screen.getByRole('button', { name: 'Project groups: Infra, Work' });
    expect(labeledTrigger).toHaveTextContent('Infra, Work');
    expect(screen.queryByRole('button', { name: 'Show all project groups' })).toBeNull();
  });

  // Error state surfaces retry without losing footer Manage groups access.
  it('shows Retry on catalog error and empty hint when catalog has no groups', async () => {
    // Arrange an errored catalog.
    const refetch = vi.fn();
    const { rerender } = render(<SwitcherHarness isError refetch={refetch} />);
    fireEvent.click(screen.getByRole('button', { name: 'Project groups: All groups' }));
    await waitFor(() => expect(screen.getByText('Catalog unavailable')).toBeVisible());
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(refetch).toHaveBeenCalledOnce();

    // Act by switching to an empty catalog with zero ungrouped projects.
    rerender(
      <SwitcherHarness catalogData={{ groups: [], ungrouped_count: 0, total_project_count: 0 }} />,
    );
    await waitFor(() => expect(screen.getByText('No project groups yet')).toBeVisible());
  });
});

describe('ProjectGroupPicker', () => {
  // Renders removable tags, filters choices, toggles selection, and invokes Manage groups link.
  it('supports tag removal, searchable multi-select, Escape focus restore, and Manage groups link', async () => {
    // Arrange a controlled picker backed by the project groups catalog.
    vi.spyOn(api, 'getProjectGroups').mockResolvedValue(sampleCatalog);
    const onManageGroups = vi.fn();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });

    render(<PickerHost client={client} onManageGroups={onManageGroups} />);

    // Assert initially selected tag renders with remove button.
    const combobox = await screen.findByRole('combobox', { name: 'Project groups' });
    await waitFor(() => expect(screen.getByRole('button', { name: 'Remove Work' })).toBeVisible());

    // Act by opening the picker dropdown and adding Infra.
    fireEvent.click(combobox);
    const search = await screen.findByRole('searchbox', { name: 'Filter groups' });
    fireEvent.change(search, { target: { value: 'inf' } });
    fireEvent.click(screen.getByRole('checkbox', { name: 'Infra' }));
    expect(screen.getByRole('button', { name: 'Remove Infra' })).toBeVisible();

    // Act by pressing Escape to close dropdown and restore combobox focus.
    fireEvent.keyDown(document, { key: 'Escape' });
    await waitFor(() => expect(screen.queryByRole('listbox')).toBeNull());
    expect(combobox).toHaveFocus();

    // Act by removing both tags inline and confirming placeholder returns.
    fireEvent.click(screen.getByRole('button', { name: 'Remove Work' }));
    fireEvent.click(screen.getByRole('button', { name: 'Remove Infra' }));
    expect(screen.getByText('Select project groups…')).toBeVisible();

    // Act by reopening and clicking Manage groups in Settings….
    fireEvent.click(combobox);
    fireEvent.click(await screen.findByRole('button', { name: 'Manage groups in Settings…' }));
    expect(onManageGroups).toHaveBeenCalledOnce();
  });

  // Focused nested remove buttons activate natively on Enter and Space without opening the dropdown.
  it('removes tags via Enter and Space on focused remove buttons without opening the popup', async () => {
    // Arrange a picker with two initially selected tags and a closed dropdown.
    vi.spyOn(api, 'getProjectGroups').mockResolvedValue(sampleCatalog);
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <PickerHost
        client={client}
        initialIds={['grp_infra', 'grp_work']}
        onManageGroups={vi.fn()}
      />,
    );

    const removeInfra = await screen.findByRole('button', { name: 'Remove Infra' });
    const removeWork = await screen.findByRole('button', { name: 'Remove Work' });

    // Act by focusing Remove Infra and activating it with Enter.
    removeInfra.focus();
    const enterEvent = createEvent.keyDown(removeInfra, { key: 'Enter' });
    fireEvent(removeInfra, enterEvent);
    if (!enterEvent.defaultPrevented) {
      fireEvent.click(removeInfra);
    }

    // Assert Enter was not intercepted, the tag was removed, and the dropdown stayed closed.
    expect(enterEvent.defaultPrevented).toBe(false);
    expect(screen.queryByRole('button', { name: 'Remove Infra' })).toBeNull();
    expect(screen.queryByRole('listbox')).toBeNull();

    // Act by focusing Remove Work and activating it with Space.
    removeWork.focus();
    const spaceEvent = createEvent.keyDown(removeWork, { key: ' ' });
    fireEvent(removeWork, spaceEvent);
    if (!spaceEvent.defaultPrevented) {
      fireEvent.click(removeWork);
    }

    // Assert Space was not intercepted, the second tag was removed, and the dropdown stayed closed.
    expect(spaceEvent.defaultPrevented).toBe(false);
    expect(screen.queryByRole('button', { name: 'Remove Work' })).toBeNull();
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(screen.getByText('Select project groups…')).toBeVisible();

    // Act by pressing Enter directly on the combobox trigger itself.
    const combobox = screen.getByRole('combobox', { name: 'Project groups' });
    combobox.focus();
    fireEvent.keyDown(combobox, { key: 'Enter' });

    // Assert direct trigger activation still opens the dropdown.
    expect(await screen.findByRole('searchbox', { name: 'Filter groups' })).toBeInTheDocument();
  });
});
