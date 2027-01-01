import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { expect, it } from 'vitest';
import type { TaskCard, Worktree, WorktreeGitStatus } from '../api/types';
import { action, alpha, beta, fleet, project } from '../test/lifecycle';
import { ALPHA_PROJECT, browse } from '../test/shell';

// Verified clean and merged Git status for a managed worktree.
const cleanMergedStatus: WorktreeGitStatus = {
  modified_count: 0,
  untracked_count: 0,
  dirty_submodules: false,
  ignored_present: false,
  unpushed_count: 0,
  detached_unreferenced_commits: false,
  locked: false,
  head_oid: 'oid-compaction-1',
  merged: true,
  can_delete_branch: true,
};

// Fixture task type matching fleet()'s in-memory workspace helper.
type FleetTask = typeof alpha & { cwd?: string; worktree?: TaskCard['worktree'] };

// Managed worktree card fixture representing the last chat in its checkout.
function managedWorktreeTask(
  overrides: Partial<NonNullable<TaskCard['worktree']>> = {},
  taskOverrides: Partial<FleetTask> = {},
): FleetTask {
  const path = '/work/state/worktrees/subfleet-go-compaction-4f9a';
  return {
    ...alpha,
    physical_cwd: path,
    cwd: path,
    worktree: {
      id: 'wt_compaction',
      path,
      branch: 'compaction',
      is_linked: true,
      ownership: 'managed',
      chat_count: 1,
      removed: false,
      ...overrides,
    },
    ...taskOverrides,
  };
}

// Live worktree listing entry returned by GET /projects/{key}/worktrees.
function liveWorktree(overrides: Partial<Worktree> = {}): Worktree {
  return {
    id: 'wt_compaction',
    project_key: project,
    path: '/work/state/worktrees/subfleet-go-compaction-4f9a',
    branch: 'compaction',
    ownership: 'managed',
    chat_count: 1,
    active_chat_count: 1,
    running_count: 0,
    missing_on_disk: false,
    status: cleanMergedStatus,
    ...overrides,
  };
}

// Intercepts project worktree inspection and managed removal calls alongside fleet().
function worktreeFleet(
  tasks: FleetTask[],
  options: {
    worktrees?: () => Response | Promise<Response>;
    remove?: (params: URLSearchParams) => Response | Promise<Response>;
  } = {},
) {
  const removedCalls: URLSearchParams[] = [];
  const statusCalls: string[] = [];
  const workspace = fleet(tasks, {
    intercept: (path) => {
      const [url = '', query] = path.split('?');
      const params = new URLSearchParams(query);
      if (url === `projects/${project}/worktrees`) {
        statusCalls.push(path);
        if (options.worktrees) return options.worktrees();
        return Response.json({
          project: ALPHA_PROJECT,
          main: {
            project_key: project,
            path: ALPHA_PROJECT.path ?? '/work/alpha',
            branch: 'main',
            is_main: true,
            chat_count: 0,
            running_count: 0,
            missing_on_disk: false,
          },
          worktrees: [liveWorktree()],
        });
      }
      if (url === `projects/${project}/worktrees/wt_compaction`) {
        removedCalls.push(params);
        if (options.remove) return options.remove(params);
        const deleteBranch = params.has('delete_branch_name');
        return Response.json({
          worktree_id: 'wt_compaction',
          removed: true,
          branch_deleted: deleteBranch,
          affected_task_ids: [],
        });
      }
      return undefined;
    },
  });
  return { ...workspace, removedCalls, statusCalls };
}

