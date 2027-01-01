import { afterEach, describe, expect, it, vi } from 'vitest';
import * as workspace from './client';
import {
  buildFileContentUrl,
  buildFileViewerRoute,
  buildWebStreamUrl,
  fetchTasks,
  fetchWebFile,
  fileUrl,
  listDirectories,
  WebFileApiError,
} from './client';
import { fetchReviewStatus, git } from './git';
import { type WorkspaceTarget, workspaceTargetKey } from './types';

describe('Work-stage and board API', () => {
  const signal = new AbortController().signal;

  // Catalog and assignment calls serialize their distinct methods, bodies and escaped IDs.
  it.each([
    [() => workspace.fetchWorkStages(signal), '/work-stages', 'GET', undefined],
    [
      () => workspace.createWorkStage({ name: 'QA', category: 'waiting' }),
      '/work-stages',
      'POST',
      { name: 'QA', category: 'waiting' },
    ],
    [
      () => workspace.updateWorkStage('stage/a', { category: 'active' }),
      '/work-stages/stage%2Fa',
      'PATCH',
      { category: 'active' },
    ],
    [
      () => workspace.reorderWorkStages({ category: 'active', stage_ids: ['b', 'a'] }),
      '/work-stages/order',
      'PUT',
      { category: 'active', stage_ids: ['b', 'a'] },
    ],
    [() => workspace.deleteWorkStage('stage/a'), '/work-stages/stage%2Fa', 'DELETE', undefined],
    [
      () => workspace.setTaskWorkStage('task/a', 'stage/a'),
      '/tasks/task%2Fa/work-stage',
      'PUT',
      { stage_id: 'stage/a' },
    ],
    [() => workspace.setTaskWorkStage('task/a'), '/tasks/task%2Fa/work-stage', 'PUT', {}],
  ] as const)('sends %s through the transport', async (call, path, method, body) => {
    // Arrange the fetch transport and a response to pass through as JSON.
    const payload = { example: true };
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(Response.json(payload));
    // Act.
    const result = await call();
    // Assert the route, method, encoded body, and decoded result.
    const [url, init] = fetch.mock.calls[0] ?? [];
    expect(url).toBe(`/api/v1/web${path}`);
    expect(init?.method ?? 'GET').toBe(method);
    expect(init?.body === undefined ? undefined : JSON.parse(String(init.body))).toEqual(body);
    if (method === 'GET') expect(init?.signal).toBe(signal);
    expect(result).toEqual(payload);
    fetch.mockRestore();
  });

  // The board distinguishes its server default from explicit false and preserves zero offsets.
  it('serializes explicit board toggles and bounds', async () => {
    // Arrange the transport.
    const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async () => Response.json({}));
    // Act with default and explicit board settings.
    await workspace.fetchBoard({}, signal);
    await workspace.fetchBoard(
      {
        q: 'a & b',
        project: 'p/x',
        group: ['grp_a', 'ungrouped'],
        project_sort: 'name',
        include_unstaged: false,
        cell_limit: 100,
        lane_limit: 25,
        lane_offset: 0,
      },
      signal,
    );
    // Assert default omission and explicit parameter values.
    expect(fetch.mock.calls.map(([url]) => url)).toEqual([
      '/api/v1/web/board',
      '/api/v1/web/board?q=a+%26+b&project=p%2Fx&group=grp_a&group=ungrouped&project_sort=name&include_unstaged=false&cell_limit=100&lane_limit=25&lane_offset=0',
    ]);
    expect(fetch.mock.calls[1]?.[1]?.signal).toBe(signal);
    fetch.mockRestore();
  });
});

// Logical detail reads address individual facts and normalize session slots.
it('reads tool details by escaped owner, cursor and normalized slot', async () => {
  // Arrange an abortable transport.
  const signal = new AbortController().signal;
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async () => Response.json({}));
  try {
    // Act against both detail routes.
    await workspace.fetchTaskActivityDetail('task/a', 9, signal);
    await workspace.fetchSessionEntryDetail('session/a', 8, 2.9, signal);
    await workspace.fetchSessionEntryDetail('session/a', 8, -1);

    // Assert the operator paths and forwarded cancellation.
    expect(fetch.mock.calls.map(([url]) => url)).toEqual([
      '/api/v1/web/tasks/task%2Fa/activity/9',
      '/api/v1/sessions/session%2Fa/entries/8?slot=2',
      '/api/v1/sessions/session%2Fa/entries/8?slot=0',
    ]);
    expect(fetch.mock.calls.slice(0, 2).map(([, init]) => init?.signal)).toEqual([signal, signal]);
  } finally {
    fetch.mockRestore();
  }
});

// Task and session snapshot reads pass a rank independently of cursor bounds.
it('serializes absolute history seeks and durable anchors on both snapshot endpoints', async () => {
  // Arrange a snapshot with the wire position metadata.
  const snapshot = { count_before: 0, count_within: 1, count_after: 7, history_indices: [0] };
  const fetch = vi
    .spyOn(globalThis, 'fetch')
    .mockImplementation(async () => Response.json(snapshot));
  const signal = new AbortController().signal;
  try {
    // Act through both snapshot clients with a valid zero rank.
    const task = await workspace.fetchTask('task/a', { seek: 0, limit: 50 }, signal);
    const session = await workspace.fetchSessionDetail('session/a', { seek: 0, limit: 50 }, signal);
    await workspace.fetchTask('task/a', { around_cursor: 123 }, signal);
    await workspace.fetchSessionDetail('session/a', { around_cursor: 456 }, signal);

    // Assert a disjoint query and preservation of the snapshot's rank metadata.
    expect(fetch.mock.calls.map(([url]) => url)).toEqual([
      '/api/v1/web/tasks/task%2Fa?seek=0&limit=50',
      '/api/v1/sessions/session%2Fa?seek=0&limit=50',
      '/api/v1/web/tasks/task%2Fa?around_cursor=123',
      '/api/v1/sessions/session%2Fa?around_cursor=456',
    ]);
    expect(task).toEqual(snapshot);
    expect(session).toEqual(snapshot);
  } finally {
    fetch.mockRestore();
  }
});

