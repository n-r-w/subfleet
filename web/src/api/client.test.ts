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
      '/api/v1/web/board?q=a+%26+b&project=p%2Fx&project_sort=name&include_unstaged=false&cell_limit=100&lane_limit=25&lane_offset=0',
    ]);
    expect(fetch.mock.calls[1]?.[1]?.signal).toBe(signal);
    fetch.mockRestore();
  });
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

describe('File browser API', () => {
  const signal = new AbortController().signal;
  // All browser reads encode their scope and keep explicit empty or false filters.
  it.each([
    [
      'tasks/a%2Fb/files/tree?path=src%2Ftests&include_ignored=false',
      () =>
        workspace.fetchTaskFileTree('a/b', { path: 'src/tests', includeIgnored: false }, signal),
    ],
    [
      'tasks/a%2Fb/files/search?q=a+b&include_ignored=true',
      () => workspace.searchTaskFiles('a/b', { q: 'a b', includeIgnored: true }, signal),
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
      await expect(workspace.fetchTaskFileTree('t', {})).rejects.toMatchObject({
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
    ['getProject', () => workspace.getProject('a/b', signal), '/projects/a%2Fb', 'GET', undefined],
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
    ['listAllWorktrees', () => workspace.listAllWorktrees(signal), '/worktrees', 'GET', undefined],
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
      'discoverExternalWorktrees',
      () => workspace.discoverExternalWorktrees('a/b', signal),
      '/projects/a%2Fb/worktrees/discover',
      'GET',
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
          project_sort: sort,
          q: 'a & b',
          hide_external: false,
          active_workflow: true,
          project: '',
          offset: 20,
          checkout: 'main',
          stage: ['a/b', 'none'],
          task_sort: 'created',
          parked_last: true,
        },
        signal,
      );
      // Assert the selected sort and applied filters reach the endpoint.
      expect(fetch).toHaveBeenCalledWith(
        `/api/v1/web/tasks?project_sort=${sort}&q=a+%26+b&active_workflow=true&offset=20&checkout=main&stage=a%2Fb&stage=none&task_sort=created&parked_last=true`,
        expect.objectContaining({ signal }),
      );
      fetch.mockRestore();
    },
  );

  // Empty stage selection and disabled parked ordering do not appear in the request.
  it('omits empty stage filters and false parked-last options', async () => {
    // Arrange a task page response.
    const signal = new AbortController().signal;
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(Response.json({}));
    // Act and assert the resulting query parameters.
    await fetchTasks({ stage: [], task_sort: 'stage', parked_last: false }, signal);
    expect(fetch).toHaveBeenLastCalledWith(
      '/api/v1/web/tasks?task_sort=stage',
      expect.objectContaining({ signal }),
    );
    fetch.mockRestore();
  });

  // Verifies stream URL omits session and after_seq when no session is attached.
  it('builds stream URLs omitting unset params', () => {
    expect(buildWebStreamUrl()).toBe('/api/v1/web/stream');
    expect(buildWebStreamUrl(null, 5)).toBe('/api/v1/web/stream');
    expect(buildWebStreamUrl('sf-1', 0)).toBe('/api/v1/web/stream?session=sf-1&after_seq=0');
    expect(buildWebStreamUrl('sf-1', 42)).toBe('/api/v1/web/stream?session=sf-1&after_seq=42');
  });
});

// Existing workspace-aware operations preserve their added fields.
it('passes directory, task creation and changes checkout fields on the wire', async () => {
  // Arrange workspace-aware payloads and capture all three requests.
  const review = {
    root_branch: 'main',
    root_path: '/repo',
    workspaces: [{ branch: 'feat/x', session_count: 2 }],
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
    );
    await expect(workspace.fetchChanges('task', undefined, signal)).resolves.toEqual(review);

    // Assert query and JSON names exactly match the generated wire shape.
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