// Last chat on a managed worktree opens the delete modal with opt-in worktree removal unchecked by default.
it('defaults worktree removal to unchecked and deletes chat only when left unchecked', async () => {
  // Arrange an idle last chat on a managed worktree alongside a neighbor.
  const task = managedWorktreeTask();
  const { items, removedCalls, statusCalls } = worktreeFleet([task, beta]);
  browse(`/tasks/${task.id}`);

  // Act by triggering Delete permanently from the sidebar row menu.
  await action('Actions for Plan migration', 'Delete permanently');

  // Assert the modal opens with the worktree option unchecked and does not inspect Git yet.
  const dialog = await screen.findByRole('dialog');
  const removeBox = within(dialog).getByRole('checkbox', {
    name: /Also remove worktree from disk/,
  });
  expect(removeBox).not.toBeChecked();
  expect(dialog).toHaveTextContent('compaction');
  expect(dialog).toHaveTextContent(
    /Repository files and local changes on disk will not be affected/,
  );
  expect(statusCalls).toHaveLength(0);

  // Act by confirming chat-only deletion.
  fireEvent.click(within(dialog).getByRole('button', { name: 'Delete permanently' }));

  // Assert only the chat was deleted and the worktree API was never called.
  await waitFor(() => expect(items.has(task.id)).toBe(false));
  expect(removedCalls).toHaveLength(0);
});

// Opting into worktree and merged-branch removal from the chat header deletes the chat then the worktree.
it('deletes chat, managed worktree, and optional merged branch from the open chat header', async () => {
  // Arrange an open chat that is the last chat on a clean merged managed worktree.
  const task = managedWorktreeTask();
  const { items, removedCalls } = worktreeFleet([task, beta]);
  browse(`/tasks/${task.id}`);

  // Act from the open chat header Delete permanently icon button.
  fireEvent.click(await screen.findByRole('button', { name: 'Delete permanently' }));

  const dialog = await screen.findByRole('dialog');
  fireEvent.click(within(dialog).getByRole('checkbox', { name: /Also remove worktree from disk/ }));

  // Assert Git status exposes merged-branch deletion and updates confirmation text.
  const branchBox = await within(dialog).findByRole('checkbox', {
    name: 'Delete local branch compaction',
  });
  expect(branchBox).not.toBeChecked();
  fireEvent.click(branchBox);
  expect(dialog).toHaveTextContent(
    /Subfleet history, this worktree directory, and local branch compaction will be removed permanently/,
  );

  // Act by confirming combined deletion.
  fireEvent.click(within(dialog).getByRole('button', { name: 'Delete chat & worktree' }));

  // Assert both the chat and the managed worktree (with branch consent) were removed.
  await waitFor(() => expect(items.has(task.id)).toBe(false));
  await waitFor(() => expect(removedCalls).toHaveLength(1));
  expect(removedCalls[0]?.get('delete_branch_name')).toBe('compaction');
  expect(removedCalls[0]?.get('expected_branch_oid')).toBe('oid-compaction-1');
  expect(removedCalls[0]?.has('force_discard_uncommitted')).toBe(false);
});

// Archived last chat on a managed worktree also offers worktree removal.
it('offers worktree removal when deleting an archived last chat', async () => {
  // Arrange an archived chat as the only chat on its managed worktree.
  const task = managedWorktreeTask({}, { archived: true });
  const { items, removedCalls } = worktreeFleet([task, beta]);
  browse(`/tasks/${task.id}`);

  // Act from the archived chat header delete trigger.
  fireEvent.click(await screen.findByRole('button', { name: 'Delete permanently' }));

  const dialog = await screen.findByRole('dialog');
  fireEvent.click(within(dialog).getByRole('checkbox', { name: /Also remove worktree from disk/ }));
  await within(dialog).findByRole('checkbox', { name: 'Delete local branch compaction' });
  fireEvent.click(within(dialog).getByRole('button', { name: 'Delete chat & worktree' }));

  // Assert both the archived chat and the managed worktree are deleted.
  await waitFor(() => expect(items.has(task.id)).toBe(false));
  await waitFor(() => expect(removedCalls).toHaveLength(1));
});