describe('Project checkout Inspector API', () => {
  /** Registered project and checkout using reserved URL characters. */
  const target = {
    kind: 'project',
    projectKey: 'p/x',
    worktreeId: 'w:y',
  } satisfies WorkspaceTarget;
  /** URL shared by the project checkout operations. */
  const rootUrl = '/api/v1/web/projects/p%2Fx';

  // Project checkout reads keep the selected worktree and do not send a chat selector.
  it.each([
    [
      () => workspace.fetchWorkspaceFileTree(target, { path: '', includeIgnored: false }),
      '/files/tree',
      { worktree_id: 'w:y', path: '', include_ignored: 'false' },
    ],
    [
      () => workspace.searchWorkspaceFiles(target, { q: 'a b' }),
      '/files/search',
      { worktree_id: 'w:y', q: 'a b' },
    ],
    [
      () => workspace.fetchChanges(target, { base: 'refs/heads/main' }),
      '/changes',
      { worktree_id: 'w:y', base: 'refs/heads/main' },
    ],
    [
      () => workspace.fetchDiff(target, '/root', 'a.ts', { layer: 'staged' }),
      '/diff',
      { worktree_id: 'w:y', root: '/root', path: 'a.ts', layer: 'staged' },
    ],
    [() => workspace.listWebTerminals(target), '/terminals', { worktree_id: 'w:y' }],
    [
      () => fetchReviewStatus(target, { root: '/root', source_branch: 'topic' }),
      '/git/review',
      { worktree_id: 'w:y', root: '/root', source: 'topic' },
    ],
  ] as const)('reads the selected project workspace via %s', async (call, path, query) => {
    // Arrange a daemon response.
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(Response.json({}));
    try {
      // Act through real transport serialization.
      await call();
      // Assert that only the project checkout and operation filters cross the wire.
      const url = new URL(String(fetch.mock.calls[0]?.[0]), 'http://localhost');
      expect(url.pathname).toBe(rootUrl + path);
      expect(Object.fromEntries(url.searchParams)).toEqual(query);
    } finally {
      fetch.mockRestore();
    }
  });

  // Diff reads return bounded sections directly, and diff saves bind checkout selectors and structured errors.
  it('reads bounded diff sections and saves working-tree diff files with conflict/size errors', async () => {
    // Arrange a bounded diff response, a successful save, a 409 conflict, and a 413 size error.
    const signal = new AbortController().signal;
    const diff = {
      file: { path: 'a + b.ts', preview: 'text', index: { status: 'M' }, worktree: { status: '' } },
      sections: [
        {
          section: 'staged',
          kind: 'text',
          editable: false,
          old_content: '',
          new_content: 'new',
        },
      ],
    };
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(Response.json(diff))
      .mockResolvedValueOnce(Response.json({ content_hash: 'h2', size: 7 }))
      .mockResolvedValueOnce(
        Response.json(
          { code: 'conflict', error: 'File changed on disk', current_hash: 'h3' },
          { status: 409 },
        ),
      )
      .mockResolvedValueOnce(
        Response.json({ code: 'payload_too_large', error: 'Exceeds 1 MiB limit' }, { status: 413 }),
      );
    try {
      // Act by fetching the diff and exercising save success, conflict, and payload-too-large paths.
      const result = await workspace.fetchDiff(
        target,
        '/root',
        'a + b.ts',
        { layer: 'staged' },
        signal,
      );
      const saved = await workspace.saveDiffFile(
        target,
        { root: '/root', path: 'a + b.ts', content: 'updated', expected_hash: 'h1' },
        signal,
      );
      // Assert direct WebDiff return and PUT serialization with worktree_id.
      expect(result).toEqual(diff);
      expect(result.sections[0]?.old_content).toBe('');
      expect(saved).toEqual({ content_hash: 'h2', size: 7 });
      const [input, init] = fetch.mock.calls[1] ?? [];
      expect(String(input)).toBe(`${rootUrl}/diff/file`);
      expect(init).toMatchObject({ method: 'PUT', cache: 'no-store', signal });
      expect(JSON.parse(String(init?.body))).toEqual({
        root: '/root',
        path: 'a + b.ts',
        worktree_id: 'w:y',
        content: 'updated',
        expected_hash: 'h1',
      });
      await expect(
        workspace.saveDiffFile(target, {
          root: '/root',
          path: 'a + b.ts',
          content: 'updated',
          expected_hash: 'h1',
        }),
      ).rejects.toMatchObject({
        name: 'WebFileApiError',
        status: 409,
        code: 'conflict',
        currentHash: 'h3',
      });
      await expect(
        workspace.saveDiffFile(target, {
          root: '/root',
          path: 'a + b.ts',
          content: 'big',
          expected_hash: 'h3',
        }),
      ).rejects.toMatchObject({
        name: 'WebFileApiError',
        status: 413,
        code: 'payload_too_large',
      });
    } finally {
      fetch.mockRestore();
    }
  });

  // Grant-based file saves send PUT with expected_hash and expose conflict currentHash on 409.
  it('saves granted web files via PUT and preserves conflict currentHash', async () => {
    // Arrange a 200 save response followed by a 409 conflict envelope.
    const signal = new AbortController().signal;
    const updatedFile = { token: 't/1', name: 'a.ts', content_hash: 'h2', size: 5, text: 'hello' };
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(Response.json(updatedFile))
      .mockResolvedValueOnce(
        Response.json(
          { code: 'conflict', error: 'Modified externally', current_hash: 'h9' },
          { status: 409 },
        ),
      );
    try {
      // Act by saving and then triggering a conflict.
      const saved = await workspace.saveWebFile(
        't/1',
        { content: 'hello', expected_hash: 'h1' },
        signal,
      );
      // Assert URL encoding, method, payload, and conflict metadata.
      expect(saved).toEqual(updatedFile);
      const [url, init] = fetch.mock.calls[0] ?? [];
      expect(url).toBe('/api/v1/web/files/t%2F1');
      expect(init).toMatchObject({ method: 'PUT', cache: 'no-store', signal });
      expect(JSON.parse(String(init?.body))).toEqual({ content: 'hello', expected_hash: 'h1' });
      await expect(
        workspace.saveWebFile('t/1', { content: 'hello', expected_hash: 'h1' }),
      ).rejects.toMatchObject({
        name: 'WebFileApiError',
        status: 409,
        code: 'conflict',
        currentHash: 'h9',
      });
    } finally {
      fetch.mockRestore();
    }
  });

  // Browser requests always have one owner; only a project-relative open uses a worktree selector.
  it.each(['project', 'host'] as const)(
    'opens a file in %s scope with its allowed selector',
    async (scope) => {
      // Arrange a daemon file inspection.
      const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(Response.json({}));
      try {
        // Act through the grant request.
        await workspace.openBrowserFile(target, { scope, path: 'a.ts' });
        // Assert the project owner and scope-dependent selector.
        const [url, init] = fetch.mock.calls[0] ?? [];
        expect(url).toBe('/api/v1/web/files/open');
        expect(JSON.parse(String(init?.body))).toEqual({
          project_key: 'p/x',
          path: 'a.ts',
          scope,
          ...(scope === 'project' ? { worktree_id: 'w:y' } : {}),
        });
      } finally {
        fetch.mockRestore();
      }
    },
  );

  // Every project Git write uses the same checkout identity and preserves the expected root guard.
  it('sends all checkout Git commands under the project and starts its terminal', async () => {
    // Arrange common guard and branch arguments.
    const root = '/root';
    const pair = { root, source_branch: 'topic', target_branch: 'main' };
    const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async () => Response.json({}));
    try {
      // Act through all explicit write APIs.
      await Promise.all([
        git.stage(target, { root, paths: ['a.ts'] }),
        git.unstage(target, { root, all: true }),
        git.discard(target, { root, paths: ['a.ts'] }),
        git.deleteUntracked(target, { root, paths: ['b.ts'] }),
        git.commit(target, { root, message: 'Commit', expected_index_hash: 'index' }),
        git.push(target, { root, remote: 'origin', destination_branch: 'topic' }),
        git.fetch(target, { root }),
        git.pull(target, { root }),
        git.checkout(target, { root, branch: 'main' }),
        git.createReview(target, { ...pair, title: 'Review', description: '', draft: false }),
        git.draftCommit(target, { root, expected_index_hash: 'index' }),
        git.draftReview(target, pair),
        workspace.createWebTerminal(target, { cols: 80, rows: 24 }),
      ]);
      // Assert exact endpoints, guards, selector exclusivity and terminal dimensions.
      const paths = [
        'stage',
        'unstage',
        'discard',
        'delete-untracked',
        'commit',
        'push',
        'fetch',
        'pull',
        'checkout',
        'review',
        'draft-commit',
        'draft-review',
      ];
      expect(fetch.mock.calls.map(([url]) => url)).toEqual([
        ...paths.map((path) => `${rootUrl}/git/${path}`),
        `${rootUrl}/terminals`,
      ]);
      for (const [, init] of fetch.mock.calls.slice(0, -1)) {
        expect(init?.method).toBe('POST');
        const body = JSON.parse(String(init?.body));
        expect(body).toMatchObject({ root, worktree_id: 'w:y' });
        expect(body).not.toHaveProperty('session_id');
      }
      expect(JSON.parse(String(fetch.mock.calls.at(-1)?.[1]?.body))).toEqual({
        cols: 80,
        rows: 24,
        worktree_id: 'w:y',
      });
    } finally {
      fetch.mockRestore();
    }
  });

  // A checkout identity cannot collide with another owner or route namespace.
  it('separates owners containing delimiters from optional checkout selectors', () => {
    // Arrange comparable task and project identities.
    const main = { kind: 'project', projectKey: 'p:x' } as const;
    const linked = { kind: 'project', projectKey: 'p', worktreeId: 'x' } as const;
    const chat = { kind: 'task', taskId: 'p', sessionId: 'x' } as const;
    // Act and assert: all three scopes have stable distinct keys.
    expect(new Set([main, linked, chat].map(workspaceTargetKey)).size).toBe(3);
    expect(workspaceTargetKey({ ...main, worktreeId: undefined })).toBe(workspaceTargetKey(main));
  });
});

