// @vitest-environment-options {"url":"http://workbox.test:7777"}
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { MonitorDemand, TaskCard } from '../api/types';
import { browse, page, StubEventSource, task } from '../test/shell';
import { connect, managed, peer } from '../test/workbench';

// A project with a single ready registered linked checkout.
const project = {
  key: 'demo',
  name: 'Demo',
  root_path: '/demo',
  is_git: true,
  explicit: true,
  has_setup_script: false,
};
const linked: NonNullable<TaskCard['worktree']> = {
  id: 'linked',
  is_linked: true,
  path: '/linked',
  branch: 'feature',
  chat_count: 2,
  removed: false,
  branch_exists: true,
  branch_occupied: false,
};

/** Starts on the specified chat checkout with live project choices available. */
async function openCheckout(checkout: typeof linked, archive = false) {
  peer((path) => {
    if (archive && path.startsWith('tasks?')) {
      const archived = new URLSearchParams(path.split('?')[1]).get('archived') === 'true';
      const card = {
        ...task,
        title: 'Archived feature',
        archived: true,
        project: { ...task.project, key: project.key, name: project.name, path: project.root_path },
        worktree: linked,
      };
      return Response.json({
        ...page,
        projects: [card.project],
        archived_count: 1,
        tasks: archived ? [{ group_key: card.project.key, task: card }] : page.tasks,
      });
    }
    if (path.startsWith('tasks?')) return Response.json({ ...page, host_user: 'dev' });
    if (path === 'tasks/orch-alpha')
      return Response.json({
        ...managed,
        task: {
          ...managed.task,
          project: { key: project.key, name: project.name, path: project.root_path, is_git: true },
          worktree: checkout,
          physical_cwd: checkout.path,
        },
      });
    if (path === 'projects') return Response.json([project]);
    if (path === 'projects/demo') return Response.json(project);
    if (path.startsWith('projects/demo/worktrees'))
      return Response.json({
        main_checkout: { branch: 'main', path: '/demo' },
        worktrees: [
          {
            ...linked,
            project_key: project.key,
            ownership: 'managed',
            running_count: 0,
            missing_on_disk: false,
          },
        ],
      });
    if (path === 'projects/demo/git-refs')
      return Response.json({
        local_branches: [
          { ref: 'refs/heads/feature', name: 'feature', has_local: true },
          { ref: 'refs/heads/main', name: 'main', has_local: true },
        ],
        remote_branches: [],
        default_ref: 'refs/heads/main',
        default_branch: 'main',
        has_remote: false,
        occupancy: {},
      });
  });
  browse('/tasks/orch-alpha');
  await connect();
  return within(screen.getByRole('main'));
}

