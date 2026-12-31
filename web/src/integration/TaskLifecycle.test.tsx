import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { get, set } from 'idb-keyval';
import { expect, it, vi } from 'vitest';
import { type Local, stopKey } from '../state/workbenchJournal';
import { inspect } from '../test/fileBrowser';
import { action, alpha, beta, fleet, project } from '../test/lifecycle';
import { ALPHA_PROJECT, browse, StubEventSource } from '../test/shell';
import { connect, typeText } from '../test/workbench';
import { formatDateTime, formatFullDateTime } from '../utils/time';

// A live update outside the originating row must not interrupt menu interaction.
it('keeps the chat menu during unrelated scrolling and restores focus on Escape', async () => {
  // Arrange two independent sidebar controls.
  fleet([alpha]);
  browse();
  const header = await screen.findByRole('button', { name: /^alpha-repo/ });
  const card = screen.getByRole('button', { name: /^(?!Actions for).*Plan migration/ });

  // Act while another surface scrolls.
  fireEvent.contextMenu(card, { button: 2 });
  await screen.findByRole('menu');
  fireEvent.scroll(header);

  // Assert keyboard navigation can continue in this menu.
  expect(screen.getByRole('menu')).toBeInTheDocument();

  // Act by cancelling the menu.
  fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape', keyCode: 27 });

  // Assert the original chat remains the keyboard target.
  await waitFor(() => expect(screen.queryByRole('menu')).toBeNull());
  expect(card).toHaveFocus();
});

// Secondary clicks must not collapse projects or navigate to another chat.
it('opens project and chat context menus without activating the row', async () => {
  // Arrange a project with an idle chat.
  fleet([alpha]);
  browse();
  const header = await screen.findByRole('button', { name: /^alpha-repo/ });
  const url = location.href;
  // Act on the project header.
  expect(fireEvent.contextMenu(header, { button: 2 })).toBe(false);
  // Assert the lazy project summary supplies active actions.
  await screen.findByRole('menuitem', { name: 'Archive project' });
  expect(header).toHaveAttribute('aria-expanded', 'true');
  // Act on the chat and request deletion.
  const card = screen.getByRole('button', { name: /^(?!Actions for).*Plan migration/ });
  fireEvent.mouseDown(card, { button: 2 });
  expect(fireEvent.contextMenu(card, { button: 2 })).toBe(false);
  fireEvent.click(await screen.findByRole('menuitem', { name: 'Delete permanently' }));
  // Assert the follow-up confirmation belongs to the original chat.
  const confirmation = await screen.findByRole('tooltip');
  expect(confirmation).toHaveTextContent(alpha.title);
  expect(location.href).toBe(url);
  expect(fireEvent.contextMenu(confirmation, { button: 2 })).toBe(true);
});

// Sidebar actions distinguish a linked checkout from its parent project.
it('copies the project root and the chat working directory separately', async () => {
  // Arrange a chat running outside the project root.
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
  const checkout = '/work/linked checkout';
  const memoryRef = 'mref_YzpvcmNoLTE';
  const eligible = { ...alpha, physical_cwd: checkout, memory_ref: memoryRef };
  fleet([eligible, beta]);
  browse();

  // Act on the project menu.
  await action('Actions for alpha-repo', 'Copy path');
  // Assert the project path is absolute.
  expect(writeText).toHaveBeenNthCalledWith(1, ALPHA_PROJECT.path);

  // Act on the chat menu.
  await action('Actions for Plan migration', 'Copy path');
  // Assert the working directory is not replaced by the project root.
  expect(writeText).toHaveBeenNthCalledWith(2, checkout);

  // Act through both triggers on the same eligible chat.
  await action('Actions for Plan migration', 'Copy reference');
  fireEvent.contextMenu(screen.getByRole('button', { name: /^(?!Actions for).*Plan migration/ }));
  fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy reference' }));
  // Assert both menus copy the same reference.
  expect(writeText).toHaveBeenNthCalledWith(3, memoryRef);
  expect(writeText).toHaveBeenNthCalledWith(4, memoryRef);

  // Assert a chat with no reference has no copy action.
  fireEvent.click(screen.getByRole('button', { name: `Actions for ${beta.title}` }));
  const menu = await screen.findByRole('menu');
  expect(within(menu).queryByRole('menuitem', { name: 'Copy reference' })).toBeNull();
});

// Preset activation in the sidebar uses the checkout, never chat deletion.
it('launches a preset from the chat submenu while keeping directory scopes distinct', async () => {
  // Arrange a linked chat and intercept the desktop handoff.
  const checkout = '/work/linked checkout';
  fleet([{ ...alpha, physical_cwd: checkout }]);
  const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
  browse();
  // Act by opening the editor submenu with the keyboard.
  fireEvent.click(await screen.findByRole('button', { name: 'Actions for Plan migration' }));
  const submenu = await screen.findByRole('menuitem', { name: 'Open in VS Code' });
  submenu.focus();
  fireEvent.keyDown(submenu, { key: 'ArrowRight', keyCode: 39 });
  // Assert the choices mark the default without launching it.
  expect(await screen.findByRole('img', { name: 'Current default' })).toBeInTheDocument();
  expect(click).not.toHaveBeenCalled();
  // Act by choosing another preset.
  fireEvent.click(await screen.findByRole('menuitem', { name: 'Cursor' }));
  // Assert the menu closes and selection launches and persists the preset without deleting the chat.
  expect(click.mock.contexts.at(-1)).toHaveAttribute(
    'href',
    'cursor://file/work/linked%20checkout/?windowId=_blank',
  );
  expect(localStorage.getItem('subfleet.externalEditor.id')).toBe('cursor');
  await waitFor(() => expect(screen.queryByRole('menuitem', { name: 'Cursor' })).toBeNull());
  expect(screen.queryByRole('menuitem', { name: 'Delete permanently' })).toBeNull();
  expect(screen.queryByText(/Permanently delete/)).toBeNull();
  expect(vi.mocked(fetch).mock.calls.some(([, init]) => init?.method === 'DELETE')).toBe(false);
  // Act and assert: the same default now opens the canonical project root from its own menu.
  fireEvent.click(screen.getByRole('button', { name: 'Actions for alpha-repo' }));
  fireEvent.click(await screen.findByRole('menuitem', { name: 'Open in Cursor' }));
  expect(click.mock.contexts.at(-1)).toHaveAttribute(
    'href',
    `cursor://file${ALPHA_PROJECT.path}/?windowId=_blank`,
  );
  click.mockRestore();
});