// Dirty and unpushed worktrees require discard consent while allowing fallback to chat-only deletion.
it('guards dirty worktree removal with discard consent and unlocks chat-only deletion on uncheck', async () => {
  // Arrange a managed worktree with uncommitted changes, unpushed commits, and ignored files.
  const task = managedWorktreeTask();
  const { items, removedCalls } = worktreeFleet([task, beta], {
    worktrees: () =>
      Response.json({
        project: ALPHA_PROJECT,
        main: {
          project_key: project,
          path: ALPHA_PROJECT.path ?? '/work/alpha',
          branch: 'main',
          is_main: true,
          chat_count: 0,
          running_count: 0,
          missing_on_disk: false,
        },
        worktrees: [
          liveWorktree({
            status: {
              ...cleanMergedStatus,
              modified_count: 2,
              untracked_count: 1,
              ignored_present: true,
              unpushed_count: 1,
              merged: false,
              can_delete_branch: false,
            },
          }),
        ],
      }),
  });
  browse(`/tasks/${task.id}`);

  // Act by enabling worktree removal in the delete modal.
  await action('Actions for Plan migration', 'Delete permanently');
  const dialog = await screen.findByRole('dialog');
  const removeBox = within(dialog).getByRole('checkbox', {
    name: /Also remove worktree from disk/,
  });
  fireEvent.click(removeBox);

  // Assert dirty/unpushed warnings appear and deletion stays disabled until discard consent is checked.
  const discardBox = await within(dialog).findByRole('checkbox', {
    name: 'Discard uncommitted files',
  });
  expect(discardBox).not.toBeChecked();
  expect(dialog).toHaveTextContent(/2 modified/);
  expect(dialog).toHaveTextContent(/1 untracked/);
  expect(dialog).toHaveTextContent(/1 unpushed commit\./);
  expect(dialog).toHaveTextContent(/Ignored files will also be removed/);
  expect(within(dialog).queryByRole('checkbox', { name: /Delete local branch/ })).toBeNull();
  expect(within(dialog).getByRole('button', { name: 'Delete chat & worktree' })).toBeDisabled();

  // Act by unchecking worktree removal and verifying chat-only deletion is immediately unlocked.
  fireEvent.click(removeBox);
  expect(within(dialog).getByRole('button', { name: 'Delete permanently' })).toBeEnabled();

  // Act by re-enabling worktree removal, acknowledging discard, and confirming.
  fireEvent.click(removeBox);
  fireEvent.click(
    await within(dialog).findByRole('checkbox', { name: 'Discard uncommitted files' }),
  );
  const confirm = within(dialog).getByRole('button', { name: 'Delete chat & worktree' });
  expect(confirm).toBeEnabled();
  fireEvent.click(confirm);

  // Assert force_discard_uncommitted was passed to worktree removal.
  await waitFor(() => expect(items.has(task.id)).toBe(false));
  await waitFor(() => expect(removedCalls).toHaveLength(1));
  expect(removedCalls[0]?.get('force_discard_uncommitted')).toBe('true');
});

// Locked checkouts and concurrent second chats block worktree removal without blocking chat-only deletion.
it.each([
  {
    name: 'locked checkout',
    tree: liveWorktree({ status: { ...cleanMergedStatus, locked: true } }),
    expectedText: /This checkout is locked/i,
  },
  {
    name: 'concurrent second chat',
    tree: liveWorktree({ chat_count: 2 }),
    expectedText: /Another chat is using this worktree/i,
  },
])('blocks worktree removal on $name until unchecked', async ({ tree, expectedText }) => {
  // Arrange a task whose live worktree inspection discovers a blocker.
  const task = managedWorktreeTask();
  worktreeFleet([task, beta], {
    worktrees: () =>
      Response.json({
        project: ALPHA_PROJECT,
        main: {
          project_key: project,
          path: ALPHA_PROJECT.path ?? '/work/alpha',
          branch: 'main',
          is_main: true,
          chat_count: 0,
          running_count: 0,
          missing_on_disk: false,
        },
        worktrees: [tree],
      }),
  });
  browse(`/tasks/${task.id}`);

  // Act by opting into worktree removal.
  await action('Actions for Plan migration', 'Delete permanently');
  const dialog = await screen.findByRole('dialog');
  const removeBox = within(dialog).getByRole('checkbox', {
    name: /Also remove worktree from disk/,
  });
  fireEvent.click(removeBox);

  // Assert the blocker disables worktree deletion and unchecking re-enables chat-only deletion.
  await within(dialog).findByText(expectedText);
  expect(within(dialog).getByRole('button', { name: 'Delete chat & worktree' })).toBeDisabled();
  fireEvent.click(removeBox);
  expect(within(dialog).getByRole('button', { name: 'Delete permanently' })).toBeEnabled();
});