// A retained registration can recover a missing linked directory, but a committed removal cannot.
it('recovers a missing checkout through scoped observation and fences committed removal', async () => {
  // Arrange matching visible chat labels, a missing ready registration, and a live demand ledger.
  const original = { ...linked, removed: true, branch_exists: true };
  const card = {
    ...managed.task,
    project: { ...task.project, key: project.key },
    worktree: original,
    physical_cwd: original.path,
  };
  let demand: MonitorDemand | undefined;
  let taskReads = 0;
  let observations = 0;
  let restored = false;
  peer((path, body) => {
    if (path === 'monitor/demand') {
      demand = body as unknown as MonitorDemand;
      return Response.json({ revision: demand.revision }, { status: 202 });
    }
    if (path.startsWith('tasks?'))
      return Response.json({
        ...page,
        projects: [card.project],
        groups: [{ ...page.groups[0], key: project.key }],
        tasks: [{ group_key: project.key, task: card }],
      });
    if (path === 'tasks/orch-alpha') {
      taskReads++;
      return Response.json({ ...managed, task: card });
    }
    if (path.startsWith('projects/demo/worktrees'))
      return Response.json({
        main_checkout: { branch: 'main', path: '/demo' },
        worktrees: [{ ...linked, project_key: project.key, missing_on_disk: true }],
      });
    if (path.startsWith('tasks/orch-alpha/checkout-observation')) {
      observations++;
      return Response.json(
        restored ? { ...linked, branch: 'restored' } : { ...original, branch_exists: false },
      );
    }
  });
  browse('/tasks/orch-alpha');
  await connect();
  const main = within(screen.getByRole('main'));
  expect(await main.findByTitle('feature · /linked')).toBeVisible();
  const stream = StubEventSource.instances.at(-1);
  await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'chat' }));
  await waitFor(() =>
    expect(
      demand?.interests.some(({ kind, task_id }) => kind === 'git' && task_id === card.id),
    ).toBe(true),
  );
  const priorTaskReads = taskReads;
  const ready = demand;
  const removalNotice = () => main.queryByText(/worktree removed from disk.*read-only/i);
  const composer = () => main.queryByRole('textbox', { name: 'Instruction' });
  const hint = () =>
    stream?.emitEvent('monitor_update', {
      revision: ready?.revision,
      items: [
        {
          key: ready?.interests.find(({ kind }) => kind === 'git')?.key,
          state: 'ready',
          dirty: true,
        },
      ],
    });

  // Act on a scoped observation while the directory is still missing.
  await act(async () => hint());

  // Assert the chat is read-only and the snapshot's branch-recovery action survives.
  await waitFor(() => expect(observations).toBe(1));
  expect(removalNotice()).toBeVisible();
  expect(composer()).toBeNull();
  expect(main.queryByText('What would you like to work on?')).toBeNull();
  expect(main.getByText('No recorded events')).toBeVisible();
  expect(main.getByRole('button', { name: 'New chat on feature' })).toBeVisible();

  // Act by restoring the directory and delivering Git coverage for the existing binding.
  restored = true;
  await act(async () => hint());

  // Assert branch and editor controls recover without refreshing the task.
  expect(await main.findByTitle('restored · /linked')).toBeVisible();
  expect(main.getByRole('button', { name: /Open in VS Code/ })).not.toHaveAttribute(
    'aria-disabled',
    'true',
  );
  expect(composer()).toHaveAttribute('contenteditable', 'true');
  expect(main.getByText('What would you like to work on?')).toBeVisible();
  expect(removalNotice()).toBeNull();
  const sidebar = within(screen.getByRole('complementary', { name: 'Chats' }));
  expect(await sidebar.findByTitle('restored · /linked')).toBeVisible();
  fireEvent.click(sidebar.getByRole('button', { name: `Actions for ${card.title}` }));
  const launch = () => screen.queryByRole('menuitem', { name: 'New chat in this worktree' });
  await waitFor(() => expect(launch()).toBeVisible());
  expect(taskReads).toBe(priorTaskReads);
  expect(observations).toBe(2);

  // Act and assert: a committed removal fences an already in-flight old dirty hint.
  await act(async () => {
    stream?.emitEvent('monitor_removed', {
      items: [{ kind: 'checkout', project_key: project.key, worktree_id: linked.id }],
    });
    hint();
  });
  expect(main.queryByTitle('restored · /linked')).toBeNull();
  expect(sidebar.queryByTitle('restored · /linked')).toBeNull();
  expect(launch()).toBeNull();
  expect(main.getByRole('button', { name: /Open in VS Code/ })).toHaveAttribute(
    'aria-disabled',
    'true',
  );
  expect(observations).toBe(2);
  expect(composer()).toBeNull();
  expect(removalNotice()).toBeVisible();
  await waitFor(() => expect(demand?.interests.some(({ kind }) => kind === 'git')).toBe(false));
});

// Linked checkout identity is plain metadata for both active and removed checkouts.
it.each([false, true])('shows plain branch metadata with removed=%s', async (removed) => {
  // Arrange a linked checkout with two chats.
  const checkout = { ...linked, removed };

  // Act by opening the chat.
  const main = await openCheckout(checkout);

  // Assert the branch tooltip and strike-through without an interactive control or chat count.
  const branch = await main.findByTitle('feature · /linked');
  expect(branch).toHaveTextContent(/^feature$/);
  expect(branch.querySelector('[data-entity="worktree"]')).toBeVisible();
  expect(branch.closest('button, a, [role="button"], [tabindex]')).toBeNull();
  expect(branch.querySelector('del')?.textContent).toBe(removed ? 'feature' : undefined);
  expect(main.queryByText(/2 chats/)).not.toBeInTheDocument();
  // Act by clicking the checkout launcher even when it is marked removed.
  const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
  const launch = main.getByRole('button', { name: 'Open in VS Code' });
  fireEvent.click(launch);
  // Assert the removed path is explained without handing it to the desktop.
  if (removed) {
    expect(launch).toHaveAttribute('aria-disabled', 'true');
    expect(launch).toHaveAttribute('title', 'Worktree was removed');
    expect(click).not.toHaveBeenCalled();
  } else {
    expect(click.mock.contexts.at(-1)).toHaveAttribute(
      'href',
      'vscode://vscode-remote/ssh-remote+dev@workbox.test/linked/?windowId=_blank',
    );
    expect(StubEventSource.instances.at(-1)?.readyState).toBe(StubEventSource.OPEN);
  }
  click.mockRestore();
});