// A removed worktree remains copyable but is not actionable in an editor.
it('omits the editor submenu for a removed chat worktree', async () => {
  // Arrange a chat with a known but removed checkout directory.
  const worktree = {
    id: 'old',
    is_linked: true,
    path: '/work/old',
    removed: true,
    branch_exists: false,
    branch_occupied: false,
    chat_count: 1,
  };
  const removed = { ...alpha, physical_cwd: worktree.path, worktree };
  fleet([removed]);
  browse();
  // Act by opening the chat actions.
  fireEvent.click(await screen.findByRole('button', { name: 'Actions for Plan migration' }));
  // Assert only the still-valid copy action is offered for that directory.
  expect(await screen.findByRole('menuitem', { name: 'Copy path' })).toBeInTheDocument();
  expect(screen.queryByRole('menuitem', { name: /^Open in / })).toBeNull();
});

// Archive entry follows the total count, and Archive search distinguishes its empty states.
it('shows the Archive footer only when nonempty and preserves the Archive match query', async () => {
  // Arrange two active chats and no archived items.
  fleet();
  browse();
  await screen.findByRole('button', { name: 'Actions for Neighbor' });
  expect(screen.queryByRole('button', { name: /^Archive/ })).toBeNull();

  // Act by archiving the chat that will only match in Archive.
  await action('Actions for Neighbor', 'Archive');

  // Assert the footer now advertises the archived item.
  await screen.findByRole('button', { name: 'Archive 1' });

  // Act through active search and the Archive match hint.
  fireEvent.change(screen.getByRole('textbox', { name: 'Projects & chats' }), {
    target: { value: 'neighbor' },
  });
  const archiveMatch = await screen.findByRole('button', { name: /1 chat in Archive/ });
  fireEvent.click(archiveMatch);
  const search = screen.getByRole('textbox', { name: 'Search archive' });
  // Assert matching state and then clear a no-match search.
  expect(search).toHaveValue('neighbor');
  await screen.findByRole('button', { name: /^(?!Actions for).*Neighbor/ });
  fireEvent.change(search, { target: { value: 'missing' } });
  await screen.findByText('No matching archived items');
  fireEvent.click(screen.getByRole('button', { name: 'Clear search' }));
  // Act through the destructive footer flow.
  fireEvent.click(await screen.findByRole('button', { name: 'Empty archive 1' }));
  const dialog = await screen.findByRole('dialog');
  expect(dialog).toHaveTextContent(/active.*unaffected/i);
  fireEvent.click(within(dialog).getByRole('button', { name: 'Empty archive' }));
  await screen.findByText('Archive is empty');
  expect(screen.queryByRole('button', { name: /Empty archive/ })).toBeNull();

  // Act by returning from an emptied Archive.
  fireEvent.click(screen.getByRole('button', { name: /Back to chats/ }));

  // Assert the Active footer is hidden again.
  await screen.findByRole('button', { name: 'Actions for Plan migration' });
  await waitFor(() => expect(screen.queryByRole('button', { name: /^Archive \d+$/ })).toBeNull());
});

// An idle archive selects the visible neighbor; Undo returns keyboard focus to the restored chat.
it('archives from the row, navigates to a neighbor, and activates and focuses on Undo', async () => {
  // Arrange a selected active chat with a neighbor.
  fleet();
  browse(`/tasks/${alpha.id}`);
  await connect();
  // Act and assert the immediate archive and navigation.
  await action('Actions for Plan migration', 'Archive');
  await waitFor(() =>
    expect(screen.getByRole('button', { name: /^(?!Actions for).*Neighbor/ })).toHaveAttribute(
      'aria-current',
      'page',
    ),
  );
  // Assert Undo is presented in a bottom-right notification with a standard compact button.
  const undo = await screen.findByRole('button', { name: 'Undo' });
  expect(undo).toHaveClass('ant-btn', 'ant-btn-sm');
  expect(undo.closest('.ant-notification-bottomRight')).toHaveStyle('--notification-bottom: 16px');

  // Act on Undo and assert the restored chat receives focus.
  fireEvent.click(undo);
  await connect({ taskId: alpha.id });
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: /^(?!Actions for).*Plan migration/ }),
    ).toHaveAttribute('aria-current', 'page'),
  );
  await waitFor(() => expect(document.activeElement).toHaveClass('cm-content'));
});

