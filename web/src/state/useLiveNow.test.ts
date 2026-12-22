import { act, renderHook } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { useLiveNow } from './useLiveNow';

// A clock remains stopped when idle, takes a fresh sample on activation, and stops again on deactivation.
it('refreshes immediately on activation and only ticks while active', () => {
  // Arrange a stopped clock.
  vi.useFakeTimers();
  try {
    vi.setSystemTime(0);
    const { result, rerender, unmount } = renderHook(useLiveNow, { initialProps: false });
    // Act and assert idle time has no interval.
    act(() => vi.advanceTimersByTime(5000));
    expect(result.current).toBe(0);
    expect(vi.getTimerCount()).toBe(0);
    // Act and assert activation immediately uses the current wall clock.
    rerender(true);
    expect(result.current).toBe(5000);
    act(() => vi.advanceTimersByTime(1000));
    expect(result.current).toBe(6000);
    // Act and assert deactivation cancels the interval.
    rerender(false);
    act(() => vi.advanceTimersByTime(1000));
    expect(result.current).toBe(6000);
    expect(vi.getTimerCount()).toBe(0);
    unmount();
  } finally {
    vi.useRealTimers();
  }
});