// Active chats combine Stop & Delete with managed worktree removal in sequence.
it('stops an active chat before deleting it and removing its managed worktree', async () => {
  // Arrange a running chat with active subagents on its last managed worktree.
  const task = managedWorktreeTask({}, { status: 'working', active_count: 2 });
  const { calls, items, removedCalls } = worktreeFleet([task, beta]);
  browse(`/tasks/${task.id}`);

  // Act by opening delete confirmation and opting into worktree removal.
  await action('Actions for Plan migration', 'Delete permanently');
  const dialog = await screen.findByRole('dialog');
  expect(dialog).toHaveTextContent(/Active managed chats and Subfleet subagents will be stopped/);
  fireEvent.click(within(dialog).getByRole('checkbox', { name: /Also remove worktree from disk/ }));
  await within(dialog).findByRole('checkbox', { name: 'Delete local branch compaction' });
  fireEvent.click(within(dialog).getByRole('button', { name: 'Stop & Delete with worktree' }));

  // Assert stop_active=true was sent for the task and the worktree was then removed.
  await waitFor(() => expect(items.has(task.id)).toBe(false));
  await waitFor(() => expect(removedCalls).toHaveLength(1));
  expect(calls.some(([path]) => path === `tasks/${task.id}?stop_active=true`)).toBe(true);
});

// Partial failure keeps the shell modal open so the user can acknowledge a dirty conflict and retry.
it('recovers in-place when chat deletion succeeds but worktree removal fails with a dirty conflict', async () => {
  // Arrange a clean preview that turns dirty by the time worktree removal runs.
  const task = managedWorktreeTask();
  let attempt = 0;
  const { items, removedCalls } = worktreeFleet([task, beta], {
    remove: () => {
      attempt += 1;
      if (attempt === 1) {
        return Response.json(
          {
            code: 'worktree_dirty',
            error: 'Worktree has uncommitted changes',
            modified_count: 1,
            untracked_count: 0,
            dirty_submodules: false,
            ignored_present: false,
          },
          { status: 409 },
        );
      }
      return Response.json({
        worktree_id: 'wt_compaction',
        removed: true,
        branch_deleted: false,
        affected_task_ids: [],
      });
    },
  });
  browse(`/tasks/${task.id}`);

  // Act by confirming chat + worktree deletion.
  await action('Actions for Plan migration', 'Delete permanently');
  const dialog = await screen.findByRole('dialog');
  fireEvent.click(within(dialog).getByRole('checkbox', { name: /Also remove worktree from disk/ }));
  await within(dialog).findByRole('checkbox', { name: 'Delete local branch compaction' });
  fireEvent.click(within(dialog).getByRole('button', { name: 'Delete chat & worktree' }));

  // Assert the chat is already gone while the modal transitions to worktree recovery.
  await waitFor(() => expect(items.has(task.id)).toBe(false));
  const recovery = await screen.findByRole('dialog');
  expect(recovery).toHaveTextContent('Worktree was not removed');
  expect(recovery).toHaveTextContent(/Worktree has uncommitted changes/);
  const retryButton = within(recovery).getByRole('button', { name: 'Remove worktree' });
  expect(retryButton).toBeDisabled();

  // Act by acknowledging discard and retrying removal.
  fireEvent.click(within(recovery).getByRole('checkbox', { name: 'Discard uncommitted files' }));
  expect(retryButton).toBeEnabled();
  fireEvent.click(retryButton);

  // Assert the second removal attempt succeeds with force_discard_uncommitted and closes the modal.
  await waitFor(() => expect(removedCalls).toHaveLength(2));
  expect(removedCalls[1]?.get('force_discard_uncommitted')).toBe('true');
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
});