// Archived details are read-only even when opened directly from the active workspace.
it.each([false, true])(
  'restores a collapsed chat and directs focus to its available editor or recovery (%s)',
  async (failed) => {
    // Arrange an archived managed chat and a collapsed project.
    const { calls } = fleet([{ ...alpha, archived: true }, beta], { failed });
    localStorage.setItem('subfleet:collapsed-projects', JSON.stringify([project]));
    browse(`/tasks/${alpha.id}`);
    await connect();
    // Assert archived detail has no stop preview or mutations.
    await screen.findByText('Archived', { selector: '.sf-task-meta > .sf-meta-state' });
    const notice = screen.getByText('Archived chat · read-only');
    expect(
      within(notice.closest('.sf-archived-bar') as HTMLElement).queryByRole('button'),
    ).toBeNull();
    if (!failed) expect(screen.getByText('No recorded events')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Rename chat' })).toBeNull();
    expect(calls.some(([path]) => path.includes('stop-scope'))).toBe(false);
    // Act from the header and verify restored selection and focus.
    const header = notice.closest('.sf-task')?.querySelector('header') as HTMLElement;
    fireEvent.click(within(header).getByRole('button', { name: 'Restore chat' }));
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: /^(?!Actions for).*Plan migration/ }),
      ).toHaveAttribute('aria-current', 'page'),
    );
    await waitFor(() =>
      failed
        ? expect(screen.getByRole('button', { name: 'Retry launch' })).toHaveFocus()
        : expect(document.activeElement).toHaveClass('cm-content'),
    );
    expect(calls.some(([path]) => path.endsWith('/open'))).toBe(false);
  },
);

// A structured active-work conflict promotes an idle archive click to a stop confirmation.
it('escalates header archive conflicts using live counts and external CLI wording', async () => {
  // Arrange a stale idle header.
  const { calls } = fleet([alpha], { conflict: true });
  const { container } = browse(`/tasks/${alpha.id}`);
  await connect();
  // Act through the direct header action and keep permanent deletion separate.
  const header = container.querySelector('.sf-task-head') as HTMLElement;
  fireEvent.click(await within(header).findByRole('button', { name: 'Archive' }));
  expect(within(header).getByRole('button', { name: 'Delete permanently' })).toBeVisible();
  expect(within(header).queryByRole('button', { name: 'Task actions' })).toBeNull();
  // Assert the escalation is truthful and confirm the explicit stop.
  const dialog = await screen.findByRole('dialog');
  expect(dialog).toHaveTextContent('2 active subagents');
  expect(dialog).toHaveTextContent(/external CLI processes.*not.*closed/i);
  expect(dialog).toHaveTextContent(/repository files.*not.*affected/i);
  fireEvent.click(within(dialog).getByRole('button', { name: 'Stop & Archive' }));
  await waitFor(() =>
    expect(calls).toContainEqual([`tasks/${alpha.id}/archive`, { stop_active: true }]),
  );
});

// Header Delete is a direct control for both item kinds and both archive states.
it.each([
  ['managed', false],
  ['managed', true],
  ['external', false],
  ['external', true],
] as const)('anchors header Delete for %s (archived: %s)', async (kind, archived) => {
  // Arrange an idle item in the requested lifecycle state.
  const { calls } = fleet([{ ...alpha, kind, archived }]);
  const { container } = browse(`/tasks/${alpha.id}`);
  await connect();
  const header = within(container.querySelector('.sf-task-head') as HTMLElement);
  const deleting = await header.findByRole('button', { name: 'Delete permanently' });

  // Assert the companion action is in the same slot and does not appear in the footer.
  const companion = archived
    ? kind === 'managed'
      ? 'Restore chat'
      : 'Restore session'
    : 'Archive';
  const companionButton = header.getByRole('button', { name: companion });
  expect(companionButton).toAppearBefore(deleting);
  expect(deleting).toHaveAttribute('title', 'Delete permanently');
  if (archived) {
    const footer = screen.getByText(
      kind === 'managed' ? 'Archived chat · read-only' : 'Archived session · read-only',
    );
    expect(
      within(footer.closest('.sf-archived-bar') as HTMLElement).queryByRole('button'),
    ).toBeNull();
  }

  // Act through the header, then dismiss by keyboard.
  fireEvent.click(deleting);
  const firstTooltip = await screen.findByRole('tooltip');
  const firstCancel = within(firstTooltip).getByRole('button', { name: 'Cancel' });
  // Assert initial focus lands on Cancel, then returns to the trigger on Escape.
  await waitFor(() => expect(firstCancel).toHaveFocus());
  fireEvent.keyDown(firstCancel, { key: 'Escape' });
  expect(deleting).toHaveFocus();
  expect(calls.some(([path]) => path.includes('stop_active='))).toBe(false);

  // Act by reopening Delete and dismissing again by keyboard.
  fireEvent.click(deleting);
  const secondTooltip = await screen.findByRole('tooltip');
  const secondCancel = within(secondTooltip).getByRole('button', { name: 'Cancel' });
  // Assert reopened confirmation focuses Cancel again and submits no deletion.
  await waitFor(() => expect(secondCancel).toHaveFocus());
  fireEvent.keyDown(secondCancel, { key: 'Escape' });
  expect(deleting).toHaveFocus();
  expect(calls.some(([path]) => path.includes('stop_active='))).toBe(false);

  // Act through the neighboring lifecycle control after dismissing Delete.
  fireEvent.click(companionButton);

  // Assert the direct action submits the expected request for either item kind.
  await waitFor(() =>
    expect(
      calls.some(([path]) => path === `tasks/${alpha.id}/${archived ? 'restore' : 'archive'}`),
    ).toBe(true),
  );
});

