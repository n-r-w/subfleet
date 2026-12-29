import { act, renderHook } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { useLiveWorkspace } from './useLiveWorkspace';

afterEach(() => vi.unstubAllGlobals());

// A connected page replaces deduplicated demand and immediately reports when hidden.
it('submits one interest and replaces visibility without dropping it', async () => {
  // Arrange two visible consumers sharing the same directory.
  const fetch = vi.fn(async (_url: string, init?: RequestInit) =>
    Response.json({ revision: JSON.parse(String(init?.body)).revision }, { status: 202 }),
  );
  vi.stubGlobal('fetch', fetch);
  const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
  const { result } = renderHook(() => useLiveWorkspace());
  const interest = { key: 'root', kind: 'listing', scope: 'project', task_id: 'task' } as const;
  result.current.register(interest);
  result.current.register(interest);

  // Act by receiving the monitor handshake.
  await act(async () => result.current.ready({ connection_id: 'connection' }));

  // Assert demand has one copy of the directory.
  expect(fetch).toHaveBeenCalledTimes(1);
  expect(fetch).toHaveBeenLastCalledWith(
    '/api/v1/web/monitor/demand',
    expect.objectContaining({
      method: 'PUT',
    }),
  );
  const first = JSON.parse(String(fetch.mock.lastCall?.[1]?.body));
  expect(first).toMatchObject({
    connection_id: 'connection',
    revision: 1,
    visible: true,
    interests: [{ kind: 'listing', scope: 'project', task_id: 'task', key: expect.any(String) }],
  });
  expect(first.interests).toHaveLength(1);

  // Act by hiding the page while keeping both consumers mounted.
  visibility.mockReturnValue('hidden');
  await act(async () => document.dispatchEvent(new Event('visibilitychange')));

  // Assert the replacement preserves logical demand under a newer revision.
  expect(fetch).toHaveBeenLastCalledWith(
    '/api/v1/web/monitor/demand',
    expect.objectContaining({
      method: 'PUT',
      body: JSON.stringify({ ...first, revision: 2, visible: false }),
    }),
  );
  visibility.mockRestore();
});

// An unrecognized demand connection must be replaced rather than retried on the same stream.
it('requests a new stream when the daemon has dropped the connection', async () => {
  // Arrange a daemon that no longer knows the announced connection.
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => Response.json({ error: 'unknown connection' }, { status: 404 })),
  );
  const { result } = renderHook(() => useLiveWorkspace());
  const reconnect = vi.fn();
  result.current.opened(reconnect, vi.fn());

  // Act by submitting initial demand on the stale connection.
  await act(async () => result.current.ready({ connection_id: 'stale' }));

  // Assert recovery uses the transport reconnect path.
  expect(reconnect).toHaveBeenCalledTimes(1);
});

// Capacity limits lower-priority views and stale-revision responses do not replace current coverage.
it('keeps visible file demand in a full page and resends after a revision conflict', async () => {
  // Arrange more selectors than the server's 512-item limit.
  const fetch = vi.fn(async (_url: string, init?: RequestInit) =>
    Response.json({ revision: JSON.parse(String(init?.body)).revision }, { status: 202 }),
  );
  fetch.mockImplementationOnce(async () =>
    Response.json({ error: 'stale revision' }, { status: 409 }),
  );
  vi.stubGlobal('fetch', fetch);
  const { result } = renderHook(() => useLiveWorkspace());
  for (let i = 0; i < 512; i++)
    result.current.register({
      key: `folder-${i}`,
      kind: 'listing',
      task_id: 'task',
      scope: 'project',
      path: `folder-${i}`,
    });
  result.current.register({ key: 'search', kind: 'search', task_id: 'task' });
  result.current.register({ key: 'file', kind: 'file', token: 'grant' });

  // Act by connecting and accepting the newer replacement after the conflict.
  await act(async () => result.current.ready({ connection_id: 'monitor' }));

  // Assert demand honors priority and reports the omitted scope.
  const latest = JSON.parse(String(fetch.mock.lastCall?.[1]?.body));
  expect(latest.revision).toBe(2);
  expect(latest.interests).toHaveLength(512);
  expect(latest.interests[0]).toMatchObject({ kind: 'file' });
  expect(latest.interests.some(({ kind }: { kind: string }) => kind === 'search')).toBe(false);
  expect(result.current.snapshot().get('search')).toMatchObject({ state: 'partial' });

  // Act and assert: obsolete updates cannot clear or advance the latest projection.
  const key = latest.interests[0].key;
  act(() => result.current.update({ revision: 2, items: [{ key, state: 'ready', dirty: true }] }));
  act(() =>
    result.current.update({ revision: 1, items: [{ key, state: 'partial', dirty: true }] }),
  );
  expect(result.current.snapshot().get('file')).toMatchObject({ state: 'ready', tick: 1 });
});