// Non-eligible checkouts keep the compact inline Popconfirm instead of the worktree modal.
it.each([
  { name: 'shared managed worktree', overrides: { chat_count: 2 } },
  { name: 'external worktree', overrides: { ownership: 'external' as const } },
  { name: 'already removed worktree', overrides: { removed: true } },
  { name: 'main checkout', overrides: { is_linked: false, id: undefined, ownership: undefined } },
])('keeps the inline Popconfirm for $name', async ({ overrides }) => {
  // Arrange a non-eligible idle chat.
  const task = managedWorktreeTask(overrides);
  worktreeFleet([task, beta]);
  browse(`/tasks/${task.id}`);

  // Act by triggering Delete permanently from the row menu.
  await action('Actions for Plan migration', 'Delete permanently');

  // Assert the inline Popconfirm opens and no worktree modal appears.
  const popover = await screen.findByRole('tooltip');
  expect(popover).toHaveTextContent(
    /Repository files and local changes on disk will not be affected/,
  );
  expect(screen.queryByRole('dialog')).toBeNull();
});

// Git status inspection errors surface the unverified-risk warning with Retry.
it('allows retrying failed Git status inspection inside the chat-delete modal', async () => {
  // Arrange a worktree status endpoint that fails once before succeeding.
  const task = managedWorktreeTask();
  let attempts = 0;
  worktreeFleet([task, beta], {
    worktrees: () => {
      attempts += 1;
      if (attempts === 1) return Response.json({ error: 'git status failed' }, { status: 500 });
      return Response.json({
        project: ALPHA_PROJECT,
        main: {
          project_key: project,
          path: ALPHA_PROJECT.path ?? '/work/alpha',
          branch: 'main',
          is_main: true,
          chat_count: 0,
          running_count: 0,
          missing_on_disk: false,
        },
        worktrees: [liveWorktree()],
      });
    },
  });
  browse(`/tasks/${task.id}`);

  // Act by opting into worktree removal.
  await action('Actions for Plan migration', 'Delete permanently');
  const dialog = await screen.findByRole('dialog');
  fireEvent.click(within(dialog).getByRole('checkbox', { name: /Also remove worktree from disk/ }));

  // Assert the warning and Retry action appear, and retrying loads merged-branch consent.
  await within(dialog).findByText(/Could not verify local risks/);
  fireEvent.click(within(dialog).getByRole('button', { name: 'Retry' }));
  await within(dialog).findByRole('checkbox', { name: 'Delete local branch compaction' });
});

// Non-fatal branch deletion errors keep the modal open with the diagnostic after worktree removal.
it('shows a non-fatal branch warning when worktree removal succeeds but branch deletion fails', async () => {
  // Arrange a managed removal response that deleted the directory but failed to delete the branch.
  const task = managedWorktreeTask();
  const { items } = worktreeFleet([task, beta], {
    remove: () =>
      Response.json({
        worktree_id: 'wt_compaction',
        removed: true,
        branch_deleted: false,
        branch_delete_error: 'branch is still referenced by another ref',
        affected_task_ids: [],
      }),
  });
  browse(`/tasks/${task.id}`);

  // Act by opting into worktree and local branch removal.
  await action('Actions for Plan migration', 'Delete permanently');
  const dialog = await screen.findByRole('dialog');
  fireEvent.click(within(dialog).getByRole('checkbox', { name: /Also remove worktree from disk/ }));
  fireEvent.click(
    await within(dialog).findByRole('checkbox', { name: 'Delete local branch compaction' }),
  );
  fireEvent.click(within(dialog).getByRole('button', { name: 'Delete chat & worktree' }));

  // Assert the diagnostic dialog appears and closes cleanly on Close.
  await waitFor(() => expect(items.has(task.id)).toBe(false));
  const warning = await screen.findByRole('dialog');
  expect(warning).toHaveTextContent('Worktree removed');
  expect(warning).toHaveTextContent(/branch is still referenced by another ref/);
  const footer = warning.querySelector('.ant-modal-footer') as HTMLElement;
  fireEvent.click(within(footer).getByRole('button', { name: 'Close' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
});