// Both destructive header routes guard tasks with active work.
it.each(['Archive', 'Delete permanently'])('reviews active work before %s', async (actionName) => {
  // Arrange an active chat.
  const { calls } = fleet([{ ...alpha, active_count: 2 }]);
  const { container } = browse(`/tasks/${alpha.id}`);
  await connect();
  const header = within(container.querySelector('.sf-task-head') as HTMLElement);

  // Act through the header, without confirming the operation.
  fireEvent.click(await header.findByRole('button', { name: actionName }));

  // Assert the header stays compact and the cascade guard still explains the active work.
  expect(header.getByTitle('2 active')).toHaveTextContent(/^2$/);
  const dialog = await screen.findByRole('dialog');
  await waitFor(() =>
    expect(within(dialog).getByRole('button', { name: /Stop & (Archive|Delete)/ })).toBeVisible(),
  );
  expect(dialog).toHaveTextContent('2 active subagents');
  expect(dialog).toHaveTextContent(/repository files.*not.*affected/i);
  expect(calls.some(([path]) => path.endsWith('/archive') || path.includes('stop_active='))).toBe(
    false,
  );
});

// A project archive Undo sends the exact committed batch, not all older Archive items.
it('undoes only the project batch and shows a whole-project delete breakdown', async () => {
  // Arrange older Archive history outside the newly archived batch.
  const { items, calls } = fleet([alpha, beta, { ...beta, id: 'older', archived: true }]);
  browse();
  // Act through the project menu and Undo.
  await action('Actions for alpha-repo', 'Archive project');
  fireEvent.click(await screen.findByRole('button', { name: 'Undo' }));
  // Assert exact batch membership and confirm the separate delete preview.
  await waitFor(() =>
    expect(calls).toContainEqual([
      `projects/${project}/restore`,
      { task_ids: [alpha.id, beta.id] },
    ]),
  );
  expect(items.get('older')?.archived).toBe(true);
  await action('Actions for alpha-repo', 'Delete project permanently');
  const dialog = await screen.findByRole('dialog');
  expect(dialog).toHaveTextContent(/3 total items.*2 active.*1 archived/i);
  fireEvent.click(within(dialog).getByRole('button', { name: 'Delete project permanently' }));
  await waitFor(() => expect(items.size).toBe(0));
});

// Empty projects can disappear without a task-deletion event, but new history needs separate consent.
it.each([false, true])(
  'guards empty-project removal (membership changes: %s)',
  async (membershipChanges) => {
    // Arrange a registered project with no chats and one managed checkout.
    let registered = true;
    let managedWorktrees = 1;
    let active = 0;
    let checkRace = membershipChanges;
    const deletions: URLSearchParams[] = [];
    fleet([], {
      intercept: (path) => {
        if (path.startsWith('tasks?'))
          return Response.json({
            tasks: [],
            groups: registered
              ? [{ key: project, count: 0, waiting_count: 0, on_hold_count: 0 }]
              : [],
            projects: registered ? [{ ...alpha.project, registered: true }] : [],
            total: 0,
            matching: 0,
            archived_count: 0,
            has_more: false,
          });
        if (path.endsWith('/summary'))
          return Response.json({
            project: { ...alpha.project, registered: true },
            active_count: active,
            archived_count: 0,
            managed_worktrees_count: managedWorktrees,
            running_chats: 0,
            active_subagents: 0,
            external_active_sessions: 0,
            external_worktrees_count: 0,
            registered: true,
          });
        if (path.startsWith(`projects/${project}?`)) {
          const query = new URLSearchParams(path.split('?')[1]);
          deletions.push(query);
          if (checkRace) {
            checkRace = false;
            active = 2;
            return Response.json(
              { error: 'Project membership changed', code: 'project_membership_changed' },
              { status: 409 },
            );
          }
          registered = false;
          return Response.json({
            deleted_ids: active ? [alpha.id, beta.id] : [],
            project_deleted: true,
          });
        }
      },
    });
    browse();
    // Act by opening project actions.
    const trigger = await screen.findByRole('button', { name: 'Actions for alpha-repo' });
    fireEvent.click(trigger);
    // Assert the menu blocks removal and points to worktree settings.
    expect(await screen.findByRole('menuitem', { name: /Remove project/ })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    await waitFor(() => expect(screen.getByText(/Remove 1 managed worktree/)).toBeVisible());

    // Act after the worktree is removed in another tab, then confirm registry-only deletion.
    managedWorktrees = 0;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('workspace_changed', { rev: 2 }));
    await waitFor(() =>
      expect(screen.getByRole('menuitem', { name: 'Remove project' })).not.toHaveAttribute(
        'aria-disabled',
        'true',
      ),
    );
    fireEvent.click(screen.getByRole('menuitem', { name: 'Remove project' }));
    const dialog = await screen.findByRole('dialog');
    fireEvent.click(within(dialog).getByRole('button', { name: 'Remove project' }));

    // Assert the original consent always reaches the daemon with the empty-project guard.
    await waitFor(() => expect(deletions[0]?.get('require_empty')).toBe('true'));
    if (membershipChanges) {
      const permanent = await within(dialog).findByRole('button', {
        name: 'Delete project permanently',
      });
      expect(dialog).toHaveTextContent('2 total items (2 active, 0 archived).');
      expect(deletions).toHaveLength(1);
      // Act by reviewing the new membership and explicitly confirming permanent deletion.
      fireEvent.click(permanent);
      await waitFor(() => expect(deletions).toHaveLength(2));
      expect(deletions[1]?.has('require_empty')).toBe(false);
    }
    // Assert project removal refreshes its section, including when no task IDs were deleted.
    await waitFor(() =>
      expect(
        screen.queryByRole('button', { name: 'Actions for alpha-repo' }),
      ).not.toBeInTheDocument(),
    );
  },
);