// The quick header button initializes the launcher from the live checkout identity.
it.each([
  { checkout: linked, existing: true, metadata: true },
  {
    checkout: { ...linked, id: undefined },
    existing: false,
    metadata: true,
  },
  {
    checkout: { ...linked, id: undefined, path: '/demo', branch: 'main', is_linked: false },
    existing: false,
    metadata: false,
  },
])(
  'opens the launcher for the current project (existing: $existing, metadata: $metadata)',
  async ({ checkout, existing, metadata }) => {
    // Arrange a linked or main checkout with the corresponding branch metadata.
    const main = await openCheckout(checkout);
    const button = await main.findByTestId('chat-header-launch');
    expect(button).toHaveRole('button');
    expect(button).toHaveAccessibleName();
    expect(!!main.queryByTitle(`${checkout.branch} · ${checkout.path}`)).toBe(metadata);
    // Act by opening New chat from the header.
    fireEvent.click(button);
    // Assert registered checkouts are selected by ID; unregistered paths are never used as Existing.
    const dialog = within(await screen.findByRole('dialog'));
    const mode = existing ? 'existing' : 'main';
    expect(await dialog.findByTestId(`launch-mode-${mode}`)).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    if (existing)
      expect(await dialog.findByRole('button', { name: /\/linked/ })).toHaveAttribute(
        'aria-pressed',
        'true',
      );
  },
);

// Recovery from removed history preselects the branch but does not force an occupied checkout.
it.each([false, true])('opens the recovery branch with occupied=%s', async (occupied) => {
  // Arrange a removed checkout whose branch still exists.
  const main = await openCheckout({ ...linked, removed: true, branch_occupied: occupied });
  // Act by launching a fresh chat from read-only history.
  fireEvent.click(await main.findByRole('button', { name: /feature/ }));
  // Assert that New worktree uses the last known branch and the correct direct-checkout choice.
  const dialog = within(await screen.findByRole('dialog'));
  expect(await dialog.findByTestId('launch-mode-new_worktree')).toHaveAttribute(
    'aria-pressed',
    'true',
  );
  const direct = await dialog.findByRole('checkbox', { name: /feature/ });
  if (occupied) expect(direct).not.toBeChecked();
  else expect(direct).toBeChecked();
});

// Header, archived card and removed-history shortcuts share the Archive-independent dialog.
it.each(['header', 'archived card', 'removed history'])(
  'opens New chat immediately from %s while browsing Archive',
  async (entry) => {
    // Arrange an open chat alongside an archived checkout card.
    const main = await openCheckout({ ...linked, removed: entry === 'removed history' }, true);
    // Act by entering Archive and choosing the requested launch shortcut.
    fireEvent.click(await screen.findByRole('button', { name: 'Archive 1' }));
    if (entry === 'archived card') {
      fireEvent.click(await screen.findByRole('button', { name: 'Actions for Archived feature' }));
      const item = await screen.findByTestId('chat-menu-launch');
      expect(item).toHaveRole('menuitem');
      expect(item).toHaveAccessibleName();
      fireEvent.click(item);
    } else if (entry === 'header') {
      fireEvent.click(await main.findByTestId('chat-header-launch'));
    } else {
      fireEvent.click(await main.findByRole('button', { name: /feature/ }));
    }
    // Assert the preset opens immediately and does not reopen on returning to Chats.
    const dialog = within(await screen.findByRole('dialog'));
    const mode = entry === 'removed history' ? 'new_worktree' : 'existing';
    expect(await dialog.findByTestId(`launch-mode-${mode}`)).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    fireEvent.click(dialog.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    fireEvent.click(screen.getByRole('button', { name: 'Back to chats' }));
    expect(await screen.findByRole('textbox', { name: 'Search projects & chats' })).toBeVisible();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  },
);

// Removed history cannot propose a chat on a branch that no longer exists.
it('omits branch recovery when the local branch was deleted', async () => {
  // Arrange and open a historical chat without a surviving branch.
  const main = await openCheckout({ ...linked, removed: true, branch_exists: false });
  // Assert the read-only notice remains without a broken shortcut.
  expect(await main.findByText('Worktree removed from disk · read-only')).toBeInTheDocument();
  expect(main.queryByRole('button', { name: /feature/ })).toBeNull();
});
