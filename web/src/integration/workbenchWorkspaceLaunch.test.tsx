import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { Project, ProjectGitRefs, Worktree } from '../api/types';
import { emptyProjectPage } from '../test/fixtures';
import { browse, StubEventSource, task } from '../test/shell';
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
    branch('other/topic', 'other'),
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
    if (path.startsWith('tasks?')) return Response.json(emptyProjectPage(project));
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
  fireEvent.click(await screen.findByRole('button', { name: `New chat in ${project.name}` }));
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
  const newBranch = dialog.getByRole('textbox', { name: 'New branch name' });
  fireEvent.change(newBranch, { target: { value: 'draft' } });
  fireEvent.click(dialog.getByRole('checkbox', { name: 'Check out registered directly' }));
  expect(dialog.getByRole('textbox', { name: 'New branch name' })).toBeDisabled();
  fireEvent.click(dialog.getByRole('checkbox', { name: 'Check out registered directly' }));
  expect(newBranch).toHaveValue('draft');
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

// Identically labelled refs remain distinct, and fetch uses only reported ownership.
it.each([undefined, 'upstream'])(
  'launches a custom-destination ref with remote %s',
  async (remote) => {
    // Arrange two equal display names with distinct full refs and a custom remote destination.
    const name = 'team/main';
    const baseRef = 'refs/remotes/team/main';
    const requests: unknown[] = [];
    fixture((path, body) => {
      if (path === 'projects/demo/git-refs')
        return Response.json({
          ...refs,
          remote_branches: [{ name, ref: baseRef, remote, oid: 'remote', has_local: false }],
          local_branches: [branch(name)],
          default_ref: 'refs/heads/team/main',
          default_branch: undefined,
        });
      if (path === 'worktrees') {
        requests.push(body);
        return Response.json(
          {
            status: 'failed',
            phase: 'failed',
            operation_id: body.operation_id,
            error: 'Test stop',
          },
          { status: 202 },
        );
      }
    });
    const dialog = await openLaunch();
    await dialog.findByTitle(name);
    // Act by picking the remote row instead of the selected, same-spelled local row.
    fireEvent.mouseDown(dialog.getByRole('combobox', { name: 'Base branch' }));
    const options = await screen.findAllByRole('option', { name });
    expect(options.map((option) => option.getAttribute('aria-selected'))).toEqual([
      'false',
      'true',
    ]);
    const [remoteOption] = options;
    if (!remoteOption) throw new Error('Remote option is missing');
    fireEvent.click(remoteOption);
    // Assert that only a ref with a reported owner supports direct checkout, without naming a guessed branch.
    const direct = dialog.queryByRole('checkbox', { name: /Check out .* directly/ });
    if (remote) expect(direct).toHaveAccessibleName('Check out base branch directly');
    else expect(direct).toBeNull();

    // Act by launching a new branch from the selected remote ref.
    fireEvent.click(dialog.getByRole('button', { name: 'Start chat' }));
    // Assert the full ref and reported ownership determine the request.
    await waitFor(() =>
      expect(requests).toEqual([
        expect.objectContaining({ base_ref: baseRef, fetch_before_create: !!remote }),
      ]),
    );
  },
);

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
  expect(within(selected).getByTitle('/wt/25')).toHaveTextContent('/wt/25');
  expect(selected).toHaveAccessibleName(/topic\/25.*External.*2 chats.*1 running.*\/wt\/25/);
  // Act by hiding the selected checkout; assert there is no invisible launch target.
  fireEvent.change(search, { target: { value: 'no matching checkout' } });
  expect(dialog.getByText('No matching worktrees.')).toBeInTheDocument();
  expect(dialog.getByRole('button', { name: 'Start chat' })).toBeDisabled();
  fireEvent.change(search, { target: { value: '/wt/25' } });
  expect(dialog.getByRole('button', { name: /topic\/25/ })).toHaveAttribute(
    'aria-pressed',
    'false',
  );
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
  await waitFor(() => expect(dialog.getByTitle('origin/main')).toBeVisible());
  fireEvent.click(dialog.getByRole('button', { name: 'Start chat' }));
  // Assert the unchecked fetch flag and lazy retrieval of the entire setup output.
  await waitFor(() => expect(dialog.getByText('Setup failed')).toBeVisible());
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
    if (path.startsWith('directories')) {
      const target = new URLSearchParams(path.split('?')[1]).get('path');
      return Response.json(
        target === '/bare.git'
          ? { path: target, entries: [] }
          : {
              path: '/huge',
              entries: Array.from({ length: 250 }, (_, i) => ({
                name: `Folder ${i}`,
                path: `/huge/${i}`,
              })),
            },
      );
    }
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
  expect(await dialog.findByRole('button', { name: 'Browse Folder 0' })).toBeInTheDocument();
  expect(dialog.queryAllByRole('button', { name: /^Browse Folder / })).toHaveLength(200);
  fireEvent.change(dialog.getByRole('textbox', { name: 'Filter folders' }), {
    target: { value: '249' },
  });
  expect(dialog.getByRole('button', { name: 'Browse Folder 249' })).toBeInTheDocument();
  const path = dialog.getByRole('textbox', { name: 'Directory path' });
  fireEvent.change(path, { target: { value: '/bare.git' } });
  fireEvent.keyDown(path, { key: 'Enter', code: 'Enter', keyCode: 13 });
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

