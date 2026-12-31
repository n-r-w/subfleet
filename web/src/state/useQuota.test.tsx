import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { WebQuotaResponse } from '../api/types';
import { createFleetRefreshCoalescer } from './fleetRefresh';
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

  // Cancels departing query depths and ignores late responses from retired detail, summary, or pre-disconnect reads.
  it('cancels departing depths and prevents late responses from overwriting newer state or preferences', async () => {
    // Arrange controlled summary and detail responses with observable AbortSignals.
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    const initialSummary = makeQuotaResponse({
      display_mode: 'remaining',
      disabled_subscriptions: [],
    });
    const staleDetail = makeQuotaResponse({
      display_mode: 'remaining',
      disabled_subscriptions: [],
      updated_at: '2026-12-30T09:58:12Z',
      subscriptions: initialSummary.subscriptions.map((sub) => ({
        ...sub,
        groups: [{ name: 'Default', windows: sub.summary_windows }],
      })),
    });
    const newerSummary = makeQuotaResponse({
      display_mode: 'used',
      disabled_subscriptions: ['codex:0123456789ab'],
      updated_at: '2026-12-30T10:10:00Z',
    });
    const newerDetail = makeQuotaResponse({
      display_mode: 'used',
      disabled_subscriptions: ['codex:0123456789ab'],
      updated_at: '2026-12-30T10:15:00Z',
      subscriptions: newerSummary.subscriptions.map((sub) => ({
        ...sub,
        groups: [{ name: 'Default', windows: sub.summary_windows }],
      })),
    });
    const postReconnectSummary = makeQuotaResponse({
      display_mode: 'remaining',
      disabled_subscriptions: ['codex:0123456789ab', 'antigravity:absent'],
      updated_at: '2026-12-30T10:20:00Z',
    });

    let summaryCalls = 0;
    let detailCalls = 0;
    let firstDetailSignal: AbortSignal | undefined;
    let resolveFirstDetail!: (res: Response) => void;
    let thirdSummarySignal: AbortSignal | undefined;
    let resolveThirdSummary!: (res: Response) => void;
    let preDisconnectDetailSignal: AbortSignal | undefined;
    let resolvePreDisconnectDetail!: (res: Response) => void;
    const patchedDisabled: string[][] = [];

    vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
      const url = String(input);
      if (url === '/api/v1/web/quota') {
        summaryCalls += 1;
        if (summaryCalls === 1) return Promise.resolve(Response.json(initialSummary));
        if (summaryCalls === 2) return Promise.resolve(Response.json(newerSummary));
        if (summaryCalls === 3) {
          thirdSummarySignal = init?.signal ?? undefined;
          return new Promise<Response>((resolve) => {
            resolveThirdSummary = resolve;
          });
        }
        return Promise.resolve(Response.json(postReconnectSummary));
      }
      if (url === '/api/v1/web/quota?detail=true') {
        detailCalls += 1;
        if (detailCalls === 1) {
          firstDetailSignal = init?.signal ?? undefined;
          return new Promise<Response>((resolve) => {
            resolveFirstDetail = resolve;
          });
        }
        if (detailCalls === 2) return Promise.resolve(Response.json(newerDetail));
        preDisconnectDetailSignal = init?.signal ?? undefined;
        return new Promise<Response>((resolve) => {
          resolvePreDisconnectDetail = resolve;
        });
      }
      if (url === '/api/v1/web/settings/quota' && init?.method === 'PATCH') {
        const body = JSON.parse(String(init.body)) as {
          values: { disabled_subscriptions?: { kind: string; string_list_value: string[] } };
        };
        const nextList = body.values.disabled_subscriptions?.string_list_value ?? [];
        patchedDisabled.push(nextList);
        return Promise.resolve(Response.json(makeSettingsPatchResponse('used', nextList)));
      }
      throw new Error(`Unexpected ${init?.method ?? 'GET'} ${url}`);
    });

    const { result, rerender } = renderHook(
      ({ state }: { state: StreamConnectionState }) => useQuota(state),
      {
        initialProps: { state: 'live' as StreamConnectionState },
        wrapper: ({ children }) => (
          <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
        ),
      },
    );
    await waitFor(() => expect(result.current.visibleSubscriptions).toHaveLength(2));

    // Act by opening popover (starting slow detail), closing it, and delivering a newer summary with used mode and absent ID.
    act(() => result.current.setPopoverOpen(true));
    await waitFor(() => expect(detailCalls).toBe(1));
    act(() => result.current.setPopoverOpen(false));
    await waitFor(() => expect(firstDetailSignal?.aborted).toBe(true));

    await act(async () => {
      await queryClient.invalidateQueries({ queryKey: ['quota'] }, { cancelRefetch: false });
    });
    await waitFor(() => expect(result.current.displayMode).toBe('used'));

    // Act by resolving the late retired detail body and toggling Codex; assert newer mode and absent ID survive.
    await act(async () => {
      resolveFirstDetail(Response.json(staleDetail));
    });
    expect(result.current.displayMode).toBe('used');
    expect(result.current.updatedAt).toBe('2026-12-30T10:10:00Z');

    act(() => result.current.setSubscriptionEnabled('codex:default', false));
    await waitFor(() => expect(patchedDisabled).toHaveLength(1));
    expect(patchedDisabled[0]).toEqual(['codex:0123456789ab', 'codex:default']);

    // Act in the reverse direction: trigger a slow summary, open popover for a newer detail, then release the late summary.
    await act(async () => {
      void queryClient.invalidateQueries({ queryKey: ['quota'] }, { cancelRefetch: false });
    });
    await waitFor(() => expect(summaryCalls).toBe(3));
    act(() => result.current.setPopoverOpen(true));
    await waitFor(() => expect(thirdSummarySignal?.aborted).toBe(true));
    await waitFor(() => expect(result.current.updatedAt).toBe('2026-12-30T10:15:00Z'));

    await act(async () => {
      resolveThirdSummary(Response.json(initialSummary));
    });
    expect(result.current.displayMode).toBe('used');
    expect(result.current.updatedAt).toBe('2026-12-30T10:15:00Z');

    // Act across disconnect and reconnect: start a slow detail read, disconnect, reconnect for a newer summary, then release the pre-disconnect detail.
    await act(async () => {
      void queryClient.invalidateQueries({ queryKey: ['quota'] }, { cancelRefetch: false });
    });
    await waitFor(() => expect(detailCalls).toBe(3));
    rerender({ state: 'disconnected' });
    await waitFor(() => expect(preDisconnectDetailSignal?.aborted).toBe(true));

    rerender({ state: 'live' });
    await act(async () => {
      await queryClient.invalidateQueries({ queryKey: ['quota'] }, { cancelRefetch: false });
    });
    await waitFor(() => expect(result.current.updatedAt).toBe('2026-12-30T10:20:00Z'));
    await act(async () => {
      resolvePreDisconnectDetail(Response.json(staleDetail));
    });
    expect(result.current.updatedAt).toBe('2026-12-30T10:20:00Z');
  });

  // Reconciles the authoritative shared quota settings disabled list before a queued toggle after an ambiguous PATCH failure, without overwriting open detail or blocking definite 4xx rejections.
  it('reconciles ambiguous PATCH failures via shared quota settings without clobbering open detail or blocking definite 4xx rejections', async () => {
    // Arrange initial state where the first PATCH commits on the server but returns a truncated body,
    // reconciliation runs against GET /api/v1/web/settings?namespace=quota, and a later definite 400 skips reconciliation.
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    let serverDisabled: string[] = [];
    let settingsReconcileGets = 0;
    let failNextSettingsRead = false;
    let holdSettingsRead = false;
    let releaseSettingsRead: (() => void) | null = null;
    const patchPayloads: string[][] = [];
    const patchHandlers: Array<() => void> = [];

    const baseSubs = [
      ...makeQuotaResponse().subscriptions,
      {
        id: 'codex:work',
        name: 'codex_work',
        short_name: 'codex_work',
        enabled: true,
        updated_at: '2026-12-30T09:58:12Z',
        has_error: false,
        summary_windows: [
          { key: '5h', label: '5h', duration_seconds: 18000, remaining_percent: 90 },
        ],
      },
    ];

    const detailWithGroups = makeQuotaResponse({
      updated_at: '2026-12-30T12:00:00Z',
      subscriptions: baseSubs.map((sub) => ({
        ...sub,
        updated_at: '2026-12-30T12:00:00Z',
        groups: [{ name: 'Gemini Models', windows: sub.summary_windows }],
      })),
    });

    vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
      const url = String(input);
      if (url === '/api/v1/web/quota') {
        return Promise.resolve(
          Response.json(
            makeQuotaResponse({
              disabled_subscriptions: [...serverDisabled],
              subscriptions: baseSubs.map((sub) => ({
                ...sub,
                enabled: !serverDisabled.includes(sub.id),
              })),
            }),
          ),
        );
      }
      if (url === '/api/v1/web/quota?detail=true') {
        return Promise.resolve(
          Response.json({
            ...detailWithGroups,
            disabled_subscriptions: [...serverDisabled],
            subscriptions: detailWithGroups.subscriptions.map((sub) => ({
              ...sub,
              enabled: !serverDisabled.includes(sub.id),
            })),
          }),
        );
      }
      if (url === '/api/v1/web/settings?namespace=quota') {
        settingsReconcileGets += 1;
        if (failNextSettingsRead) {
          failNextSettingsRead = false;
          return Promise.resolve(
            new Response(JSON.stringify({ error: 'database locked' }), {
              status: 500,
              headers: { 'Content-Type': 'application/json' },
            }),
          );
        }
        const reply = () =>
          Response.json({ namespaces: [makeSettingsPatchResponse('remaining', serverDisabled)] });
        if (holdSettingsRead) {
          holdSettingsRead = false;
          return new Promise<Response>((resolve) => {
            releaseSettingsRead = () => resolve(reply());
          });
        }
        return Promise.resolve(reply());
      }
      if (url === '/api/v1/web/settings/quota' && init?.method === 'PATCH') {
        const body = JSON.parse(String(init.body)) as {
          values: { disabled_subscriptions?: { kind: string; string_list_value: string[] } };
        };
        const nextList = body.values.disabled_subscriptions?.string_list_value ?? [];
        const attempt = patchPayloads.length + 1;
        patchPayloads.push(nextList);
        return new Promise<Response>((resolve) => {
          patchHandlers.push(() => {
            if (attempt === 1) {
              // Server commits A before the response stream truncates.
              serverDisabled = [...nextList];
              resolve(
                new Response('{"truncated', {
                  status: 200,
                  headers: { 'Content-Type': 'application/json' },
                }),
              );
              return;
            }
            if (attempt === 3) {
              // Definite 400 validation error does not commit on the server.
              resolve(
                new Response(JSON.stringify({ error: 'invalid subscription id' }), {
                  status: 400,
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
    await waitFor(() => expect(result.current.subscriptions).toHaveLength(3));

    // Act by queueing disable A then disable B, failing the first shared quota settings reconciliation read,
    // and asserting B does NOT send a stale replacement until shared quota settings confirm [A].
    failNextSettingsRead = true;
    act(() => {
      result.current.setSubscriptionEnabled('antigravity:default', false);
      result.current.setSubscriptionEnabled('codex:default', false);
    });
    await waitFor(() => expect(patchPayloads).toHaveLength(1));
    expect(patchPayloads[0]).toEqual(['antigravity:default']);

    await act(async () => {
      patchHandlers[0]?.();
    });
    await waitFor(() => expect(settingsReconcileGets).toBe(1));
    await waitFor(() => expect(result.current.saveError).toContain('database locked'));
    expect(patchPayloads).toHaveLength(1);

    // Act by holding the next shared quota settings reconciliation while opening detail, confirming open detail stays intact.
    holdSettingsRead = true;
    act(() => {
      result.current.setSubscriptionEnabled('codex:default', false);
    });
    await waitFor(() => expect(releaseSettingsRead).not.toBeNull());
    act(() => {
      result.current.setPopoverOpen(true);
    });
    await waitFor(() => expect(result.current.updatedAt).toBe('2026-12-30T12:00:00Z'));
    expect(result.current.subscriptions[0]?.groups).toHaveLength(1);

    await act(async () => {
      releaseSettingsRead?.();
    });

    // Assert B reconciles [A] via shared quota settings before sending [A, B] without clobbering open detail groups.
    await waitFor(() => expect(patchPayloads).toHaveLength(2));
    expect(settingsReconcileGets).toBe(2);
    expect(patchPayloads[1]).toEqual(['antigravity:default', 'codex:default']);
    expect(result.current.updatedAt).toBe('2026-12-30T12:00:00Z');
    expect(result.current.subscriptions[0]?.groups).toHaveLength(1);

    await act(async () => {
      patchHandlers[1]?.();
    });
    await waitFor(() => {
      expect(
        result.current.subscriptions.find((s) => s.id === 'antigravity:default')?.enabled,
      ).toBe(false);
      expect(result.current.subscriptions.find((s) => s.id === 'codex:default')?.enabled).toBe(
        false,
      );
    });

    // Act by queueing re-enable A (definite 400) followed by re-enable B; assert B skips shared quota settings reconciliation and sends [A].
    const reconcilesBeforeClientReject = settingsReconcileGets;
    act(() => {
      result.current.setSubscriptionEnabled('antigravity:default', true);
      result.current.setSubscriptionEnabled('codex:default', true);
    });
    await waitFor(() => expect(patchPayloads).toHaveLength(3));
    await act(async () => {
      patchHandlers[2]?.();
    });
    await waitFor(() => expect(patchPayloads).toHaveLength(4));
    expect(settingsReconcileGets).toBe(reconcilesBeforeClientReject);
    expect(patchPayloads[3]).toEqual(['antigravity:default']);
    await act(async () => {
      patchHandlers[3]?.();
    });
    await waitFor(() =>
      expect(result.current.subscriptions.find((s) => s.id === 'codex:default')?.enabled).toBe(
        true,
      ),
    );
  });

  // Surfaces terminal summary read failures and restores disabled subscriptions when retry succeeds.
  it('surfaces initial summary failure and recovers disabled subscriptions on retry', async () => {
    // Arrange initial summary 503 failure followed by a recovery response with all subscriptions disabled.
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    let summaryAttempt = 0;
    const allDisabled = makeQuotaResponse({
      disabled_subscriptions: ['antigravity:default', 'codex:default'],
      subscriptions: makeQuotaResponse().subscriptions.map((sub) => ({
        ...sub,
        enabled: false,
      })),
    });

    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url === '/api/v1/web/quota') {
        summaryAttempt += 1;
        if (summaryAttempt === 1) {
          return Promise.resolve(
            new Response(JSON.stringify({ error: 'quota service unavailable' }), {
              status: 503,
              headers: { 'Content-Type': 'application/json' },
            }),
          );
        }
        return Promise.resolve(Response.json(allDisabled));
      }
      throw new Error(`Unexpected GET ${url}`);
    });

    const { result } = renderHook(() => useQuota('live'), {
      wrapper: ({ children }) => (
        <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
      ),
    });

    // Assert an automatic summary failure exposes only its freshness state.
    await waitFor(() => expect(result.current.summaryUnavailable).toBe(true));
    expect(result.current.summaryError).toBeNull();
    expect(result.current.subscriptions).toEqual([]);
    expect(result.current.visibleSubscriptions).toEqual([]);

    // Act by invoking retrySummary; assert disabled subscriptions load and summaryError clears.
    act(() => result.current.retrySummary());
    await waitFor(() => expect(result.current.subscriptions).toHaveLength(2));
    expect(result.current.summaryError).toBeNull();
    expect(result.current.visibleSubscriptions).toEqual([]);
  });

  // Fences in-flight summary and detail reads predating confirmed preference writes while allowing later fresh cross-tab reads to reconcile.
  it('fences pre-write quota reads on confirmed preference PATCHes and reconciles subsequent cross-tab reads', async () => {
    // Arrange initial state with an absent disabled ID, a real fleet refresh coalescer, and controlled GET/PATCH delivery.
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    const coalescer = createFleetRefreshCoalescer(queryClient);
    let serverDisabled = ['codex:old-home'];
    let serverMode: 'remaining' | 'used' = 'remaining';
    let summaryCalls = 0;
    let detailCalls = 0;
    let resolveStaleSummary!: () => void;
    let staleSummarySignal: AbortSignal | undefined;
    let resolveTrailingSummary!: (res: Response) => void;
    let resolveStaleDetail!: () => void;
    let staleDetailSignal: AbortSignal | undefined;
    const patchedDisabled: string[][] = [];
    const patchedModes: string[] = [];

    const makeCurrentPayload = (
      disabled: string[],
      mode: 'remaining' | 'used',
      withGroups: boolean,
    ) =>
      makeQuotaResponse({
        display_mode: mode,
        disabled_subscriptions: [...disabled],
        subscriptions: makeQuotaResponse().subscriptions.map((sub) => ({
          ...sub,
          enabled: !disabled.includes(sub.id),
          ...(withGroups ? { groups: [{ name: 'Default', windows: sub.summary_windows }] } : {}),
        })),
      });

    vi.spyOn(globalThis, 'fetch').mockImplementation((input, init) => {
      const url = String(input);
      if (url === '/api/v1/web/quota') {
        summaryCalls += 1;
        if (summaryCalls === 1) {
          return Promise.resolve(
            Response.json(makeCurrentPayload(serverDisabled, serverMode, false)),
          );
        }
        if (summaryCalls === 2) {
          // Capture pre-write summary payload before the PATCH commits.
          const preWritePayload = makeCurrentPayload(serverDisabled, serverMode, false);
          staleSummarySignal = init?.signal ?? undefined;
          return new Promise<Response>((resolve) => {
            resolveStaleSummary = () => resolve(Response.json(preWritePayload));
          });
        }
        if (summaryCalls === 3) {
          return new Promise<Response>((resolve) => {
            resolveTrailingSummary = resolve;
          });
        }
        return Promise.resolve(
          Response.json(makeCurrentPayload(serverDisabled, serverMode, false)),
        );
      }
      if (url === '/api/v1/web/quota?detail=true') {
        detailCalls += 1;
        if (detailCalls === 1) {
          const preModeDetail = makeCurrentPayload(serverDisabled, serverMode, true);
          staleDetailSignal = init?.signal ?? undefined;
          return new Promise<Response>((resolve) => {
            resolveStaleDetail = () => resolve(Response.json(preModeDetail));
          });
        }
        return Promise.resolve(Response.json(makeCurrentPayload(serverDisabled, serverMode, true)));
      }
      if (url === '/api/v1/web/settings/quota' && init?.method === 'PATCH') {
        const body = JSON.parse(String(init.body)) as {
          values: {
            disabled_subscriptions?: { kind: string; string_list_value: string[] };
            display_mode?: { kind: string; string_value: 'remaining' | 'used' };
          };
        };
        if (body.values.disabled_subscriptions) {
          serverDisabled = [...body.values.disabled_subscriptions.string_list_value];
          patchedDisabled.push([...serverDisabled]);
        }
        if (body.values.display_mode) {
          serverMode = body.values.display_mode.string_value;
          patchedModes.push(serverMode);
        }
        return Promise.resolve(
          Response.json(makeSettingsPatchResponse(serverMode, serverDisabled)),
        );
      }
      throw new Error(`Unexpected ${init?.method ?? 'GET'} ${url}`);
    });

    try {
      const { result } = renderHook(() => useQuota('live'), {
        wrapper: ({ children }) => (
          <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
        ),
      });
      await waitFor(() => expect(result.current.subscriptions).toHaveLength(2));

      // Act by starting an SSE-triggered summary read against the initial list, then disabling Antigravity.
      act(() => {
        coalescer.requestFamily('quota');
      });
      await waitFor(() => expect(summaryCalls).toBe(2));

      act(() => {
        result.current.setSubscriptionEnabled('antigravity:default', false);
      });
      await waitFor(() => expect(patchedDisabled).toHaveLength(1));
      expect(patchedDisabled[0]).toEqual(['codex:old-home', 'antigravity:default']);

      // Act by releasing the pre-write summary read after the PATCH confirms, then disabling Codex before trailing reconciliation returns.
      await act(async () => {
        resolveStaleSummary();
      });
      // Assert the stale read was aborted and Antigravity remains disabled.
      expect(staleSummarySignal?.aborted).toBe(true);
      expect(
        result.current.subscriptions.find((s) => s.id === 'antigravity:default')?.enabled,
      ).toBe(false);

      act(() => {
        result.current.setSubscriptionEnabled('codex:default', false);
      });
      await waitFor(() => expect(patchedDisabled).toHaveLength(2));
      // Assert the second PATCH composes on top of the confirmed list with both subscriptions and the absent ID.
      expect(patchedDisabled[1]).toEqual([
        'codex:old-home',
        'antigravity:default',
        'codex:default',
      ]);

      // Act by releasing any pending trailing summary, re-enabling Antigravity so the popover can open,
      // then starting a slow detail read while switching display mode to used.
      await act(async () => {
        resolveTrailingSummary?.(
          Response.json(makeCurrentPayload(serverDisabled, serverMode, false)),
        );
      });
      act(() => {
        result.current.setSubscriptionEnabled('antigravity:default', true);
      });
      await waitFor(() => expect(patchedDisabled).toHaveLength(3));
      await waitFor(() =>
        expect(
          result.current.subscriptions.find((s) => s.id === 'antigravity:default')?.enabled,
        ).toBe(true),
      );

      act(() => {
        result.current.setPopoverOpen(true);
      });
      await waitFor(() => expect(detailCalls).toBe(1));

      act(() => {
        result.current.setDisplayMode('used');
      });
      await waitFor(() => expect(patchedModes).toEqual(['used']));

      await act(async () => {
        resolveStaleDetail();
      });
      // Assert the stale detail read was aborted and neither display mode nor confirmed disables reverted.
      expect(staleDetailSignal?.aborted).toBe(true);
      expect(result.current.displayMode).toBe('used');
      expect(result.current.subscriptions.find((s) => s.id === 'codex:default')?.enabled).toBe(
        false,
      );

      // Act by simulating a later cross-tab preference edit delivered via a fresh post-write read.
      act(() => {
        result.current.setPopoverOpen(false);
      });
      serverMode = 'remaining';
      serverDisabled = ['codex:old-home', 'antigravity:default'];
      act(() => {
        coalescer.requestFamily('quota');
      });

      // Assert the fresh post-write read reconciles display mode, switch state, and next toggle base.
      await waitFor(() => {
        expect(result.current.displayMode).toBe('remaining');
        expect(
          result.current.subscriptions.find((s) => s.id === 'antigravity:default')?.enabled,
        ).toBe(false);
        expect(result.current.subscriptions.find((s) => s.id === 'codex:default')?.enabled).toBe(
          true,
        );
      });

      act(() => {
        result.current.setSubscriptionEnabled('codex:default', false);
      });
      await waitFor(() => expect(patchedDisabled).toHaveLength(4));
      expect(patchedDisabled[3]).toEqual([
        'codex:old-home',
        'antigravity:default',
        'codex:default',
      ]);
    } finally {
      coalescer.dispose();
    }
  });

  // Prefers a newly accepted summary over a previously cached detail snapshot on reopen even within the same millisecond.
  it('prefers newer summary over stale cached detail on reopen with equal timestamps', async () => {
    // Arrange fixed Date.now so detail and subsequent summary share identical dataUpdatedAt timestamps.
    vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2026-12-30T10:00:00Z'));
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    const initialSummary = makeQuotaResponse({ display_mode: 'remaining' });
    const firstDetail = makeQuotaResponse({
      display_mode: 'remaining',
      updated_at: '2026-12-30T10:00:00Z',
      subscriptions: initialSummary.subscriptions.map((sub) => ({
        ...sub,
        groups: [{ name: 'Default', windows: sub.summary_windows }],
      })),
    });
    const newerSummary = makeQuotaResponse({
      display_mode: 'used',
      updated_at: '2026-12-30T10:00:00Z',
    });
    let summaryCalls = 0;
    let detailCalls = 0;
    let resolveSecondDetail!: (res: Response) => void;

    vi.spyOn(globalThis, 'fetch').mockImplementation((input) => {
      const url = String(input);
      if (url === '/api/v1/web/quota') {
        summaryCalls += 1;
        return Promise.resolve(Response.json(summaryCalls === 1 ? initialSummary : newerSummary));
      }
      if (url === '/api/v1/web/quota?detail=true') {
        detailCalls += 1;
        if (detailCalls === 1) return Promise.resolve(Response.json(firstDetail));
        return new Promise<Response>((resolve) => {
          resolveSecondDetail = resolve;
        });
      }
      throw new Error(`Unexpected GET ${url}`);
    });

    const { result } = renderHook(() => useQuota('live'), {
      wrapper: ({ children }) => (
        <TestQueryWrapper queryClient={queryClient}>{children}</TestQueryWrapper>
      ),
    });

    // Act by loading summary, opening popover to cache detail, closing, refreshing summary at the same ms, and reopening.
    await waitFor(() => expect(result.current.visibleSubscriptions).toHaveLength(2));

    act(() => result.current.setPopoverOpen(true));
    await waitFor(() => expect(result.current.subscriptions[0]?.groups).toHaveLength(1));

    act(() => result.current.setPopoverOpen(false));
    await act(async () => {
      await queryClient.invalidateQueries({ queryKey: ['quota'] }, { cancelRefetch: false });
    });
    await waitFor(() => expect(result.current.displayMode).toBe('used'));

    act(() => result.current.setPopoverOpen(true));
    await waitFor(() => expect(detailCalls).toBe(2));

    // Assert the newer summary stays active while the second detail fetch is still pending.
    expect(result.current.displayMode).toBe('used');

    // Act by completing the second detail fetch; assert updated detail stays consistent.
    await act(async () => {
      resolveSecondDetail(
        Response.json({
          ...firstDetail,
          display_mode: 'used',
        }),
      );
    });
    await waitFor(() => expect(result.current.subscriptions[0]?.groups).toHaveLength(1));
    expect(result.current.displayMode).toBe('used');
  });
});