describe('File browser API', () => {
  const signal = new AbortController().signal;
  // All browser reads encode their scope and keep explicit empty or false filters.
  it.each([
    [
      'tasks/a%2Fb/files/tree?path=src%2Ftests&include_ignored=false',
      () =>
        workspace.fetchWorkspaceFileTree(
          { kind: 'task', taskId: 'a/b' },
          { path: 'src/tests', includeIgnored: false },
          signal,
        ),
    ],
    [
      'tasks/a%2Fb/files/search?q=a+b&include_ignored=true',
      () =>
        workspace.searchWorkspaceFiles(
          { kind: 'task', taskId: 'a/b' },
          { q: 'a b', includeIgnored: true },
          signal,
        ),
    ],
    [
      'fs/entries?path=%7E%2F&show_hidden=false&dirs_only=true&prefix=',
      () =>
        workspace.fetchHostEntries(
          { path: '~/', showHidden: false, dirsOnly: true, prefix: '' },
          signal,
        ),
    ],
    ['fs/entries', () => workspace.fetchHostEntries({}, signal)],
  ] as const)('reads %s with the file browser contract', async (path, request) => {
    // Arrange a listing response from the daemon.
    const payload = { entries: [], truncated: false };
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(Response.json(payload));
    try {
      // Act through the public API client.
      const result = await request();
      // Assert that cancellation and cache policy cross the transport boundary.
      expect(fetch).toHaveBeenCalledWith(
        `/api/v1/web/${path}`,
        expect.objectContaining({ signal, cache: 'no-store' }),
      );
      expect(result).toEqual(payload);
    } finally {
      fetch.mockRestore();
    }
  });

  // Browser listings preserve the original diagnostic on structured HTTP errors.
  it('retains the browser failure status, code, and message', async () => {
    // Arrange a stale checkout and a regular unstructured bad request.
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        Response.json({ code: 'stale_checkout', error: 'Checkout changed' }, { status: 409 }),
      )
      .mockResolvedValueOnce(Response.json({ error: 'Bad path' }, { status: 400 }));
    try {
      // Act and assert both error envelopes use the browser error contract.
      await expect(
        workspace.fetchWorkspaceFileTree({ kind: 'task', taskId: 't' }, {}),
      ).rejects.toMatchObject({
        name: 'FileBrowserApiError',
        status: 409,
        code: 'stale_checkout',
        message: 'Checkout changed',
      });
      await expect(workspace.fetchHostEntries({})).rejects.toMatchObject({
        status: 400,
        code: undefined,
        message: 'Bad path',
      });
    } finally {
      fetch.mockRestore();
    }
  });

  // Opening a file uses JSON POST and reports failures through the existing viewer contract.
  it('opens a file or preserves typed inspection errors', async () => {
    // Arrange a grant followed by a missing working directory response.
    const body = { task_id: 'a/b', scope: 'host', path: '~/notes/release.md' } as const;
    const payload = {
      token: 'grant',
      origin: { kind: 'task', id: 'a/b' },
      path: '/home/lee/notes/release.md',
    };
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(Response.json(payload))
      .mockResolvedValueOnce(
        Response.json(
          {
            code: 'missing_directory',
            error: 'Directory removed',
            path: payload.path,
            origin: payload.origin,
          },
          { status: 409 },
        ),
      );
    try {
      // Act and assert successful open returns the grant and uses the generated request wire shape.
      await expect(workspace.openWebFile(body, signal)).resolves.toEqual(payload);
      expect(fetch).toHaveBeenCalledWith(
        '/api/v1/web/files/open',
        expect.objectContaining({
          method: 'POST',
          body: JSON.stringify(body),
          cache: 'no-store',
          signal,
        }),
      );
      // Act and assert the failure retains file metadata for recovery.
      await expect(workspace.openWebFile(body)).rejects.toMatchObject({
        name: 'WebFileApiError',
        status: 409,
        code: 'missing_directory',
        message: 'Directory removed',
        path: payload.path,
        origin: payload.origin,
      });
    } finally {
      fetch.mockRestore();
    }
  });
});