// A duplicate click after a lost response must replay the original operation, not provision twice.
it('replays an ambiguous worktree admission and renews the identity after a terminal failure', async () => {
  // Arrange an admitted operation whose first response body cannot be read.
  const ids: string[] = [];
  fixture((path, body) => {
    if (path !== 'worktrees') return;
    ids.push(body.operation_id ?? '');
    if (ids.length === 1)
      return new Response(
        new ReadableStream({
          start: (controller) => controller.error(new Error('Connection interrupted')),
        }),
        { status: 202 },
      );
    return Response.json(
      { operation_id: body.operation_id, status: 'failed', phase: 'failed', error: 'Setup failed' },
      { status: 202 },
    );
  });
  const dialog = await openLaunch();
  await dialog.findByTitle('origin/main');
  const start = dialog.getByRole('button', { name: 'Start chat' });

  // Act by retrying the same payload after the body fails.
  fireEvent.click(start);
  await dialog.findByText('Connection interrupted');
  fireEvent.click(start);
  await dialog.findByText('Setup failed');
  // Assert the operation can be replayed and a terminal outcome permits a genuinely new attempt.
  expect(ids).toEqual([ids[0], ids[0]]);
  fireEvent.click(start);
  await waitFor(() => expect(ids).toHaveLength(3));
  expect(ids[2]).not.toBe(ids[0]);
});

