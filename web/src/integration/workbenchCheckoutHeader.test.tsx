import { fireEvent, screen, within } from '@testing-library/react';
import { expect, it } from 'vitest';
import type { TaskCard } from '../api/types';
import { browse } from '../test/shell';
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
async function openCheckout(checkout: typeof linked) {
  peer((path) => {
    if (path === 'tasks/orch-alpha')
      return Response.json({
        ...managed,
        task: {
          ...managed.task,
          project: { key: project.key, name: project.name, path: project.root_path, is_git: true },
          worktree: checkout,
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

// A linked chat exposes checkout identity and opens project settings in place.
it('opens Worktrees by clicking the linked branch chip', async () => {
  // Arrange a linked checkout with two chats.
  const main = await openCheckout(linked);
  const chip = await main.findByRole('button', { name: /feature.*2 chats/ });
  expect(chip).toHaveAttribute('title', 'feature · /linked');
  // Act by clicking the branch chip.
  fireEvent.click(chip);
  // Assert the project settings dialog opens on Worktrees.
  expect(await screen.findByRole('tab', { name: 'Worktrees' })).toHaveAttribute(
    'aria-selected',
    'true',
  );
});

// The quick header button initializes the launcher from the live checkout identity.
it.each([
  { checkout: linked, name: 'New chat in this checkout', existing: true, chip: true },
  {
    checkout: { ...linked, id: undefined },
    name: 'New chat in this project',
    existing: false,
    chip: true,
  },
  {
    checkout: { ...linked, id: undefined, path: '/demo', branch: 'main', is_linked: false },
    name: 'New chat in this checkout',
    existing: false,
    chip: false,
  },
])(
  'targets the current project from $name (existing: $existing, chip: $chip)',
  async ({ checkout, name, existing, chip }) => {
    // Arrange a linked or main checkout and check whether it needs a branch chip.
    const main = await openCheckout(checkout);
    const button = await main.findByRole('button', { name });
    expect(!!main.queryByTitle(`${checkout.branch} · ${checkout.path}`)).toBe(chip);
    // Act by opening New chat from the header.
    fireEvent.click(button);
    // Assert registered checkouts are selected by ID; unregistered paths are never used as Existing.
    const dialog = within(await screen.findByRole('dialog'));
    expect(
      await dialog.findByRole('button', { name: existing ? 'Existing (1)' : 'Main checkout' }),
    ).toHaveAttribute('aria-pressed', 'true');
    if (existing)
      expect(dialog.getByRole('button', { name: /feature.*2 chats/ })).toHaveAttribute(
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
  fireEvent.click(await main.findByRole('button', { name: 'New chat on feature' }));
  // Assert that New worktree uses the last known branch and the correct direct-checkout choice.
  const dialog = within(await screen.findByRole('dialog'));
  expect(await dialog.findByRole('button', { name: 'New worktree' })).toHaveAttribute(
    'aria-pressed',
    'true',
  );
  const direct = await dialog.findByRole('checkbox', { name: 'Check out feature directly' });
  if (occupied) expect(direct).not.toBeChecked();
  else expect(direct).toBeChecked();
});

// Removed history cannot propose a chat on a branch that no longer exists.
it('omits branch recovery when the local branch was deleted', async () => {
  // Arrange and open a historical chat without a surviving branch.
  const main = await openCheckout({ ...linked, removed: true, branch_exists: false });
  // Assert the read-only notice remains without a broken shortcut.
  expect(await main.findByText('Worktree removed from disk · read-only')).toBeInTheDocument();
  expect(main.queryByRole('button', { name: 'New chat on feature' })).toBeNull();
});