// An idle row deletion must be explicitly confirmed, even for an open task.
it('anchors idle delete at the row and redirects after confirmation', async () => {
  // Arrange an idle chat and another visible row.
  const { items } = fleet();
  browse(`/tasks/${alpha.id}`);
  // Act through the row menu.
  await action('Actions for Plan migration', 'Delete permanently');
  // Assert the irreversible action is guarded by the anchored popover.
  const popover = await screen.findByRole('tooltip');
  expect(popover).toHaveTextContent(/repository files.*not.*affected/i);
  expect(items.has(alpha.id)).toBe(true);
  // Act outside the confirmation and assert that it dismisses without deleting.
  fireEvent.pointerDown(screen.getByRole('textbox', { name: 'Projects & chats' }));
  fireEvent.mouseDown(screen.getByRole('textbox', { name: 'Projects & chats' }));
  await waitFor(() => expect(screen.queryByRole('tooltip')).toBeNull());
  expect(items.has(alpha.id)).toBe(true);
  // Act through the same anchor and confirm.
  await action('Actions for Plan migration', 'Delete permanently');
  fireEvent.click(
    within(await screen.findByRole('tooltip')).getByRole('button', { name: 'Delete permanently' }),
  );
  await waitFor(() => expect(items.has(alpha.id)).toBe(false));
  await waitFor(() =>
    expect(screen.getByRole('button', { name: /^(?!Actions for).*Neighbor/ })).toHaveAttribute(
      'aria-current',
      'page',
    ),
  );
});

// A fleet deletion purges another task's draft without removing the current draft.
it('reconciles non-selected and selected deletions over the fleet stream', async () => {
  // Arrange two independently edited managed chats.
  const { items } = fleet();
  browse(`/tasks/${alpha.id}`);
  await connect();
  typeText(await screen.findByRole('textbox', { name: 'Instruction' }), 'deleted draft');
  fireEvent.click(await screen.findByRole('button', { name: /^(?!Actions for).*Neighbor/ }));
  await waitFor(() =>
    expect(screen.getByRole('textbox', { name: 'Instruction' })).not.toHaveTextContent(
      'deleted draft',
    ),
  );
  typeText(screen.getByRole('textbox', { name: 'Instruction' }), 'keep me');
  // Act and assert that removing the non-selected task does not interrupt the current chat.
  items.delete(alpha.id);
  act(() => StubEventSource.instances.at(-1)?.emitEvent('tasks_deleted', { task_ids: [alpha.id] }));
  await waitFor(() =>
    expect(screen.queryByRole('button', { name: /^(?!Actions for).*Plan migration/ })).toBeNull(),
  );
  expect(screen.getByRole('textbox', { name: 'Instruction' })).toHaveTextContent('keep me');
  await waitFor(async () => {
    const tab =
      sessionStorage.getItem('subfleet:live-tab') ?? sessionStorage.getItem('subfleet:tab');
    const local = await get<{ drafts: Record<string, { text: string }> }>(`workbench:${tab}`);
    expect(local?.drafts).toEqual({
      [beta.id]: { text: 'keep me', images: [], command: undefined },
    });
  });
  // Act and assert a selected task deletion with no remaining neighbor.
  items.delete(beta.id);
  act(() => StubEventSource.instances.at(-1)?.emitEvent('tasks_deleted', { task_ids: [beta.id] }));
  await screen.findByText('Choose a chat to inspect its activity');
});

// A row rename activates the chat and opens the same inline title editor.
it('starts inline rename from a different managed chat row', async () => {
  // Arrange two active chats, with the other chat already selected.
  fleet();
  browse(`/tasks/${beta.id}`);
  // Act from the first row's menu.
  await action('Actions for Plan migration', 'Rename');
  // Assert the title editor belongs to the task opened by the menu.
  const input = await screen.findByRole('textbox', { name: 'Chat title' });
  expect(input).toHaveValue(alpha.title);
  expect(input).toHaveFocus();
});

// Whole-project restore keeps the currently inspected chat, regardless of result order.
it('keeps the inspected chat when restoring a project from Archive', async () => {
  // Arrange two archived chats with the second already open.
  fleet([
    { ...alpha, archived: true },
    { ...beta, archived: true },
  ]);
  browse(`/tasks/${beta.id}`);
  await connect({ taskId: beta.id });
  // Assert opening an archived chat automatically switches the sidebar to Archive with its project actions and creation time.
  expect(await screen.findByRole('textbox', { name: 'Search archive' })).toBeVisible();
  expect(await screen.findByRole('button', { name: 'New chat in alpha-repo' })).toBeVisible();
  const archivedCard = screen.getByRole('button', { name: /^(?!Actions for).*Neighbor/ });
  const timestamp = within(archivedCard).getByText(formatDateTime(beta.created_at));
  expect(timestamp).toHaveAttribute('title', formatFullDateTime(beta.created_at));
  expect(timestamp.parentElement?.textContent).toBe(formatDateTime(beta.created_at));
  // Act through the Archive project menu.
  await action('Actions for alpha-repo', 'Restore project');
  // Assert the selected chat is still the second of the restored batch.
  await waitFor(() =>
    expect(screen.getByRole('button', { name: /^(?!Actions for).*Neighbor/ })).toHaveAttribute(
      'aria-current',
      'page',
    ),
  );
  expect(screen.getByRole('textbox', { name: 'Projects & chats' })).toBeVisible();
  await waitFor(() => expect(document.activeElement).toHaveClass('cm-content'));
});