describe('Workspace API', () => {
  const signal = new AbortController().signal;
  // Each operation sends the generated method, encoded path, and body.
  it.each([
    ['getProjects', () => workspace.getProjects(), '/projects', 'GET', undefined],
    [
      'inspectProjectPath',
      () => workspace.inspectProjectPath('/tmp/a', signal),
      '/projects/inspect',
      'POST',
      { path: '/tmp/a' },
    ],
    ['addProject', () => workspace.addProject('/tmp/a'), '/projects', 'POST', { path: '/tmp/a' }],
    [
      'addProject with groups',
      () => workspace.addProject('/tmp/a', 'Alpha', ['grp_1', 'grp_2']),
      '/projects',
      'POST',
      { path: '/tmp/a', display_name: 'Alpha', group_ids: ['grp_1', 'grp_2'] },
    ],
    ['getProject', () => workspace.getProject('a/b', signal), '/projects/a%2Fb', 'GET', undefined],
    [
      'updateProjectGeneral',
      () =>
        workspace.updateProjectGeneral('a/b', { display_name: 'Renamed', group_ids: ['grp_1'] }),
      '/projects/a%2Fb/general',
      'PATCH',
      { display_name: 'Renamed', group_ids: ['grp_1'] },
    ],
    [
      'getProjectGroups',
      () => workspace.getProjectGroups(signal),
      '/project-groups',
      'GET',
      undefined,
    ],
    [
      'createProjectGroup',
      () => workspace.createProjectGroup('Work'),
      '/project-groups',
      'POST',
      { name: 'Work' },
    ],
    [
      'updateProjectGroup',
      () => workspace.updateProjectGroup('grp/1', 'Work-Core'),
      '/project-groups/grp%2F1',
      'PATCH',
      { name: 'Work-Core' },
    ],
    [
      'deleteProjectGroup',
      () => workspace.deleteProjectGroup('grp/1'),
      '/project-groups/grp%2F1',
      'DELETE',
      undefined,
    ],
    [
      'updateProjectSetupScript',
      () => workspace.updateProjectSetupScript('a/b', 'echo setup'),
      '/projects/a%2Fb/setup-script',
      'PUT',
      { setup_script: 'echo setup' },
    ],
    [
      'getProjectGitRefs',
      () => workspace.getProjectGitRefs('a/b', signal),
      '/projects/a%2Fb/git-refs',
      'GET',
      undefined,
    ],
    [
      'fetchProjectGitRefs',
      () => workspace.fetchProjectGitRefs('a/b', 'origin', signal),
      '/projects/a%2Fb/git-fetch',
      'POST',
      { remote: 'origin' },
    ],
    [
      'inspectGitRefsByPath',
      () => workspace.inspectGitRefsByPath('/tmp/a', signal),
      '/git/refs',
      'POST',
      { path: '/tmp/a' },
    ],
    [
      'fetchGitRefsByPath',
      () => workspace.fetchGitRefsByPath('/tmp/a', undefined, signal),
      '/git/fetch',
      'POST',
      { path: '/tmp/a' },
    ],
    [
      'getProjectWorktrees',
      () => workspace.getProjectWorktrees('a/b', false, signal),
      '/projects/a%2Fb/worktrees?include_status=false',
      'GET',
      undefined,
    ],
    [
      'createWorktree',
      () =>
        workspace.createWorktree(
          { operation_id: 'o', project_key: 'a/b', base_ref: 'refs/heads/main' },
          signal,
        ),
      '/worktrees',
      'POST',
      { operation_id: 'o', project_key: 'a/b', base_ref: 'refs/heads/main' },
    ],
    [
      'getWorktreeOperation',
      () => workspace.getWorktreeOperation('op/a', signal),
      '/worktree-operations/op%2Fa',
      'GET',
      undefined,
    ],
    [
      'getWorktreeOperationOutput',
      () => workspace.getWorktreeOperationOutput('op/a', signal),
      '/worktree-operations/op%2Fa/output',
      'GET',
      undefined,
    ],
    [
      'cancelWorktreeOperation',
      () => workspace.cancelWorktreeOperation('op/a'),
      '/worktree-operations/op%2Fa',
      'DELETE',
      undefined,
    ],
    [
      'importExternalWorktree',
      () => workspace.importExternalWorktree('a/b', '/tmp/a'),
      '/projects/a%2Fb/worktrees/import',
      'POST',
      { path: '/tmp/a' },
    ],
    [
      'forgetExternalWorktree',
      () => workspace.forgetExternalWorktree('a/b', 'w/t'),
      '/projects/a%2Fb/worktrees/w%2Ft/forget',
      'POST',
      undefined,
    ],
    [
      'removeManagedWorktree',
      () =>
        workspace.removeManagedWorktree('a/b', 'w/t', {
          force_discard_uncommitted: true,
          delete_branch_name: 'feat/a',
          expected_branch_oid: 'abc',
        }),
      '/projects/a%2Fb/worktrees/w%2Ft?force_discard_uncommitted=true&delete_branch_name=feat%2Fa&expected_branch_oid=abc',
      'DELETE',
      undefined,
    ],
  ] as const)(
    'sends %s with the workspace wire contract',
    async (name, request, path, method, body) => {
      // Arrange a successful response, using plain text for operation output.
      const output = 'first\nlast\n';
      const fetch = vi
        .spyOn(globalThis, 'fetch')
        .mockResolvedValue(
          name === 'getWorktreeOperationOutput' ? new Response(output) : Response.json({}),
        );
      try {
        // Act via the public client.
        const result = await request();
        // Assert the request and its response representation.
        expect(fetch).toHaveBeenCalledOnce();
        const [url, init] = fetch.mock.calls[0] ?? [];
        expect(url).toBe(`/api/v1/web${path}`);
        expect(init?.method ?? 'GET').toBe(method);
        expect(init?.body ? JSON.parse(String(init.body)) : undefined).toEqual(body);
        if (name === 'getWorktreeOperationOutput') expect(result).toBe(output);
      } finally {
        fetch.mockRestore();
      }
    },
  );

  // Structured errors retain fields without being mistaken for workflow or lifecycle errors.
  it('preserves workspace and Git fetch diagnostics separately', async () => {
    // Arrange rejecting workspace operations with complete diagnostic details.
    const detail = {
      code: 'worktree_dirty',
      error: 'git diagnostic\nsecond line',
      managed_worktrees_count: 2,
      running_chats: 0,
      active_subagents: 1,
      modified_count: 3,
      untracked_count: 0,
      dirty_submodules: false,
      ignored_present: true,
      nested_checkout_path: '/nested',
      occupancy: { path: '/checkout' },
      existing_project: { key: 'p' },
    };
    const refs = { has_remote: true, remote_branches: [], local_branches: [] };
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(Response.json(detail, { status: 409 }))
      .mockResolvedValueOnce(
        Response.json(
          { code: 'git_fetch_failed', error: detail.error, cached_refs: refs },
          { status: 502 },
        ),
      );
    try {
      // Act and assert each route yields its own structured rejection.
      await expect(workspace.removeManagedWorktree('p', 'w')).rejects.toBeInstanceOf(
        workspace.WorkspaceApiError,
      );
      await expect(workspace.fetchGitRefsByPath('/p')).rejects.toMatchObject({
        name: 'GitFetchApiError',
        code: 'git_fetch_failed',
        message: detail.error,
        cached_refs: refs,
      });
      fetch.mockResolvedValueOnce(Response.json(detail, { status: 409 }));
      await expect(workspace.removeManagedWorktree('p', 'w')).rejects.toMatchObject({
        code: detail.code,
        message: detail.error,
        workspace: detail,
        review: undefined,
        activeWork: undefined,
      });
    } finally {
      fetch.mockRestore();
    }
  });
});

