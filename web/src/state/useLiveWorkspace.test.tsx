import { act, renderHook } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { useLiveWorkspace } from './useLiveWorkspace';

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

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

// A healthy stream can recover a lost hide request without sending stale demand after reveal.
it.each([false, true])('retries a transient hide failure (superseded: %s)', async (superseded) => {
  // Arrange an open stream and fail its first hidden replacement.
  vi.useFakeTimers();
  const fetch = vi.fn(async (_url: string, init?: RequestInit) =>
    Response.json({ revision: JSON.parse(String(init?.body)).revision }, { status: 202 }),
  );
  const visible = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
  vi.stubGlobal('fetch', fetch);
  const { result } = renderHook(useLiveWorkspace);
  await act(async () => result.current.ready({ connection_id: 'monitor' }));
  fetch.mockRejectedValueOnce(new TypeError('connection reset'));
  visible.mockReturnValue('hidden');
  await act(async () => document.dispatchEvent(new Event('visibilitychange')));
  const hidden = fetch.mock.lastCall?.[1]?.body;
  expect(result.current.connected()).toBe(false);

  // Act by waiting for recovery, optionally replacing the failed request first.
  if (superseded) {
    visible.mockReturnValue('visible');
    await act(async () => document.dispatchEvent(new Event('visibilitychange')));
  }
  await act(async () => vi.advanceTimersByTimeAsync(1000));

  // Assert demand was retried unchanged or replaced, and monitoring is healthy again.
  expect(fetch).toHaveBeenCalledTimes(3);
  if (superseded) expect(JSON.parse(String(fetch.mock.lastCall?.[1]?.body)).visible).toBe(true);
  else expect(fetch.mock.lastCall?.[1]?.body).toBe(hidden);
  expect(result.current.connected()).toBe(true);
});

// A rejected shape or oversized body cannot be repaired by replaying it.
it.each([400, 413])('does not retry a rejected demand body (%s)', async (status) => {
  // Arrange a replacement rejected by the daemon's input checks.
  vi.useFakeTimers();
  const fetch = vi.fn(async () => Response.json({ error: 'invalid demand' }, { status }));
  vi.stubGlobal('fetch', fetch);
  const { result } = renderHook(useLiveWorkspace);

  // Act by submitting the replacement and allowing every retry deadline to elapse.
  await act(async () => result.current.ready({ connection_id: 'monitor' }));
  await act(async () => vi.advanceTimersByTimeAsync(120_000));

  // Assert only one request was submitted and coverage did not report a healthy connection.
  expect(fetch).toHaveBeenCalledTimes(1);
  expect(result.current.connected()).toBe(false);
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

  // Act and assert: omitted-only membership changes are published without extra wire demand.
  const dispose = result.current.register({ key: 'extra', kind: 'search', task_id: 'extra' });
  await act(async () => {});
  expect(result.current.snapshot().get('extra')).toMatchObject({ state: 'partial' });
  await act(async () => dispose());
  expect(result.current.snapshot().has('extra')).toBe(false);
  expect(fetch).toHaveBeenCalledTimes(2);
});

// Older same-stream frames can invalidate retained keys but cannot bring back retired keys or coverage.
it('accepts a delayed dirty hint only for a retained wire key', async () => {
  // Arrange two selectors and remember the outgoing revision.
  const fetch = vi.fn(async (_url: string, init?: RequestInit) =>
    Response.json({ revision: JSON.parse(String(init?.body)).revision }, { status: 202 }),
  );
  vi.stubGlobal('fetch', fetch);
  const { result } = renderHook(useLiveWorkspace);
  result.current.register({ key: 'A', kind: 'file', token: 'A' });
  const retire = result.current.register({ key: 'C', kind: 'file', token: 'C' });
  await act(async () => result.current.ready({ connection_id: 'monitor' }));
  const first = JSON.parse(String(fetch.mock.lastCall?.[1]?.body));
  const [a, retired] = first.interests;
  act(() =>
    result.current.update({
      revision: first.revision,
      items: [{ key: a.key, state: 'ready', dirty: false }],
    }),
  );

  // Act by replacing one selector, adding another, and delivering the delayed frame.
  await act(async () => {
    retire();
    result.current.register({ key: 'C', kind: 'file', token: 'C' });
    result.current.register({ key: 'B', kind: 'file', token: 'B' });
  });
  const latest = JSON.parse(String(fetch.mock.lastCall?.[1]?.body));
  act(() =>
    result.current.update({
      revision: first.revision,
      items: [a, retired].map(({ key }) => ({ key, state: 'partial', dirty: true })),
    }),
  );

  // Assert retained A advances immediately with unchanged coverage; C does not advance.
  expect(result.current.snapshot().get('A')).toMatchObject({ state: 'ready', tick: 1 });
  expect(result.current.snapshot().get('C')).toMatchObject({ tick: 0 });
  act(() =>
    result.current.update({
      revision: latest.revision,
      items: [{ key: a.key, state: 'ready', dirty: false }],
    }),
  );
  expect(result.current.snapshot().get('A')).toMatchObject({ state: 'ready', tick: 1 });
});