// Archive-only project deletion makes its narrower scope explicit and preserves active work.
it('deletes only archived project items', async () => {
  // Arrange a project with an active and an archived task.
  const { items, calls } = fleet([alpha, { ...beta, archived: true }]);
  browse();
  // Act by entering Archive and assert its destructive footer control is compact.
  fireEvent.click(await screen.findByRole('button', { name: /^Archive/ }));
  expect(screen.getByRole('button', { name: 'Empty archive 1' })).not.toHaveClass('ant-btn-block');

  // Act through the Archive project menu.
  await action('Actions for alpha-repo', 'Delete archived');
  const dialog = await screen.findByRole('dialog');
  expect(dialog).toHaveTextContent(/active items in this project are unaffected/i);
  fireEvent.click(within(dialog).getByRole('button', { name: 'Delete archived' }));
  // Assert the server scope and the remaining project membership.
  await screen.findByText('Archive is empty');
  expect([...items.keys()]).toEqual([alpha.id]);
  expect(calls.some(([path]) => path.startsWith(`projects/${project}?scope=archived`))).toBe(true);
});

// A deletion arriving during IndexedDB recovery still removes task-owned entries permanently.
it('purges recovered edits, operation IDs, stops, failures, and typing without touching archived drafts', async () => {
  // Arrange a journal with a deleted task and a different archived draft.
  const { items, calls } = fleet([alpha, { ...beta, archived: true }]);
  const branch = stopKey(alpha.id, 'child');
  const draft = { text: 'still here', images: [] };
  const op = { id: 'pending', intent: { kind: 'open', task: alpha.id } } as const;
  const saved: Local = {
    created: alpha.id,
    drafts: { [alpha.id]: draft, [beta.id]: draft },
    edits: { [alpha.id]: { ...draft, item: 1, revision: 1, beforePause: 1, owner: 'edit' } },
    pending: { pending: op },
    stops: { [branch]: { id: 'stop', generation: '1:1' } },
    failed: { [alpha.id]: [op] },
  };
  const tab = 'lifecycle-purge-test';
  const key = `workbench:${tab}`;
  sessionStorage.setItem('subfleet:tab', tab);
  sessionStorage.setItem(key, JSON.stringify([{ id: alpha.id, text: 'latest typing', parts: [] }]));
  await set(key, saved);
  // Act via the fleet stream before opening or inspecting the task.
  browse();
  items.delete(alpha.id);
  act(() => StubEventSource.instances.at(-1)?.emitEvent('tasks_deleted', { task_ids: [alpha.id] }));
  await connect();
  // Assert only unrelated recovery state survives, including after reload of the journal.
  await waitFor(async () =>
    expect(await get(key)).toEqual({
      created: undefined,
      drafts: { [beta.id]: draft },
      edits: {},
      pending: {},
      stops: {},
      failed: {},
    }),
  );
  expect(sessionStorage.getItem(key)).toBeNull();
  expect(calls.some(([path]) => path === 'operations/pending')).toBe(false);
});

// Archived branch inspection must not request scoped stops, and deletion leaves the branch route.
it('keeps an archived nested session read-only and redirects when the root is deleted', async () => {
  // Arrange a nested session opened under an archived root.
  const { calls, items } = fleet([{ ...alpha, archived: true }, beta], { nested: true });
  browse(`/tasks/${alpha.id}/sessions/child`);
  await connect();
  const pane = await screen.findByRole('region', { name: 'Session detail' });
  await within(pane).findByText('Worker', { selector: 'strong' });
  // Assert stop previews and controls were never enabled.
  expect(within(pane).queryByRole('button', { name: /Stop/ })).toBeNull();
  expect(calls.some(([path]) => path.includes('stop-scope'))).toBe(false);
  // Act through fleet deletion and assert that the nested route no longer appears.
  items.delete(alpha.id);
  act(() => StubEventSource.instances.at(-1)?.emitEvent('tasks_deleted', { task_ids: [alpha.id] }));
  await waitFor(() => expect(screen.queryByRole('region', { name: 'Session detail' })).toBeNull());
});

// Neither collapsed rows nor rows beyond the six rendered slots are eligible fallback targets.
it('falls back to the next visible project after a deletion batch hides all same-project neighbors', async () => {
  // Arrange a late selected row substituted into slot six, plus collapsed and expanded projects.
  const peers = Array.from({ length: 7 }, (_, index) => ({
    ...beta,
    id: `row-${index}`,
    title: `Peer ${index}`,
  }));
  const hidden = {
    ...beta,
    id: 'hidden',
    project: { ...ALPHA_PROJECT, key: 'hidden', name: 'Collapsed' },
  };
  const other = {
    ...beta,
    id: 'visible',
    project: { ...ALPHA_PROJECT, key: 'visible', name: 'Visible' },
    title: 'Visible neighbor',
  };
  const { items } = fleet([...peers, alpha, hidden, other]);
  localStorage.setItem('subfleet:collapsed-projects', JSON.stringify(['hidden']));
  browse(`/tasks/${alpha.id}`);
  await screen.findByRole('button', { name: /Show more/ });
  expect(screen.queryByRole('button', { name: /Actions for Peer 5/ })).toBeNull();
  // Act on a fleet batch deleting every rendered same-project row.
  const removed = [...peers.slice(0, 5).map(({ id }) => id), alpha.id];
  for (const id of removed) items.delete(id);
  act(() => StubEventSource.instances.at(-1)?.emitEvent('tasks_deleted', { task_ids: removed }));
  // Assert selection went to a previously visible neighbor, not to a newly uncovered row.
  await waitFor(() =>
    expect(
      screen.getByRole('button', { name: /^(?!Actions for).*Visible neighbor/ }),
    ).toHaveAttribute('aria-current', 'page'),
  );
});