describe('API URL builders', () => {
  // File endpoints and viewer routes encode the same opaque grant.
  it('encodes grants as one path segment and keeps locators out of content requests', () => {
    // Arrange a grant containing a path separator.
    const token = 'a/b';

    // Act by constructing the reusable endpoint base for the grant.
    const base = fileUrl(token);

    // Assert the grant stays in one segment and the endpoint has no viewer locator.
    expect(base).toBe('/api/v1/web/files/a%2Fb');
    expect(buildFileViewerRoute(token)).toBe('/files/a%2Fb');
    expect(buildFileViewerRoute('abc', 2)).toBe('/files/abc#L2');
    expect(buildFileViewerRoute('abc', 2, 5)).toBe('/files/abc#L2-L5');
    expect(buildFileViewerRoute('abc', 2, 5, '/root & notes')).toBe(
      '/files/abc?base=%2Froot%20%26%20notes#L2-L5',
    );
    expect(buildFileContentUrl('a/b', false)).toBe('/api/v1/web/files/a%2Fb/content');
    expect(buildFileContentUrl('abc', true)).toBe('/api/v1/web/files/abc/content?download=true');
  });

  // Task navigation sends the selected project sort with applied filters and the page offset.
  it.each(['latest_chat', 'name'] as const)(
    'sends project sort %s with applied task filters and offset',
    async (sort) => {
      // Arrange the fetch transport and cancellation signal.
      const signal = new AbortController().signal;
      const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(Response.json({}));
      // Act by requesting a page with the chosen project sort.
      await fetchTasks(
        {
          archived: false,
          project_sort: sort,
          q: 'a & b',
          search_mode: 'projects',
          project: '',
          group: ['grp_1', 'ungrouped'],
          offset: 20,
          stage: ['a/b', 'none'],
          task_sort: 'created',
          parked_last: true,
        },
        signal,
      );
      // Assert the selected sort and applied filters reach the endpoint.
      expect(fetch).toHaveBeenCalledWith(
        `/api/v1/web/tasks?archived=false&project_sort=${sort}&q=a+%26+b&search_mode=projects&group=grp_1&group=ungrouped&offset=20&stage=a%2Fb&stage=none&task_sort=created&parked_last=true`,
        expect.objectContaining({ signal }),
      );
      fetch.mockRestore();
    },
  );

  // Empty stage or group selection and disabled parked ordering do not appear in the request.
  it('omits empty stage or group filters and false parked-last options', async () => {
    // Arrange a task page response.
    const signal = new AbortController().signal;
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(Response.json({}));
    // Act and assert the resulting query parameters.
    await fetchTasks({ stage: [], group: [], task_sort: 'stage', parked_last: false }, signal);
    expect(fetch).toHaveBeenLastCalledWith(
      '/api/v1/web/tasks?task_sort=stage',
      expect.objectContaining({ signal }),
    );
    fetch.mockRestore();
  });

  // Archive emptying sends unscoped DELETE by default and repeated group tokens plus scope fingerprint when scoped.
  it('serializes unscoped and group-scoped emptyArchive requests', async () => {
    // Arrange a mock transport for DELETE /archive.
    const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async () => Response.json({}));
    try {
      // Act with global, fingerprinted global, and group-scoped calls.
      await workspace.emptyArchive();
      await workspace.emptyArchive({
        scope_fingerprint: 'fp-global',
      });
      await workspace.emptyArchive({
        group: ['grp_1', 'ungrouped'],
        scope_fingerprint: 'fp-123',
      });
      // Assert the query string matches the archive contract.
      expect(fetch.mock.calls.map(([url, init]) => [url, init?.method])).toEqual([
        ['/api/v1/web/archive', 'DELETE'],
        ['/api/v1/web/archive?scope_fingerprint=fp-global', 'DELETE'],
        ['/api/v1/web/archive?group=grp_1&group=ungrouped&scope_fingerprint=fp-123', 'DELETE'],
      ]);
    } finally {
      fetch.mockRestore();
    }
  });

  // Verifies stream URL omits session and after_seq when no session is attached.
  it('builds stream URLs omitting unset params', () => {
    expect(buildWebStreamUrl()).toBe('/api/v1/web/stream');
    expect(buildWebStreamUrl(null, 5)).toBe('/api/v1/web/stream');
    expect(buildWebStreamUrl(null, 5, 'task', { monitor: true })).toBe(
      '/api/v1/web/stream?task=task&after_seq=5&monitor=true',
    );
    expect(buildWebStreamUrl('session', 5, 'task', { monitorOnly: true })).toBe(
      '/api/v1/web/stream?monitor_only=true',
    );
    expect(buildWebStreamUrl('sf-1', 0)).toBe('/api/v1/web/stream?session=sf-1&after_seq=0');
    expect(buildWebStreamUrl('sf-1', 42)).toBe('/api/v1/web/stream?session=sf-1&after_seq=42');
  });
});

