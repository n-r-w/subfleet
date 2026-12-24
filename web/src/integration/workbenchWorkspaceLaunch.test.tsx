import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { Project, ProjectGitRefs, Worktree } from '../api/types';
import { browse, task } from '../test/shell';
import { chooseOption, connect, peer } from '../test/workbench';

// Registered Git and plain directory choices for launcher navigation.
const project: Project = {
  key: 'demo',
  name: 'Demo',
  root_path: '/repo',
  is_git: true,
  explicit: true,
  has_setup_script: false,
  ready_worktrees_count: 26,
  active_chats_count: 0,
  archived_chats_count: 0,
};
const plain: Project = {
  ...project,
  key: 'plain',
  name: 'Plain folder',
  root_path: '/plain',
  is_git: false,
};
const localOnly: Project = { ...project, key: 'local', name: 'Local repo', root_path: '/local' };

/** A branch of the given kind with a server-qualified ref. */
function branch(name: string, remote?: string) {
  return {
    name,
    ref: `refs/${remote ? 'remotes' : 'heads'}/${name}`,
    remote,
    oid: 'oid',
    has_local: !remote,
  };
}

// Include enough refs to exercise filtering rather than only fixed fixtures.
const refs: ProjectGitRefs = {
  remote_branches: [
    branch('origin/main', 'origin'),
    { ...branch('origin/live', 'origin'), has_local: true },
    branch('origin/registered', 'origin'),
    branch('origin/external', 'origin'),
    { ...branch('origin/same-name', 'origin'), has_local: true },
    ...Array.from({ length: 121 }, (_, i) => branch(`origin/feature/${i}`, 'origin')),
  ],
  local_branches: [
    branch('main'),
    branch('live'),
    { ...branch('stale'), behind_count: 2, upstream: 'origin/feature/120' },
    branch('same-name'),
  ],
  default_ref: 'refs/remotes/origin/main',
  default_branch: 'main',
  main_checkout_branch: 'live',
  has_remote: true,
  occupancy: {
    live: { kind: 'main_checkout', path: '/repo', prunable: false },
    registered: { kind: 'registered_worktree', path: '/wt/0', worktree_id: 'wt0', prunable: false },
    external: { kind: 'external_worktree', path: '/external/checkout', prunable: false },
  },
};

/** A ready registered checkout with its navigation counts. */
function worktree(index: number): Worktree {
  return {
    id: `wt${index}`,
    project_key: project.key,
    path: `/wt/${index}`,
    branch: index === 0 ? 'registered' : `topic/${index}`,
    ownership: index === 25 ? 'external' : 'managed',
    chat_count: 2,
    running_count: 1,
    missing_on_disk: false,
  };
}

// The list contains ready choices and two unavailable entries that must never appear.
const worktrees = [
  ...Array.from({ length: 26 }, (_, i) => worktree(i)),
  { ...worktree(26), missing_on_disk: true },
  { ...worktree(27), cleanup_diagnostic: 'Cleanup incomplete' },
];

/** Installs launch fixtures while allowing each case to control submission or refresh. */
function fixture(handle: Parameters<typeof peer>[0] = () => undefined) {
  peer((path, body) => {
    const response = handle(path, body);
    if (response) return response;
    if (path === 'projects') return Response.json([project, localOnly, plain]);
    if (path === 'launch-options')
      return Response.json({
        configurations: ['Plan'],
        directories: [],
        workflows: [],
        revision: 'r',
      });
    if (path === 'projects/demo/git-refs') return Response.json(refs);
    if (path === 'projects/local/git-refs')
      return Response.json({
        ...refs,
        remote_branches: [],
        local_branches: [branch('renamed')],
        has_remote: false,
        default_branch: undefined,
        default_ref: 'refs/heads/renamed',
        occupancy: {},
      });
    if (path.startsWith('projects/demo/worktrees'))
      return Response.json({ main_checkout: { branch: 'live' }, worktrees });
    if (path.startsWith('projects/local/worktrees')) return Response.json({ worktrees: [] });
    if (path === 'workspace-resolution') return Response.json({ ...body, physical_cwd: body.cwd });
    return undefined;
  });
}