// Both deletion signals can arrive first; either order must preserve one journal purge and file revocation.
it.each(['monitor_removed', 'tasks_deleted'] as const)(
  'reconciles one mixed hidden deletion batch when %s arrives first',
  async (first) => {
    // Arrange two deleted tasks, a selected task and its cached file grants, and one surviving peer.
    const visible = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    const survivor = { ...beta, id: 'survivor', title: 'Surviving chat' };
    const { items, calls } = fleet([alpha, beta, survivor]);
    const tab = `stream-delete-${first}`;
    const key = `workbench:${tab}`;
    const draft = { text: 'Keep until deletion', images: [] };
    sessionStorage.setItem('subfleet:tab', tab);
    await set(key, {
      drafts: { [alpha.id]: draft, [beta.id]: draft, [survivor.id]: draft },
      edits: {},
      pending: {},
    });
    const { client } = browse(`/tasks/${alpha.id}`);
    const member = 'gone-member';
    const file = (id: string, kind: 'task' | 'session' = 'task') => {
      const token = `grant-${id}`;
      client.setQueryData(['webFile', token], {
        ...inspect('main.go', 'text', undefined, token),
        origin: { kind, id },
      });
      return token;
    };
    const removedFile = file(alpha.id);
    const memberFile = file(member, 'session');
    const survivorFile = file(survivor.id);
    client.setQueryData(['stopScope', beta.id], { available: false });
    // Logical detail ownership survives garbage collection of the child transcript page.
    const taskDetailKey = ['taskActivityDetail', alpha.id, 'tool:1:deleted'];
    const childDetailKey = ['sessionEntryDetail', 'unmounted-child', 42, 0];
    const survivorDetailKey = ['sessionEntryDetail', 'surviving-child', 42, 0];
    for (const [queryKey, taskId] of [
      [taskDetailKey, alpha.id],
      [childDetailKey, alpha.id],
      [survivorDetailKey, survivor.id],
    ] as const) {
      await client.fetchQuery({ queryKey, meta: { taskId }, queryFn: async () => ({}) });
    }
    await connect();
    expect(await screen.findByRole('textbox', { name: 'Instruction' })).toHaveTextContent(
      draft.text,
    );
    const writes = vi.spyOn(IDBObjectStore.prototype, 'put');
    const stream = StubEventSource.instances.at(-1);
    visible.mockReturnValue('hidden');
    await act(async () => document.dispatchEvent(new Event('visibilitychange')));
    const readsBefore = calls.length;
    const deleted = [alpha.id, beta.id];
    for (const id of deleted) items.delete(id);
    const emit = (event: typeof first, source = stream) =>
      source?.emitEvent(
        event,
        event === 'tasks_deleted'
          ? { task_ids: deleted }
          : {
              items: [
                ...deleted.map((task_id) => ({ kind: 'task', task_id })),
                { kind: 'member', session_id: member },
              ],
            },
      );

    try {
      // Act on the first frame; it must suffice for navigation and batch cleanup.
      await act(async () => emit(first));

      // Assert both deleted tasks were purged and navigation skipped the deleted neighbor.
      await waitFor(async () =>
        expect((await get<Local>(key))?.drafts).toEqual({ [survivor.id]: draft }),
      );
      expect(client.getQueryData(['stopScope', beta.id])).toBeUndefined();
      expect(client.getQueryData(taskDetailKey)).toBeUndefined();
      expect(client.getQueryData(childDetailKey)).toBeUndefined();
      expect(client.getQueryData(survivorDetailKey)).toBeDefined();
      expect(
        screen.getByRole('button', { name: /^(?!Actions for).*Surviving chat/ }),
      ).toHaveAttribute('aria-current', 'page');
      expect(writes.mock.calls.filter(([, storeKey]) => storeKey === key)).toHaveLength(1);
      if (first === 'monitor_removed') {
        expect(client.getQueryData(['webFile', removedFile])).toBeUndefined();
        expect(client.getQueryData(['webFile', memberFile])).toBeUndefined();
      } else {
        expect(client.getQueryData(['webFile', memberFile])).toBeDefined();
      }

      // Act on the counterpart, now on the current stream if navigation reopened it.
      await act(async () => {
        const second = first === 'tasks_deleted' ? 'monitor_removed' : 'tasks_deleted';
        const activeStream = StubEventSource.instances.at(-1);
        if (activeStream !== stream && activeStream?.readyState === StubEventSource.CONNECTING)
          activeStream.emitOpen();
        emit(second, activeStream);
        await get(key);
      });

      // Assert revocation preserves the peer's grant and no duplicate journal write or hidden read occurs.
      expect(client.getQueryData(['webFile', removedFile])).toBeUndefined();
      expect(client.getQueryData(['webFile', memberFile])).toBeUndefined();
      expect(client.getQueryData(['webFile', survivorFile])).toBeDefined();
      expect(writes.mock.calls.filter(([, storeKey]) => storeKey === key)).toHaveLength(1);
      expect(calls.slice(readsBefore).filter(([path]) => path !== 'monitor/demand')).toEqual([]);

      // Act by revealing the page after the committed deletion redirected it.
      visible.mockReturnValue('visible');
      await act(async () => document.dispatchEvent(new Event('visibilitychange')));

      // Assert the surviving chat becomes usable and recovers its untouched draft.
      expect(await screen.findByRole('textbox', { name: 'Instruction' })).toHaveTextContent(
        draft.text,
      );
      expect(calls.filter(([path]) => path === `tasks/${survivor.id}`)).toHaveLength(1);
    } finally {
      visible.mockRestore();
      writes.mockRestore();
    }
  },
);

