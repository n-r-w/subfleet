import { act, renderHook } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { useLiveTick } from './useLiveNow';

// Active leaves share one interval and catch up when the workspace is shown again.
it('shares one visibility-aware timer across leaves', () => {
  // Arrange two active leaves in the visible workspace.
  vi.useFakeTimers();
  vi.setSystemTime(0);
  const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
  const first = renderHook(() => useLiveTick(true));
  const second = renderHook(() => useLiveTick(true));
  try {
    // Assert a single timer drives both leaves.
    expect(vi.getTimerCount()).toBe(1);
    act(() => vi.advanceTimersByTime(1000));
    expect(first.result.current).toBe(1000);
    expect(second.result.current).toBe(1000);

    // Act and assert hiding stops the timer and showing publishes the fresh sample.
    visibility.mockReturnValue('hidden');
    act(() => document.dispatchEvent(new Event('visibilitychange')));
    expect(vi.getTimerCount()).toBe(0);
    act(() => vi.advanceTimersByTime(2500));
    expect(first.result.current).toBe(1000);
    visibility.mockReturnValue('visible');
    act(() => document.dispatchEvent(new Event('visibilitychange')));
    expect(second.result.current).toBe(3500);

    // Act and assert the timer stays until the last leaf leaves.
    first.unmount();
    expect(vi.getTimerCount()).toBe(1);
    second.unmount();
    expect(vi.getTimerCount()).toBe(0);
  } finally {
    first.unmount();
    second.unmount();
    visibility.mockRestore();
    vi.useRealTimers();
  }
});

// A clock remains stopped when idle, takes a fresh sample on activation, and stops again on deactivation.
it('refreshes immediately on activation and only ticks while active', () => {
  // Arrange a stopped clock.
  vi.useFakeTimers();
  try {
    vi.setSystemTime(0);
    const { result, rerender, unmount } = renderHook(useLiveTick, { initialProps: false });
    // Act and assert idle time has no interval.
    act(() => vi.advanceTimersByTime(5000));
    expect(result.current).toBeUndefined();
    expect(vi.getTimerCount()).toBe(0);
    // Act and assert activation immediately uses the current wall clock.
    rerender(true);
    expect(result.current).toBe(5000);
    act(() => vi.advanceTimersByTime(1000));
    expect(result.current).toBe(6000);
    // Act and assert deactivation cancels the interval.
    rerender(false);
    act(() => vi.advanceTimersByTime(1000));
    expect(result.current).toBeUndefined();
    expect(vi.getTimerCount()).toBe(0);
    unmount();
  } finally {
    vi.useRealTimers();
  }
});