// Scoped monitor reads preserve existing owner selectors and opt into background scheduling only when requested.
it('serializes independent decoration, status, and observation reads', async () => {
  // Arrange task and linked Project selectors.
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(async () => Response.json({}));
  const project = { kind: 'project', projectKey: 'project', worktreeId: 'linked' } as const;
  const task = { kind: 'task', taskId: 'root', sessionId: 'member' } as const;

  // Act by issuing both manual and automatic reads.
  await workspace.fetchFileDecorations(project, ['src', 'src/app.ts']);
  await workspace.fetchFileDecorations(task, ['src/app.ts'], true);
  await workspace.fetchCheckoutStatus('project', 'linked', true);
  await workspace.fetchWorkspaceFileTree({ kind: 'task', taskId: 'root', worktreePath: '/wt' }, {});
  await workspace.fetchCheckoutObservation('root', 'member');
  await workspace.fetchChanges(task, { automatic: true });
  await workspace.fetchDiff(project, '/repo', 'src/app.ts', { automatic: true });

  // Assert click-driven reads omit the automatic switch and task Files preserve the active member.
  expect(fetch.mock.calls.map(([url]) => String(url))).toEqual([
    '/api/v1/web/projects/project/file-decorations?worktree_id=linked',
    '/api/v1/web/tasks/root/file-decorations?session_id=member&automatic=true',
    '/api/v1/web/projects/project/checkout-status?worktree_id=linked&automatic=true',
    '/api/v1/web/tasks/root/files/tree?worktree_path=%2Fwt',
    '/api/v1/web/tasks/root/checkout-observation?session_id=member',
    '/api/v1/web/tasks/root/changes?session_id=member&automatic=true',
    '/api/v1/web/projects/project/diff?root=%2Frepo&path=src%2Fapp.ts&worktree_id=linked&automatic=true',
  ]);
  expect(fetch.mock.calls[0]?.[1]).toMatchObject({
    method: 'POST',
    body: JSON.stringify({ paths: ['src', 'src/app.ts'] }),
  });
  fetch.mockRestore();
});