/** Opens New chat with the current fixture and optionally enters New worktree. */
async function openLaunch(newWorktree = true) {
  browse();
  await connect();
  fireEvent.click(screen.getByRole('button', { name: 'New chat' }));
  const dialog = within(await screen.findByRole('dialog'));
  if (newWorktree) fireEvent.click(await dialog.findByRole('button', { name: 'New worktree' }));
  return dialog;
}

// The launcher handles stale and occupied branches without offering checkout management.
it('searches remote and local refs, and resolves direct-checkout conflicts before local-name conflicts', async () => {
  // Arrange a remote default, an occupied branch of each kind, and a stale local ref.
  fixture();
  const dialog = await openLaunch();
  expect(await dialog.findByTitle('origin/main')).toHaveTextContent('origin/main');
  expect(dialog.queryByRole('checkbox', { name: /directly/ })).toBeNull();

  // Act by searching among over 120 refs; assert only the matching option remains.
  fireEvent.mouseDown(dialog.getByRole('combobox', { name: 'Base branch' }));
  fireEvent.change(
    await screen.findByRole('textbox', { name: 'Search remote and local branches' }),
    { target: { value: 'feature/120' } },
  );
  fireEvent.click(await screen.findByRole('option', { name: 'origin/feature/120' }));
  await chooseOption('Base branch', 'stale');
  fireEvent.click(dialog.getByRole('button', { name: 'Switch to origin/feature/120' }));
  expect(dialog.getByTitle('origin/feature/120')).toHaveTextContent('origin/feature/120');

  // Act by choosing the occupied main branch from both source groups.
  for (const name of ['origin/live', 'live']) {
    await chooseOption('Base branch', name);
    fireEvent.click(dialog.getByRole('checkbox', { name: 'Check out live directly' }));
    expect(dialog.getByRole('button', { name: 'Start chat' })).toBeDisabled();
    fireEvent.click(dialog.getByRole('button', { name: 'Use Main checkout' }));
    expect(dialog.getByRole('button', { name: 'Main checkout' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    fireEvent.click(dialog.getByRole('button', { name: 'New worktree' }));
  }
  await chooseOption('Base branch', 'origin/registered');
  fireEvent.click(dialog.getByRole('checkbox', { name: 'Check out registered directly' }));
  fireEvent.click(dialog.getByRole('button', { name: 'Use existing worktree' }));
  expect(dialog.getByRole('button', { name: /registered.*2 chats/ })).toHaveAttribute(
    'aria-pressed',
    'true',
  );

  // Act and assert that external conflicts stay in New chat without import controls.
  fireEvent.click(dialog.getByRole('button', { name: 'New worktree' }));
  await chooseOption('Base branch', 'origin/external');
  fireEvent.click(dialog.getByRole('checkbox', { name: 'Check out external directly' }));
  expect(dialog.getByTitle('/external/checkout')).toBeVisible();
  expect(dialog.getByText(/import it in Project settings/)).toBeVisible();
  expect(dialog.getByRole('button', { name: 'Start chat' })).toBeDisabled();
  fireEvent.click(dialog.getByRole('button', { name: 'Create new branch instead' }));
  expect(dialog.getByRole('button', { name: 'Start chat' })).toBeEnabled();
  await chooseOption('Base branch', 'origin/same-name');
  fireEvent.click(dialog.getByRole('checkbox', { name: 'Check out same-name directly' }));
  expect(dialog.getByText(/Local branch same-name already exists/)).toBeVisible();
  expect(dialog.getByRole('button', { name: 'Start chat' })).toBeDisabled();
});

// Switching back to Main checkout never carries along the last Existing selection.
it('searches ready checkouts and launches Main checkout without the previous worktree id', async () => {
  // Arrange ready, missing and cleanup-failed checkouts; capture the eventual task body.
  const submitted: unknown[] = [];
  fixture((path, body) => {
    if (path === 'tasks') {
      submitted.push(body);
      return Response.json(
        {
          operation_id: body.operation_id,
          task_id: task.id,
          disposition: 'admitted',
          kind: 'create',
        },
        { status: 202 },
      );
    }
  });
  const dialog = await openLaunch(false);
  fireEvent.click(await dialog.findByRole('button', { name: 'Existing (26)' }));
  const search = dialog.getByRole('textbox', { name: 'Search worktrees' });
  fireEvent.change(search, { target: { value: '/wt/25' } });
  const selected = dialog.getByRole('button', { name: /topic\/25.*External.*2 chats.*1 running/ });
  fireEvent.click(selected);
  expect(dialog.getByTitle('/wt/25')).toHaveTextContent('/wt/25');
  // Act by returning to Main checkout and starting there.
  fireEvent.click(dialog.getByRole('button', { name: 'Main checkout' }));
  fireEvent.click(dialog.getByRole('button', { name: 'Start chat' }));
  // Assert the selected project root, without a worktree id.
  await waitFor(() => expect(submitted).toHaveLength(1));
  expect(submitted[0]).toMatchObject({ cwd: '/repo', physical_cwd: '/repo' });
  expect(submitted[0]).not.toHaveProperty('worktree_id');
});

// Remote failure preserves cached branches and the choice to provision without fetching.
it('uses complete diagnostics and cached refs after a failed manual refresh', async () => {
  // Arrange an offline remote and a provisioning failure with full output stored separately.
  const output = `start\n${'x'.repeat(65_536)}\ncomplete setup output`;
  const error = 'fatal: repository unreachable\nremote connection refused';
  const requests: unknown[] = [];
  const fetches: unknown[] = [];
  const readOutput = vi.fn();
  fixture((path, body) => {
    if (path === 'projects/demo/git-fetch') {
      fetches.push(body);
      return Response.json({ error, code: 'git_fetch_failed', cached_refs: refs }, { status: 502 });
    }
    if (path === 'worktrees') {
      requests.push(body);
      return Response.json(
        {
          status: 'failed',
          phase: 'failed',
          operation_id: body.operation_id,
          error: 'Setup failed',
          has_output: true,
        },
        { status: 202 },
      );
    }
    if (path.endsWith('/output')) {
      readOutput();
      return new Response(output);
    }
  });
  const dialog = await openLaunch();
  // Act by fetching, retrying the remote, then starting with the cached remote ref.
  fireEvent.click(await dialog.findByRole('button', { name: 'Refresh remote branches' }));
  expect(await dialog.findByRole('alert')).toHaveTextContent(error.replace('\n', ' '));
  fireEvent.click(dialog.getByRole('button', { name: 'Retry' }));
  await waitFor(() => expect(fetches).toEqual([{ remote: 'origin' }, { remote: 'origin' }]));
  expect(dialog.getByTitle('origin/main')).toBeVisible();
  fireEvent.click(dialog.getByRole('button', { name: 'Start chat' }));
  // Assert the unchecked fetch flag and lazy retrieval of the entire setup output.
  expect(await dialog.findByText('Setup failed')).toBeVisible();
  expect(requests).toEqual([
    expect.objectContaining({ base_ref: 'refs/remotes/origin/main', fetch_before_create: false }),
  ]);
  expect(readOutput).not.toHaveBeenCalled();
  fireEvent.click(dialog.getByRole('button', { name: 'Show full output' }));
  expect((await dialog.findByText(/complete setup output/)).textContent).toBe(output);
});

// A rename can supply the picker default without protecting that branch from direct checkout.
it('omits remote controls for local-only projects and workspace controls for non-Git directories', async () => {
  // Arrange Git projects with and without remotes and a plain directory.
  fixture();
  const dialog = await openLaunch(false);
  // Act by switching from the default project to a local-only repo.
  fireEvent.click(await dialog.findByRole('button', { name: 'Switch project' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Local repo' }));
  fireEvent.click(dialog.getByRole('button', { name: 'New worktree' }));
  // Assert the picker fallback remains available for direct checkout.
  expect(await dialog.findByRole('checkbox', { name: 'Check out renamed directly' })).toBeEnabled();
  expect(dialog.queryByRole('button', { name: 'Refresh remote branches' })).toBeNull();
  fireEvent.mouseDown(dialog.getByRole('combobox', { name: 'Base branch' }));
  expect(await screen.findByText('Local')).toBeInTheDocument();
  expect(screen.queryByText('Remote')).toBeNull();
  fireEvent.keyDown(screen.getByRole('textbox', { name: 'Search remote and local branches' }), {
    key: 'Escape',
  });
  // Act and assert a plain folder has no workspace options at all.
  fireEvent.click(dialog.getByRole('button', { name: 'Switch project' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Plain folder' }));
  expect(dialog.queryByRole('group', { name: 'Workspace' })).toBeNull();
  expect(dialog.getByText('/plain')).toBeInTheDocument();
});

// Inspecting a bare repository leaves New chat open, with no writes or launch target.
it('reports a bare repository inline in the folder browser', async () => {
  // Arrange a browsable host directory and the typed inspection rejection.
  fixture((path) => {
    if (path === 'projects') return Response.json([]);
    if (path.startsWith('directories')) return Response.json({ path: '/bare.git', entries: [] });
    if (path === 'projects/inspect')
      return Response.json(
        {
          code: 'bare_repository_unsupported',
          error: 'Bare Git repositories cannot be used as projects.',
        },
        { status: 422 },
      );
  });
  const dialog = await openLaunch(false);
  // Act by selecting the directory in Browse folder.
  fireEvent.click(dialog.getByRole('button', { name: 'Switch project' }));
  fireEvent.click(await screen.findByRole('button', { name: 'Browse folder…' }));
  const select = await dialog.findByRole('button', { name: 'Select current folder' });
  await waitFor(() => expect(select).toBeEnabled());
  fireEvent.click(select);
  // Assert the complete error stays beside the folder selection.
  expect(await dialog.findByRole('alert')).toHaveTextContent(
    'Bare Git repositories cannot be used as projects.',
  );
  expect(dialog.queryByRole('button', { name: 'Start chat' })).toBeNull();
});

// Cancel requests target the provisioned operation rather than submitting a chat.
it('cancels the in-progress operation in the workspace slot', async () => {
  // Arrange a server operation that enters setup and only settles on cancellation.
  let canceled = false;
  const cancellations: string[] = [];
  fixture((path, body) => {
    if (path === 'worktrees')
      return Response.json(
        { operation_id: body.operation_id, status: 'running', phase: 'creating' },
        { status: 202 },
      );
    if (path.startsWith('worktree-operations/'))
      return Response.json({
        operation_id: path.split('/').at(-1),
        status: canceled ? 'canceled' : 'running',
        phase: canceled ? 'canceled' : 'setup',
      });
  });
  const fetch = globalThis.fetch;
  globalThis.fetch = vi.fn((input, init) => {
    if (init?.method === 'DELETE') {
      cancellations.push(String(input));
      canceled = true;
    }
    return fetch(input, init);
  });
  const dialog = await openLaunch();
  // Act by provisioning, waiting for setup, then canceling inside the active slot.
  expect(await dialog.findByTitle('origin/main')).toHaveTextContent('origin/main');
  fireEvent.click(dialog.getByRole('button', { name: 'Start chat' }));
  await dialog.findByText('Running setup script…');
  fireEvent.click(dialog.getByRole('button', { name: 'Cancel worktree creation' }));
  // Assert one operation-specific cancellation and the canceled state.
  expect(await dialog.findByText('Worktree creation canceled.')).toBeVisible();
  expect(cancellations).toEqual([expect.stringMatching(/\/worktree-operations\/[0-9a-f]{32}$/)]);
});
