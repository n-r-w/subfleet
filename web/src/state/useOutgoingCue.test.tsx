import { act, renderHook, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type { TaskSnapshot } from '../api/types';
import { managed } from '../test/workbench';
import { appendActivity, type TaskState, taskState } from './taskHistory';
import { useOutgoingCue } from './useOutgoingCue';

afterEach(() => localStorage.clear());

// A delivery failure can reach the open chat before its message is loaded into history.
it('keeps a dismissed ordinary failure hidden after reopening and loading the message', () => {
  // Arrange an attempt-level exception outside the loaded history window.
  const exception = { status: 'uncertain', diagnostic: 'Connection lost' } as const;
  const state = appendActivity(taskState(managed as TaskSnapshot), {
    cursor: 15,
    created_at: '2026-01-01T10:00:00Z',
    kind: 'outgoing_change',
    outgoing_change: { origin: 'ordinary', attempt_id: 1, target_cursor: 9, exception },
  });
  const view = renderHook(() => useOutgoingCue(managed.task.id, state, []));
  expect(view.result.current.target?.placement).toBe(9);

  // Act by dismissing, reopening before history is ready and loading the posted row.
  act(() => view.result.current.dismiss());
  view.unmount();
  const posted = taskState({
    ...(managed as TaskSnapshot),
    cursor: 20,
    timeline: [
      {
        cursor: 9,
        created_at: '2026-01-01T10:00:00Z',
        kind: 'ordinary_posted',
        outgoing: {
          origin: 'ordinary',
          attempt_id: 1,
          operation_id: 'send',
          item_id: 'input',
          text: 'Original',
          images: [],
          file_links: [],
          exception,
        },
      },
    ],
  });
  const reopened = renderHook(
    ({ snapshot }: { snapshot?: TaskState }) => useOutgoingCue(posted.task.id, snapshot, []),
    {
      initialProps: { snapshot: undefined as TaskState | undefined },
    },
  );
  reopened.rerender({ snapshot: posted });

  // Assert only this chat's failure stays dismissed, not the same attempt number elsewhere.
  expect(reopened.result.current.target).toBeUndefined();
  const other = { ...posted, task: { ...posted.task, id: 'another-chat' } };
  expect(
    renderHook(() => useOutgoingCue(other.task.id, other, [])).result.current.target?.placement,
  ).toBe(9);
});

// Dismissing a cue leaves reading position untouched and does not acknowledge a different exception.
it('dismisses the current cue without navigating and shows the next exception', () => {
  // Arrange two exception facts, with the second only arriving later.
  const row = {
    cursor: 15,
    created_at: '2026-01-01T10:00:00Z',
    kind: 'outgoing_change',
    outgoing_change: {
      origin: 'steer',
      attempt_id: 1,
      operation_id: 'first',
      exception: { status: 'not_delivered', diagnostic: 'Target ended' },
    },
  } as const;
  const first = appendActivity(taskState(managed as TaskSnapshot), row);
  const jump = vi.fn(async () => {});
  const view = renderHook(({ state }) => useOutgoingCue(managed.task.id, state, [], jump), {
    initialProps: { state: first },
  });
  expect(view.result.current.target?.operation).toBe('first');
  // Act by dismissing the cue, then observing another failed correction.
  act(() => view.result.current.dismiss());
  expect(view.result.current.target).toBeUndefined();
  view.rerender({
    state: appendActivity(first, {
      ...row,
      cursor: 16,
      outgoing_change: { ...row.outgoing_change, operation_id: 'second' },
    }),
  });
  // Assert dismissal neither navigates nor hides the next correction's cue.
  expect(view.result.current.target?.operation).toBe('second');
  expect(jump).not.toHaveBeenCalled();
  view.unmount();
  expect(
    renderHook(() => useOutgoingCue(managed.task.id, first, [], jump)).result.current.target,
  ).toBeUndefined();
});

// A skipped stream cut can hide a correction's placement until the operator explicitly locates it.
it('resolves a correction whose transfer wins between lookup and paging', async () => {
  // Arrange an off-screen correction exception and a durable read that races its placement.
  const row = {
    cursor: 15,
    created_at: '2026-01-01T10:00:00Z',
    kind: 'outgoing_change',
    outgoing_change: {
      origin: 'steer',
      attempt_id: 1,
      operation_id: 'correction',
      target_cursor: 10,
      exception: { status: 'not_delivered', diagnostic: 'Target ended' },
    },
  } as const;
  const state = appendActivity(taskState(managed as TaskSnapshot), row);
  const jump = vi.fn(async (_cursor: number, signal: AbortSignal) => signal.throwIfAborted());
  const calls: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      calls.push(url);
      return Response.json(
        url.includes('/steering?')
          ? { steering_revision: 20, steering_total: 0, items: [], has_more: false }
          : {
              disposition: 'failed',
              admission_cursor: 10,
              placement_cursor: calls.length > 1 ? 300 : undefined,
            },
      );
    }),
  );
  try {
    const { result } = renderHook(() => useOutgoingCue(managed.task.id, state, [], jump));
    // Assert a cue alone does not read or navigate.
    expect(result.current.target?.operation).toBe('correction');
    expect(calls).toEqual([]);
    expect(jump).not.toHaveBeenCalled();
    // Act by clicking the cue as the correction moves between the two locations.
    await act(async () => {
      await result.current.locate();
    });
    // Assert only operation/Steering reads occur before the exact landing.
    expect(calls).toEqual([
      '/api/v1/web/operations/correction',
      expect.stringContaining('/steering?after_cursor=9&limit=50'),
      '/api/v1/web/operations/correction',
    ]);
    expect(jump).toHaveBeenCalledWith(300, expect.any(AbortSignal));
    // Act on actual visibility and assert the cue disappears without another jump.
    act(() => result.current.seen('steer:correction'));
    expect(result.current.target).toBeUndefined();
    expect(jump).toHaveBeenCalledTimes(1);
  } finally {
    vi.unstubAllGlobals();
  }
});