// Existing workspace-aware operations preserve their added fields.
it('passes directory, task creation and checkout roster fields on the wire', async () => {
  // Arrange workspace-aware payloads and capture all three requests.
  const review = {
    root_branch: 'main',
    root_path: '/repo',
    workspaces: [
      { physical_cwd: '/repo', branch: 'main' },
      { physical_cwd: '/other', branch: 'feat/x', session_ids: ['a', 'b'] },
    ],
  };
  const fetch = vi
    .spyOn(globalThis, 'fetch')
    .mockResolvedValueOnce(Response.json({ entries: [{ already_added: true }] }))
    .mockResolvedValueOnce(Response.json({ operation_id: 'create-1' }, { status: 202 }))
    .mockResolvedValueOnce(Response.json(review));
  const signal = new AbortController().signal;
  try {
    // Act via the existing operations, including the journaled create entry point.
    await expect(listDirectories('/repo', true, signal, true)).resolves.toMatchObject({
      entries: [{ already_added: true }],
    });
    await workspace.submit(
      {
        kind: 'create',
        body: {
          cwd: '/tree',
          physical_cwd: '/tree',
          revision: 'r',
          configuration: 'test',
          worktree_id: 'w',
        },
      },
      'create-1',
      [],
    );
    await expect(workspace.fetchTaskCheckouts('task', signal)).resolves.toEqual(review);

    // Assert query and JSON names exactly match the generated wire shape.
    expect(fetch.mock.calls[2]?.[0]).toBe('/api/v1/web/tasks/task/checkouts');
    expect(fetch.mock.calls[0]?.[0]).toBe(
      '/api/v1/web/directories?path=%2Frepo&show_hidden=true&check_projects=true',
    );
    expect(JSON.parse(String(fetch.mock.calls[1]?.[1]?.body))).toMatchObject({
      worktree_id: 'w',
      operation_id: 'create-1',
    });
  } finally {
    fetch.mockRestore();
  }
});

// Compaction's draft origin stays in the client journal, not on the wire.
it('posts a compact request without its local draft marker', async () => {
  // Arrange an admitted response.
  const fetch = vi
    .spyOn(globalThis, 'fetch')
    .mockResolvedValueOnce(
      Response.json({ operation_id: 'compact-1', disposition: 'admitted' }, { status: 202 }),
    );
  try {
    // Act via the journaled client entry point.
    await workspace.submit(
      {
        kind: 'compact',
        task: 'task/id',
        body: { epoch: 1, capability_revision: 4 },
        fromDraft: true,
      },
      'compact-1',
      [],
    );
    // Assert the encoded route, method, and exact JSON body.
    const [url, init] = fetch.mock.calls[0] ?? [];
    expect(url).toBe('/api/v1/web/tasks/task%2Fid/compact');
    expect(init?.method).toBe('POST');
    expect(JSON.parse(String(init?.body))).toEqual({
      operation_id: 'compact-1',
      epoch: 1,
      capability_revision: 4,
    });
  } finally {
    fetch.mockRestore();
  }
});

describe('JSON API errors', () => {
  // The client presents diagnostics and optional recovery as separate sentences.
  it.each([
    [' Device fault ', '', 'Device fault'],
    ['Device fault', '   ', 'Device fault'],
    [' Device fault ', ' Choose another path. ', 'Device fault. Choose another path.'],
    ['Device fault. ', 'Choose another path.', 'Device fault. Choose another path.'],
    ['Device fault!', 'Choose another path.', 'Device fault! Choose another path.'],
    ['Device fault?', 'Choose another path.', 'Device fault? Choose another path.'],
  ])('formats error %j with recovery %j', async (error, recovery, message) => {
    // Arrange a structured API failure returned through fetch.
    const fetch = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValue(Response.json({ error, recovery }, { status: 400 }));
    try {
      // Act by requesting a directory listing.
      const request = listDirectories('/', false, new AbortController().signal);
      // Assert the original status and the human-readable error message.
      await expect(request).rejects.toMatchObject({ status: 400, message });
    } finally {
      fetch.mockRestore();
    }
  });
});

