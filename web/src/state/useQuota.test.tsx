import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { WebQuotaResponse } from '../api/types';
import { useQuota } from './useQuota';
import type { StreamConnectionState } from './useWebStream';

/** Wraps hook tests in an isolated TanStack Query cache with retries disabled. */
function TestQueryWrapper({
  queryClient,
  children,
}: {
  /** Isolated query cache for this test case. */
  queryClient: QueryClient;
  /** Hook subtree under test. */
  children: ReactNode;
}) {
  return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
}

/** Builds a quota API response fixture with summary and optional detail fields. */
function makeQuotaResponse(overrides: Partial<WebQuotaResponse> = {}): WebQuotaResponse {
  return {
    display_mode: 'remaining',
    updated_at: '2026-12-30T09:58:12Z',
    refreshing: false,
    disabled_subscriptions: [],
    subscriptions: [
      {
        id: 'antigravity:default',
        name: 'Antigravity',
        short_name: 'AGY',
        enabled: true,
        updated_at: '2026-12-30T09:58:12Z',
        has_error: false,
        summary_windows: [
          {
            key: '5h',
            label: '5h',
            duration_seconds: 18000,
            remaining_percent: 87,
            reset_at: '2026-12-30T13:28:00Z',
          },
        ],
      },
      {
        id: 'codex:default',
        name: 'Codex',
        short_name: 'Codex',
        enabled: true,
        plan: 'Prolite',
        updated_at: '2026-12-30T09:58:12Z',
        has_error: false,
        summary_windows: [
          {
            key: 'wk',
            label: 'Weekly',
            duration_seconds: 604800,
            remaining_percent: 73,
            reset_at: '2027-01-06T03:00:00Z',
          },
        ],
      },
    ],
    ...overrides,
  };
}

/** Builds a resolved quota settings PATCH response payload. */
function makeSettingsPatchResponse(displayMode: 'remaining' | 'used', disabled: string[]) {
  return {
    namespace: 'quota',
    scope: 'global',
    fields: [
      {
        key: 'display_mode',
        kind: 'string',
        value: { kind: 'string', string_value: displayMode },
        source: 'global',
        explicit: true,
        inherited_value: { kind: 'string', string_value: 'remaining' },
        default_value: { kind: 'string', string_value: 'remaining' },
        allow_project_override: false,
        allow_empty: false,
      },
      {
        key: 'disabled_subscriptions',
        kind: 'string_list',
        value: { kind: 'string_list', string_list_value: disabled },
        source: 'global',
        explicit: true,
        inherited_value: { kind: 'string_list', string_list_value: [] },
        default_value: { kind: 'string_list', string_list_value: [] },
        allow_project_override: false,
        allow_empty: true,
      },
    ],
  };
}