// A transient receipt lookup failure across a skipped cut must retry on a later cut rather than dropping the cue.
it('retries transient skipped-cut lookup failures and stops on task departure', async () => {
  // Arrange a pending correction and a fetch stub that fails transiently once before returning a refusal.
  const item = {
    operation_id: 'correction',
    attempt_id: 2,
    admission_cursor: 20,
    edit_revision: 0,
    text: 'Check logs',
    images: [],
    sending: false,
    can_edit: true,
    can_withdraw: true,
  };
  let calls = 0;
  const fetch = vi.fn(() => {
    calls++;
    if (calls === 1) return Promise.reject(new TypeError('network down'));
    return Promise.resolve(
      Response.json({
        task_id: 'orch-1',
        operation_id: 'correction',
        kind: 'steer',
        epoch: 1,
        attempt_id: 2,
        admission_cursor: 20,
        placement_cursor: 300,
        disposition: 'failed',
      }),
    );
  });
  vi.stubGlobal('fetch', fetch);
  try {
    const initial = taskState({ ...(managed as TaskSnapshot), cursor: 20, timeline: [] });
    const { result, rerender, unmount } = renderHook(
      ({ state, steering }: { state: TaskState; steering: (typeof item)[] }) =>
        useOutgoingCue(state.task.id, state, steering, vi.fn()),
      { initialProps: { state: initial, steering: [item] } },
    );

    // Act with a first skipped cut whose receipt lookup fails transiently.
    rerender({ state: { ...initial, skippedCut: new Set<string>() }, steering: [] });
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(1));
    expect(result.current.target).toBeUndefined();

    // Act with a second skipped cut after connectivity recovers and assert the cue appears.
    rerender({ state: { ...initial, skippedCut: new Set<string>() }, steering: [] });
    await waitFor(() => expect(result.current.target?.placement).toBe(300));
    expect(result.current.target?.status).toBe('not_delivered');
    expect(fetch).toHaveBeenCalledTimes(2);

    // Assert unmounting cancels any further recovery work.
    unmount();
    expect(fetch).toHaveBeenCalledTimes(2);
  } finally {
    vi.unstubAllGlobals();
  }
});