describe('fetchWebFile', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });
  it('passes cancellation through and preserves empty text', async () => {
    const fetcher = vi.fn().mockResolvedValue(Response.json({ text: '' }));
    vi.stubGlobal('fetch', fetcher);
    const signal = new AbortController().signal;
    expect(await fetchWebFile('a/b', signal)).toEqual({ text: '' });
    expect(fetcher).toHaveBeenCalledWith(
      '/api/v1/web/files/a%2Fb',
      expect.objectContaining({ signal }),
    );
  });
  it('separates interrupted response bodies from malformed JSON and cancellation', async () => {
    // Arrange a transport failure after headers, a complete invalid payload and an abort.
    const broken = new ReadableStream({
      start(controller) {
        controller.error(new TypeError('terminated'));
      },
    });
    const abort = new AbortController();
    abort.abort();
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(new Response(broken))
        .mockResolvedValueOnce(new Response('{'))
        .mockRejectedValueOnce(abort.signal.reason),
    );

    // Act and assert only the dropped body is a daemon connectivity error.
    const error = await fetchWebFile('t').catch((e) => e);
    expect(error).toBeInstanceOf(WebFileApiError);
    expect(error).toMatchObject({ status: 0, message: 'terminated' });
    await expect(fetchWebFile('t')).rejects.toBeInstanceOf(SyntaxError);
    await expect(fetchWebFile('t', abort.signal)).rejects.toBe(abort.signal.reason);
  });

  it('distinguishes structured and plain HTTP errors from network failures', async () => {
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockResolvedValueOnce(
          Response.json(
            {
              code: 'file_not_found',
              error: 'gone',
              path: '/x',
              origin: { kind: 'session', id: 's' },
            },
            { status: 404 },
          ),
        )
        .mockResolvedValueOnce(new Response('gateway', { status: 502 }))
        .mockRejectedValueOnce(new TypeError('offline')),
    );
    const error = await fetchWebFile('t').catch((e) => e);
    expect(error).toBeInstanceOf(WebFileApiError);
    expect(error).toMatchObject({
      status: 404,
      code: 'file_not_found',
      message: 'gone',
      path: '/x',
      origin: { kind: 'session', id: 's' },
    });
    await expect(fetchWebFile('t')).rejects.toMatchObject({ status: 502, message: 'gateway' });
    await expect(fetchWebFile('t')).rejects.toMatchObject({ status: 0, message: 'offline' });
  });
});

describe('Launch controls and workflow options API', () => {
  // Verifies workflow-options and model refresh endpoints serialize URLs, methods, bodies, and abort signals.
  it.each([
    [
      (signal: AbortSignal) => workspace.workflowOptions(signal),
      '/workflow-options',
      'GET',
      undefined,
    ],
    [
      (signal: AbortSignal) => workspace.refreshOrchestratorModels('org/codex', 'rev-2', signal),
      '/orchestrators/org%2Fcodex/models/refresh',
      'POST',
      { revision: 'rev-2' },
    ],
    [
      (signal: AbortSignal) => workspace.refreshTaskModels('task/42', signal),
      '/tasks/task%2F42/models/refresh',
      'POST',
      undefined,
    ],
  ] as const)('sends %s through the operator transport', async (call, path, method, body) => {
    // Arrange a mock fetch transport and abort signal.
    const signal = new AbortController().signal;
    const payload = { ok: true };
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValue(Response.json(payload));
    try {
      // Act by invoking the API client helper.
      const result = await call(signal);

      // Assert route, HTTP method, body encoding, and forwarded signal.
      const [url, init] = fetchSpy.mock.calls[0] ?? [];
      expect(url).toBe(`/api/v1/web${path}`);
      expect(init?.method ?? 'GET').toBe(method);
      expect(init?.body === undefined ? undefined : JSON.parse(String(init.body))).toEqual(body);
      expect(init?.signal).toBe(signal);
      expect(result).toEqual(payload);
    } finally {
      fetchSpy.mockRestore();
    }
  });

  // Verifies create intent includes model and thinking only when explicitly provided.
  it('serializes optional model and thinking on chat creation and omits them when unset', async () => {
    // Arrange a mock fetch transport capturing posted JSON payloads.
    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockImplementation(async () => Response.json({ task_id: 't1', disposition: 'admitted' }));
    try {
      // Act with an explicit model/thinking override and with a cold-start default creation.
      await workspace.submit(
        {
          kind: 'create',
          body: {
            cwd: '/repo',
            physical_cwd: '/repo',
            configuration: 'codex',
            revision: 'r1',
            model: 'gpt-5.4-mini',
            thinking: 'medium',
          },
        },
        'op-1',
        [],
      );
      await workspace.submit(
        {
          kind: 'create',
          body: {
            cwd: '/repo',
            physical_cwd: '/repo',
            configuration: 'codex',
            revision: 'r1',
          },
        },
        'op-2',
        [],
      );

      // Assert explicit fields are serialized and absent fields are omitted from the wire body.
      const first = JSON.parse(String(fetchSpy.mock.calls[0]?.[1]?.body));
      const second = JSON.parse(String(fetchSpy.mock.calls[1]?.[1]?.body));
      expect(first).toMatchObject({ model: 'gpt-5.4-mini', thinking: 'medium' });
      expect(second).not.toHaveProperty('model');
      expect(second).not.toHaveProperty('thinking');
    } finally {
      fetchSpy.mockRestore();
    }
  });
});