describe('useQuota', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  // Switches strictly between summary and detail queries, retains summary while detail loads or fails, and never reverts on close.
  it('maintains single active query depth, handles detail failures, and preserves fresher detail on close', async () => {
    // Arrange a summary response followed by a failing detail fetch and then a fresher detail response.
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    const summaryData = makeQuotaResponse();
    const detailData = makeQuotaResponse({
      updated_at: '2026-12-30T10:05:00Z',
      subscriptions: summaryData.subscriptions.map((sub) =>
        sub.id === 'codex:default'
          ? {
              ...sub,
              updated_at: '2026-12-30T10:05:00Z',
              summary_windows: sub.summary_windows.map((win) => ({
                ...win,
                remaining_percent: 61,
              })),
              credits: { unlimited: false, balance: '62238.3570750000' },
              groups: [
                {
                  name: '',
                  windows: sub.summary_windows.map((win) => ({ ...win, remaining_percent: 61 })),
                },
              ],
            }
          : {
              ...sub,
              groups: [{ name: 'Gemini Models', windows: sub.summary_windows }],
            },
      ),
    });
    let detailAttempt = 0;
    let resolveSecondDetail!: (res: Response) => void;
    const requestedUrls: string[] = [];
    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      requestedUrls.push(url);
      if (url === '/api/v1/web/quota') {
        return Promise.resolve(Response.json(summaryData));
      }
      if (url === '/api/v1/web/quota?detail=true') {
        detailAttempt += 1;
        if (detailAttempt === 1) {
          return Promise.resolve(
            new Response(JSON.stringify({ error: 'detail backend timeout' }), {
              status: 500,
              headers: { 'Content-Type': 'application/json' },
            }),
          );
        }
        return new Promise<Response>((resolve) => {
          resolveSecondDetail = resolve;
        });
      }
      throw new Error(`Unexpected URL ${url}`);
    });

    const { result, rerender } = renderHook(
      ({ state }: { state: StreamConnectionState }) => useQuota(state),
      {
        initialProps: { state: 'connecting' as StreamConnectionState },
        wrapper: ({ children }) => (
          <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
        ),
      },
    );

    // Assert no quota request runs before the stream is live.
    expect(requestedUrls).toEqual([]);
    expect(result.current.visibleSubscriptions).toEqual([]);

    // Act by going live; assert only summary depth is queried.
    rerender({ state: 'live' });
    await waitFor(() => expect(result.current.visibleSubscriptions).toHaveLength(2));
    expect(requestedUrls).toEqual(['/api/v1/web/quota']);

    // Act by opening the popover when detail fails; assert summary remains usable and detail error is surfaced.
    act(() => result.current.setPopoverOpen(true));
    await waitFor(() => expect(result.current.detailError).toBe('detail backend timeout'));
    expect(result.current.visibleSubscriptions).toHaveLength(2);
    expect(requestedUrls).toEqual(['/api/v1/web/quota', '/api/v1/web/quota?detail=true']);

    // Act by retrying detail and resolving with fresher data.
    act(() => result.current.retryDetail());
    await waitFor(() => expect(detailAttempt).toBe(2));
    await act(async () => {
      resolveSecondDetail(Response.json(detailData));
    });
    await waitFor(() => expect(result.current.detailError).toBeNull());
    expect(result.current.updatedAt).toBe('2026-12-30T10:05:00Z');
    expect(
      result.current.visibleSubscriptions.find((s) => s.id === 'codex:default')?.credits?.balance,
    ).toBe('62238.3570750000');

    // Act by closing the popover; assert the fresher detail snapshot is retained instead of reverting to stale summary.
    act(() => result.current.setPopoverOpen(false));
    expect(result.current.popoverOpen).toBe(false);
    expect(result.current.updatedAt).toBe('2026-12-30T10:05:00Z');
    expect(
      result.current.visibleSubscriptions.find((s) => s.id === 'codex:default')?.summary_windows[0]
        ?.remaining_percent,
    ).toBe(61);

    // Act by reopening and then disconnecting; assert popover automatically closes on disconnect.
    act(() => result.current.setPopoverOpen(true));
    expect(result.current.popoverOpen).toBe(true);
    rerender({ state: 'disconnected' });
    await waitFor(() => expect(result.current.popoverOpen).toBe(false));
  });

  // Serializes rapid toggles via TanStack Query scope, preserves unrelated absent IDs, and rolls back failed writes cleanly.
  it('serializes rapid subscription toggles, preserves unrelated absent IDs, and rolls back failed writes', async () => {
    // Arrange initial quota state containing an unrelated absent subscription ID in disabled_subscriptions.
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    let serverDisabled = ['codex:old-home'];
    const patchPayloads: string[][] = [];
    const patchResolvers: Array<() => void> = [];

    vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
      const url = String(input);
      if (url === '/api/v1/web/quota') {
        return Promise.resolve(
          Response.json(
            makeQuotaResponse({
              disabled_subscriptions: [...serverDisabled],
              subscriptions: makeQuotaResponse().subscriptions.map((sub) => ({
                ...sub,
                enabled: !serverDisabled.includes(sub.id),
              })),
            }),
          ),
        );
      }
      if (url === '/api/v1/web/settings/quota' && init?.method === 'PATCH') {
        const body = JSON.parse(String(init.body)) as {
          values: { disabled_subscriptions?: { kind: string; string_list_value: string[] } };
        };
        const nextList = body.values.disabled_subscriptions?.string_list_value ?? [];
        patchPayloads.push(nextList);
        return new Promise<Response>((resolve) => {
          patchResolvers.push(() => {
            if (patchPayloads.length === 3) {
              resolve(
                new Response(JSON.stringify({ error: 'database busy' }), {
                  status: 500,
                  headers: { 'Content-Type': 'application/json' },
                }),
              );
              return;
            }
            serverDisabled = [...nextList];
            resolve(Response.json(makeSettingsPatchResponse('remaining', serverDisabled)));
          });
        });
      }
      throw new Error(`Unexpected ${init?.method ?? 'GET'} ${url}`);
    });

    const { result } = renderHook(() => useQuota('live'), {
      wrapper: ({ children }) => (
        <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
      ),
    });
    await waitFor(() => expect(result.current.subscriptions).toHaveLength(2));

    // Act by firing two rapid consecutive disables (Antigravity then Codex) before the first PATCH settles.
    act(() => {
      result.current.setSubscriptionEnabled('antigravity:default', false);
      result.current.setSubscriptionEnabled('codex:default', false);
    });

    // Assert immediate optimistic hiding of both subscriptions and strict serialized execution (only 1 PATCH in flight).
    expect(result.current.visibleSubscriptions).toHaveLength(0);
    expect(result.current.subscriptions.every((s) => !s.enabled)).toBe(true);
    await waitFor(() => expect(patchPayloads).toHaveLength(1));
    expect(patchPayloads[0]).toEqual(['codex:old-home', 'antigravity:default']);

    // Act by resolving the first PATCH; assert the second PATCH computes from the confirmed list including A and absent ID.
    await act(async () => {
      patchResolvers[0]?.();
    });
    await waitFor(() => expect(patchPayloads).toHaveLength(2));
    expect(patchPayloads[1]).toEqual(['codex:old-home', 'antigravity:default', 'codex:default']);

    await act(async () => {
      patchResolvers[1]?.();
    });
    await waitFor(() => expect(result.current.saveError).toBeNull());
    expect(result.current.visibleSubscriptions).toHaveLength(0);

    // Act by attempting to re-enable Antigravity when the third PATCH fails; assert optimistic rollback and inline error.
    act(() => {
      result.current.setSubscriptionEnabled('antigravity:default', true);
    });
    expect(result.current.subscriptions.find((s) => s.id === 'antigravity:default')?.enabled).toBe(
      true,
    );
    await waitFor(() => expect(patchPayloads).toHaveLength(3));
    expect(patchPayloads[2]).toEqual(['codex:old-home', 'codex:default']);

    await act(async () => {
      patchResolvers[2]?.();
    });
    await waitFor(() => expect(result.current.saveError).toBe('database busy'));
    expect(result.current.subscriptions.find((s) => s.id === 'antigravity:default')?.enabled).toBe(
      false,
    );
  });

  // Persists display mode switches optimistically and deduplicates manual refresh while pending or already refreshing.
  it('switches display mode optimistically and deduplicates manual refresh requests', async () => {
    // Arrange live quota state and controlled refresh/settings endpoints.
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    let resolveRefresh!: (res: Response) => void;
    let refreshCalls = 0;
    let modePatched: string | undefined;

    vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
      const url = String(input);
      if (url === '/api/v1/web/quota') {
        return Promise.resolve(
          Response.json(
            makeQuotaResponse({
              display_mode: (modePatched as 'remaining' | 'used') ?? 'remaining',
            }),
          ),
        );
      }
      if (url === '/api/v1/web/settings/quota' && init?.method === 'PATCH') {
        const body = JSON.parse(String(init.body)) as {
          values: { display_mode?: { kind: string; string_value: string } };
        };
        modePatched = body.values.display_mode?.string_value;
        return Promise.resolve(
          Response.json(makeSettingsPatchResponse(modePatched as 'remaining' | 'used', [])),
        );
      }
      if (url === '/api/v1/web/quota/refresh' && init?.method === 'POST') {
        refreshCalls += 1;
        return new Promise<Response>((resolve) => {
          resolveRefresh = resolve;
        });
      }
      throw new Error(`Unexpected ${init?.method ?? 'GET'} ${url}`);
    });

    const { result } = renderHook(() => useQuota('live'), {
      wrapper: ({ children }) => (
        <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
      ),
    });
    await waitFor(() => expect(result.current.visibleSubscriptions).toHaveLength(2));

    // Act by switching display mode to used.
    act(() => result.current.setDisplayMode('used'));
    expect(result.current.displayMode).toBe('used');
    await waitFor(() => expect(modePatched).toBe('used'));

    // Act by triggering manual refresh twice while the first POST is still pending.
    act(() => {
      result.current.refresh();
      result.current.refresh();
    });
    await waitFor(() => expect(refreshCalls).toBe(1));
    expect(result.current.refreshing).toBe(true);

    // Act by completing the 202 Accepted response.
    await act(async () => {
      resolveRefresh(new Response(null, { status: 202 }));
    });
    await waitFor(() => expect(result.current.refreshing).toBe(false));
    expect(result.current.refreshError).toBeNull();
    expect(refreshCalls).toBe(1);
  });
});