// Live project updates must not retarget a launcher or change Step 2's ready checkout.
it('keeps the initial project through a live reorder and retries chat creation on the same worktree', async () => {
  // Arrange a pending checkout and a chat admission that rejects once.
  const requests: unknown[] = [];
  let reordered = false;
  let ready = false;
  let projectReads = 0;
  fixture((path, body) => {
    if (path === 'projects') {
      projectReads++;
      return Response.json(
        reordered ? [plain, { ...project, name: 'Demo refreshed' }] : [project, plain],
      );
    }
    if (path === 'worktrees')
      return Response.json(
        { operation_id: body.operation_id, status: 'running', phase: 'setup' },
        { status: 202 },
      );
    if (path.startsWith('worktree-operations/'))
      return Response.json(
        ready
          ? {
              operation_id: path.split('/').at(-1),
              status: 'succeeded',
              phase: 'ready',
              worktree: worktrees[0],
            }
          : { operation_id: path.split('/').at(-1), status: 'running', phase: 'setup' },
      );
    if (path === 'tasks') {
      requests.push(body);
      if (requests.length === 1)
        return Response.json({ error: 'Catalog changed', field: 'revision' }, { status: 409 });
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
  const dialog = await openLaunch();
  await dialog.findByTitle('origin/main');

  // Act by refreshing the catalog during setup; let the operation finish after the refresh.
  fireEvent.click(dialog.getByRole('button', { name: 'Start chat' }));
  await dialog.findByText('Running setup script…');
  reordered = true;
  act(() => StubEventSource.instances.at(-1)?.emitEvent('workspace_changed', { rev: 2 }));
  await waitFor(() => expect(projectReads).toBeGreaterThan(1));
  expect(await dialog.findByText('Demo refreshed')).toBeInTheDocument();
  ready = true;
  await dialog.findByText('Catalog changed');
  fireEvent.click(dialog.getByRole('button', { name: 'Retry' }));

  // Assert the initial and retried admissions use the same path and ID.
  await waitFor(() => expect(requests).toHaveLength(2));
  expect(requests).toEqual(
    Array(2).fill(
      expect.objectContaining({ cwd: '/wt/0', physical_cwd: '/wt/0', worktree_id: 'wt0' }),
    ),
  );
});

// Lost operation status is terminal for polling, but a transient read failure is not.
it('stops polling and unlocks after a typed missing-operation response', async () => {
  // Arrange one transient read failure followed by a missing operation.
  let reads = 0;
  fixture((path, body) => {
    if (path === 'worktrees')
      return Response.json(
        { operation_id: body.operation_id, status: 'running', phase: 'setup' },
        { status: 202 },
      );
    if (path.startsWith('worktree-operations/')) {
      reads++;
      return reads === 1
        ? Response.json({ error: 'Temporarily unavailable' }, { status: 503 })
        : Response.json(
            { error: 'Operation expired', code: 'operation_not_found' },
            { status: 404 },
          );
    }
  });
  const dialog = await openLaunch();
  await dialog.findByTitle('origin/main');
  // Act by starting provisioning and waiting for the two status reads.
  fireEvent.click(dialog.getByRole('button', { name: 'Start chat' }));
  await dialog.findByText('Temporarily unavailable');
  const cancel = dialog.getByRole('button', { name: 'Cancel' });
  expect(cancel).toBeDisabled();
  await dialog.findByText(/check Existing/i);
  // Assert the launcher unlocks and goes a polling interval without another request.
  expect(cancel).toBeEnabled();
  await expect(waitFor(() => expect(reads).toBeGreaterThan(2), { timeout: 500 })).rejects.toThrow();
  fireEvent.click(cancel);
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
});

// A failed implicit refresh of a local ref cannot disable fetch for another remote.
it('fetches the next remote after an implicit refresh fails on a local branch', async () => {
  // Arrange a two-remote repository and a failed refresh.
  const provisions: unknown[] = [];
  fixture((path, body) => {
    if (path === 'projects/demo/git-fetch')
      return Response.json(
        { error: 'Origin offline', code: 'git_fetch_failed', cached_refs: refs },
        { status: 502 },
      );
    if (path === 'worktrees') {
      provisions.push(body);
      return Response.json(
        { operation_id: body.operation_id, status: 'failed', phase: 'failed' },
        { status: 202 },
      );
    }
  });
  const dialog = await openLaunch();
  await dialog.findByTitle('origin/main');
  // Act by refreshing from a local ref, then choosing the other remote.
  await chooseOption('Base branch', 'main');
  fireEvent.click(dialog.getByRole('button', { name: 'Refresh remote branches' }));
  await dialog.findByText('Origin offline');
  await chooseOption('Base branch', 'other/topic');
  fireEvent.click(dialog.getByRole('button', { name: 'Start chat' }));
  // Assert automatic fetch is not suppressed for the newly selected remote.
  await waitFor(() =>
    expect(provisions).toEqual([
      expect.objectContaining({ base_ref: 'refs/remotes/other/topic', fetch_before_create: true }),
    ]),
  );
});

// Occupancy may be stale or may identify a registered checkout missing from the ready list.
it.each([
  { branch: 'registered', path: '/wt/0', prunable: true, ready: true },
  { branch: 'external', path: '/external/checkout', prunable: true, ready: true },
  { branch: 'registered', path: '/wt/0', prunable: false, ready: false },
])(
  'only offers a new branch for $branch occupancy when prunable=$prunable and ready=$ready',
  async ({ branch, path, prunable, ready }) => {
    // Arrange a stale occupancy or a registry row that is not selectable.
    fixture((request) => {
      if (request === 'projects/demo/git-refs')
        return Response.json({
          ...refs,
          occupancy: { ...refs.occupancy, [branch]: { ...refs.occupancy[branch], prunable } },
        });
      if (!ready && request.startsWith('projects/demo/worktrees'))
        return Response.json({ worktrees: [{ ...worktrees[0], missing_on_disk: true }] });
    });
    const dialog = await openLaunch();
    await dialog.findByTitle('origin/main');
    // Act by attempting a direct checkout.
    await chooseOption('Base branch', `origin/${branch}`);
    fireEvent.click(dialog.getByRole('checkbox', { name: `Check out ${branch} directly` }));
    // Assert the path is available and only a feasible recovery is offered.
    expect(dialog.getByTitle(path)).toBeInTheDocument();
    expect(dialog.queryByRole('button', { name: 'Use existing worktree' })).toBeNull();
    expect(dialog.queryByText(/import it in Project settings/)).toBeNull();
    expect(dialog.getByRole('button', { name: 'Start chat' })).toBeDisabled();
    fireEvent.click(dialog.getByRole('button', { name: 'Create new branch instead' }));
    expect(dialog.getByRole('button', { name: 'Start chat' })).toBeEnabled();
  },
);