// A task cursor reset must not throw away a fleet deletion event already arriving on the same connection.
it('accepts a deletion batch while the watched snapshot resets', async () => {
  // Arrange the selected task and an independent item that another tab removes.
  const { items } = fleet();
  browse(`/tasks/${alpha.id}`);
  await waitFor(() => expect(StubEventSource.instances.at(-1)?.url).toContain(`task=${alpha.id}`));
  await connect();
  const stream = StubEventSource.instances.at(-1);
  // Act with a cursor reset followed by a deletion on the still-open fleet transport.
  items.delete(beta.id);
  act(() => {
    stream?.emitEvent('task_reset', {});
    expect(stream?.readyState).toBe(StubEventSource.OPEN);
    stream?.emitEvent('tasks_deleted', { task_ids: [beta.id] });
  });
  // Assert the unrelated item is discarded without clearing the selected task.
  await waitFor(() =>
    expect(screen.queryByRole('button', { name: 'Actions for Neighbor' })).toBeNull(),
  );
  expect(screen.getByRole('button', { name: /^(?!Actions for).*Plan migration/ })).toHaveAttribute(
    'aria-current',
    'page',
  );
});

// A direct link to a deleted task leaves no stale selected view.
it('clears selection on a confirmed task 404', async () => {
  // Arrange a missing task.
  fleet([]);
  // Act by opening its old URL.
  browse(`/tasks/${alpha.id}`);
  // Assert it returns to the workspace rather than displaying a stale task.
  await screen.findByText('Choose a chat to inspect its activity');
});

// Situational header and project-group triggers expose tooltips and controlled menu state markers.
it('tracks open state on project group menu and exposes rename trigger tooltip', async () => {
  // Arrange an active managed chat inside a project group.
  fleet();
  browse(`/tasks/${alpha.id}`);

  // Assert the chat header rename trigger carries an accessible hover tooltip.
  const renameTrigger = await screen.findByRole('button', { name: 'Rename chat' });
  expect(renameTrigger).toHaveAttribute('title', 'Rename chat');

  // Assert the project group menu starts closed without an open state marker.
  const projectTrigger = screen.getByRole('button', { name: 'Actions for alpha-repo' });
  expect(projectTrigger).toHaveAttribute('aria-expanded', 'false');
  expect(projectTrigger).not.toHaveAttribute('data-open');

  // Act by opening the project group menu.
  fireEvent.click(projectTrigger);
  const archiveItem = await screen.findByRole('menuitem', { name: 'Archive project' });

  // Assert the open menu exposes expanded state and its data-open pinning marker.
  expect(projectTrigger).toHaveAttribute('aria-expanded', 'true');
  expect(projectTrigger).toHaveAttribute('data-open', 'true');

  // Act by dismissing the menu with Escape.
  fireEvent.keyDown(archiveItem, { key: 'Escape' });

  // Assert dismissal clears expanded state and the data-open pinning marker.
  await waitFor(() => expect(projectTrigger).toHaveAttribute('aria-expanded', 'false'));
  expect(projectTrigger).not.toHaveAttribute('data-open');
});

// Global Empty archive rejects stale snapshots when another chat enters Archive before confirmation completes.
it('protects newly archived chats during global Empty archive confirmation via snapshot fingerprint', async () => {
  // Arrange one active chat and one archived chat in unscoped (All groups) mode.
  const { items, calls } = fleet([alpha, { ...beta, archived: true }]);
  browse();
  fireEvent.click(await screen.findByRole('button', { name: 'Archive 1' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Empty archive 1' }));
  const firstDialog = await screen.findByRole('dialog');

  // Act by archiving alpha in the background (simulating auto-archive or another tab) before confirming.
  const newlyArchived = items.get(alpha.id);
  if (newlyArchived) newlyArchived.archived = true;
  fireEvent.click(within(firstDialog).getByRole('button', { name: 'Empty archive' }));

  // Assert the stale global confirmation returns 409, dismisses, refreshes to 2 archived items, and deletes nothing.
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(items.has(alpha.id)).toBe(true);
  expect(items.has(beta.id)).toBe(true);
  expect(calls.some(([path]) => path === `archive?scope_fingerprint=${beta.id}`)).toBe(true);
  const refreshedEmpty = await screen.findByRole('button', { name: 'Empty archive 2' });

  // Act by re-confirming with the refreshed two-item snapshot.
  fireEvent.click(refreshedEmpty);
  const secondDialog = await screen.findByRole('dialog');
  fireEvent.click(within(secondDialog).getByRole('button', { name: 'Empty archive' }));

  // Assert both archived items are now deleted under the refreshed fingerprint.
  await screen.findByText('Archive is empty');
  expect(items.size).toBe(0);
  expect(
    calls.some(
      ([path]) =>
        path ===
        `archive?scope_fingerprint=${encodeURIComponent([alpha.id, beta.id].sort().join(','))}`,
    ),
  ).toBe(true);
});
