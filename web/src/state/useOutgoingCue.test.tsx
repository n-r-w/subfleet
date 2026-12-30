import { act, renderHook } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { TaskSnapshot } from '../api/types';
import { managed } from '../test/workbench';
import { appendActivity, taskState } from './taskHistory';
import { useOutgoingCue } from './useOutgoingCue';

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
  const view = renderHook(({ state }) => useOutgoingCue(state, [], jump), {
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
    const { result } = renderHook(() => useOutgoingCue(state, [], jump));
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
