import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';
import * as api from '../../api/client';
import type { ProjectGroupsResponse } from '../../api/types';
import ProjectGroupsSettings from './ProjectGroupsSettings';
import SettingsModal from './SettingsModal';

/** Mounts ProjectGroupsSettings with a fresh QueryClient. */
function renderGroupsSettings() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return {
    client,
    ...render(
      <QueryClientProvider client={client}>
        <ConfigProvider theme={{ token: { motion: false } }}>
          <ProjectGroupsSettings />
        </ConfigProvider>
      </QueryClientProvider>,
    ),
  };
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('ProjectGroupsSettings', () => {
  // Creates a group, displays duplicate errors inline, renames with Enter/Escape, and deletes via Popconfirm.
  it('supports create, duplicate error, inline rename (Enter/Escape), hover tooltip, and Popconfirm delete', async () => {
    // Arrange catalog responses and CRUD spies.
    const initial: ProjectGroupsResponse = {
      groups: [
        { id: 'grp_infra', name: 'Infra', project_count: 1, project_names: ['k8s-manifests'] },
        { id: 'grp_work', name: 'Work', project_count: 2, project_names: ['api', 'web'] },
      ],
      ungrouped_count: 0,
      total_project_count: 3,
    };
    vi.spyOn(api, 'getProjectGroups').mockResolvedValue(initial);
    const createSpy = vi
      .spyOn(api, 'createProjectGroup')
      .mockRejectedValueOnce(
        new api.ApiError(409, 'create project group: project group name already exists'),
      )
      .mockResolvedValueOnce({ id: 'grp_side', name: 'Side quests', project_count: 0 });
    const updateSpy = vi
      .spyOn(api, 'updateProjectGroup')
      .mockRejectedValueOnce(
        new api.ApiError(404, 'update project group "grp_work": project group not found'),
      )
      .mockResolvedValueOnce({ id: 'grp_work', name: 'Work-Core', project_count: 2 });
    const deleteSpy = vi
      .spyOn(api, 'deleteProjectGroup')
      .mockResolvedValue({ deleted_id: 'grp_infra', cleared_count: 1 });

    renderGroupsSettings();

    // Assert rows, counts, and assigned-project hover tooltips render.
    expect(await screen.findByText('Infra')).toBeVisible();
    expect(screen.getByText('1 project')).toHaveAttribute('title', 'k8s-manifests');
    expect(screen.getByText('2 projects')).toHaveAttribute('title', 'api, web');

    // Act by submitting a duplicate group name and verifying translated inline alert without raw wrappers.
    const input = screen.getByRole('textbox', { name: 'New group name' });
    const addBtn = screen.getByRole('button', { name: 'Add group' });
    expect(addBtn).toBeDisabled();
    fireEvent.change(input, { target: { value: 'Work' } });
    fireEvent.click(addBtn);
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'A project group with this name already exists.',
    );
    expect(createSpy).toHaveBeenCalledWith('Work');

    // Act by submitting a valid new group name and verifying input clears on success.
    fireEvent.change(input, { target: { value: 'Side quests' } });
    fireEvent.click(addBtn);
    await waitFor(() => expect(createSpy).toHaveBeenCalledWith('Side quests'));
    await waitFor(() => expect(input).toHaveValue(''));

    // Act by starting rename on Work, pressing Escape to cancel, then hitting a wrapped 404 without leaking grp_work.
    fireEvent.click(screen.getByRole('button', { name: 'Rename Work' }));
    const renameInput = screen.getByRole('textbox', { name: 'Rename Work' });
    expect(renameInput).toHaveValue('Work');
    fireEvent.keyDown(renameInput, { key: 'Escape' });
    expect(screen.queryByRole('textbox', { name: 'Rename Work' })).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Rename Work' }));
    const renameInput2 = screen.getByRole('textbox', { name: 'Rename Work' });
    fireEvent.change(renameInput2, { target: { value: 'Work-Core' } });
    fireEvent.keyDown(renameInput2, { key: 'Enter' });
    const renameAlert = await screen.findByRole('alert');
    expect(renameAlert).toHaveTextContent('This project group no longer exists.');
    expect(renameAlert.textContent).not.toContain('grp_work');

    // Act by submitting the rename again and confirming success.
    fireEvent.keyDown(renameInput2, { key: 'Enter' });
    await waitFor(() => expect(updateSpy).toHaveBeenCalledWith('grp_work', 'Work-Core'));

    // Act by clicking Delete on Infra and confirming in Popconfirm showing affected count.
    fireEvent.click(screen.getByRole('button', { name: 'Delete Infra' }));
    await waitFor(() => expect(screen.getByText('Delete Infra?')).toBeVisible());
    expect(
      screen.getByText('Removes this group from 1 project. Projects and chats are not deleted.'),
    ).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Delete group' }));
    await waitFor(() => expect(deleteSpy).toHaveBeenCalledWith('grp_infra'));
  });

  // Displays calm empty state when no project groups exist and mounts under Settings > Project groups tab.
  it('renders empty state and mounts under SettingsModal groups tab immediately after General', async () => {
    // Arrange an empty project groups catalog.
    vi.spyOn(api, 'getProjectGroups').mockResolvedValue({
      groups: [],
      ungrouped_count: 1,
      total_project_count: 1,
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const onSelectTab = vi.fn();

    // Act by rendering SettingsModal on the groups tab.
    render(
      <QueryClientProvider client={client}>
        <ConfigProvider theme={{ token: { motion: false } }}>
          <SettingsModal
            activeTab="groups"
            onSelectTab={onSelectTab}
            sending={['queue', vi.fn()]}
            notifications={{
              enabled: false,
              intervalSeconds: 30,
              setEnabled: vi.fn(),
              setIntervalSeconds: vi.fn(),
            }}
            onClose={vi.fn()}
          />
        </ConfigProvider>
      </QueryClientProvider>,
    );

    // Assert Project groups immediately follows General and renders the empty-catalog creation state.
    const tabs = screen.getAllByRole('tab').map((tab) => tab.textContent);
    expect(tabs.slice(0, 2)).toEqual(['General', 'Project groups']);
    await waitFor(() => {
      expect(screen.getByRole('textbox', { name: 'New group name' })).toBeVisible();
      expect(screen.getByRole('button', { name: 'Add group' })).toBeVisible();
      expect(screen.getByText(/No project groups yet/i)).toBeVisible();
    });
  });

  // Validates normalized Unicode code-point length without truncating supplementary-plane emoji or whitespace.
  it('submits 64-code-point emoji names intact and shows inline validation error for 65 code points', async () => {
    // Arrange a catalog with one existing group and spies for create and rename mutations.
    const initial: ProjectGroupsResponse = {
      groups: [{ id: 'grp_work', name: 'Work', project_count: 1, project_names: ['api'] }],
      ungrouped_count: 0,
      total_project_count: 1,
    };
    const validEmojiName = `🚀${'a'.repeat(63)}`;
    const tooLongName = `🚀${'b'.repeat(64)}`;
    expect(validEmojiName.length).toBe(65);
    expect(Array.from(validEmojiName).length).toBe(64);
    expect(Array.from(tooLongName).length).toBe(65);

    vi.spyOn(api, 'getProjectGroups').mockResolvedValue(initial);
    const createSpy = vi
      .spyOn(api, 'createProjectGroup')
      .mockResolvedValue({ id: 'grp_emoji', name: validEmojiName, project_count: 0 });
    const updateSpy = vi
      .spyOn(api, 'updateProjectGroup')
      .mockResolvedValue({ id: 'grp_work', name: validEmojiName, project_count: 1 });

    renderGroupsSettings();
    expect(await screen.findByText('Work')).toBeVisible();

    // Act by submitting a 65-code-point create name.
    const createInput = screen.getByRole('textbox', { name: 'New group name' });
    expect(createInput).not.toHaveAttribute('maxlength');
    fireEvent.change(createInput, { target: { value: tooLongName } });
    fireEvent.click(screen.getByRole('button', { name: 'Add group' }));

    // Assert inline validation rejects 65 code points without truncating or calling the API.
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Group name must be at most 64 characters.',
    );
    expect(createInput).toHaveValue(tooLongName);
    expect(createSpy).not.toHaveBeenCalled();

    // Act by submitting a 64-code-point emoji name with leading/trailing spaces.
    fireEvent.change(createInput, { target: { value: `  ${validEmojiName}  ` } });
    expect(screen.queryByRole('alert')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Add group' }));

    // Assert the full 64-code-point normalized name submits intact.
    await waitFor(() => expect(createSpy).toHaveBeenCalledWith(validEmojiName));

    // Act by renaming Work to a 65-code-point name, then to the valid 64-code-point emoji name.
    fireEvent.click(screen.getByRole('button', { name: 'Rename Work' }));
    const renameInput = screen.getByRole('textbox', { name: 'Rename Work' });
    expect(renameInput).not.toHaveAttribute('maxlength');
    fireEvent.change(renameInput, { target: { value: tooLongName } });
    fireEvent.keyDown(renameInput, { key: 'Enter' });

    // Assert inline validation rejects the oversized rename without truncating input.
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Group name must be at most 64 characters.',
    );
    expect(renameInput).toHaveValue(tooLongName);
    expect(updateSpy).not.toHaveBeenCalled();

    // Act by replacing with the valid 64-code-point emoji name and pressing Enter.
    fireEvent.change(renameInput, { target: { value: ` ${validEmojiName} ` } });
    fireEvent.keyDown(renameInput, { key: 'Enter' });

    // Assert the full normalized emoji name submits intact.
    await waitFor(() => expect(updateSpy).toHaveBeenCalledWith('grp_work', validEmojiName));
  });
});
