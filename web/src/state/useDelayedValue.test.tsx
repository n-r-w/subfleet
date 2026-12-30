import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useDelayedValue } from './useDelayedValue';

describe('useDelayedValue', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-01-01T00:00:00.000Z'));
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('never shows a transient value that clears before showDelayMs', () => {
    // Arrange a hook mounted with no active value.
    const { result, rerender } = renderHook(
      ({ value }: { value?: string }) => useDelayedValue(value),
      { initialProps: { value: undefined as string | undefined } },
    );

    // Act: activate a value and clear it before the 200ms show delay elapses.
    rerender({ value: 'Saving…' });
    act(() => {
      vi.advanceTimersByTime(150);
    });
    expect(result.current).toBeUndefined();
    rerender({ value: undefined });
    act(() => {
      vi.advanceTimersByTime(1000);
    });

    // Assert the value never flashed onto the screen.
    expect(result.current).toBeUndefined();
  });

  it('shows after showDelayMs and holds visible until minVisibleMs has elapsed', () => {
    // Arrange a hook mounted idle.
    const { result, rerender } = renderHook(
      ({ value }: { value?: string }) => useDelayedValue(value),
      { initialProps: { value: undefined as string | undefined } },
    );

    // Act: activate a value and wait for the 200ms reveal threshold.
    rerender({ value: 'Preparing…' });
    act(() => {
      vi.advanceTimersByTime(199);
    });
    expect(result.current).toBeUndefined();
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(result.current).toBe('Preparing…');

    // Act: clear at 250ms and advance just before and then to 600ms (200 + 400).
    act(() => {
      vi.advanceTimersByTime(50);
    });
    rerender({ value: undefined });
    act(() => {
      vi.advanceTimersByTime(349);
    });
    expect(result.current).toBe('Preparing…');
    act(() => {
      vi.advanceTimersByTime(1);
    });

    // Assert it hides only after the minimum visible duration completes.
    expect(result.current).toBeUndefined();
  });

  it('updates text immediately while already visible and still respects minVisibleMs', () => {
    // Arrange a value that becomes visible after 200ms.
    const { result, rerender } = renderHook(
      ({ value }: { value?: string }) => useDelayedValue(value),
      { initialProps: { value: undefined as string | undefined } },
    );
    rerender({ value: 'Preparing…' });
    act(() => {
      vi.advanceTimersByTime(200);
    });
    expect(result.current).toBe('Preparing…');

    // Act: replace the label while visible, then clear it at 250ms.
    rerender({ value: 'Sending…' });
    expect(result.current).toBe('Sending…');
    act(() => {
      vi.advanceTimersByTime(50);
    });
    rerender({ value: undefined });

    // Assert the updated label remains visible until the original 400ms minimum completes.
    act(() => {
      vi.advanceTimersByTime(349);
    });
    expect(result.current).toBe('Sending…');
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(result.current).toBeUndefined();
  });

  it('resets immediately when resetKey changes without leaking previous state', () => {
    // Arrange a visible value on chat-1.
    const { result, rerender } = renderHook(
      ({ value, key }: { value?: string; key: string }) =>
        useDelayedValue(value, { resetKey: key }),
      { initialProps: { value: 'Working…' as string | undefined, key: 'chat-1' } },
    );
    expect(result.current).toBe('Working…');

    // Act: switch to idle chat-2.
    rerender({ value: undefined, key: 'chat-2' });

    // Assert the previous chat banner clears immediately.
    expect(result.current).toBeUndefined();
  });

  it('supports immediateShow and immediateHide bypass flags', () => {
    // Arrange a hook with immediateShow disabled initially.
    const { result, rerender } = renderHook(
      ({
        value,
        immediateShow,
        immediateHide,
      }: {
        value?: string;
        immediateShow?: boolean;
        immediateHide?: boolean;
      }) => useDelayedValue(value, { immediateShow, immediateHide }),
      {
        initialProps: {
          value: undefined as string | undefined,
          immediateShow: false,
          immediateHide: false,
        },
      },
    );

    // Act: reveal immediately via immediateShow, then clear immediately via immediateHide.
    rerender({ value: 'Offline error', immediateShow: true, immediateHide: false });
    expect(result.current).toBe('Offline error');
    rerender({ value: undefined, immediateShow: false, immediateHide: true });

    // Assert both transitions take effect without waiting for timers.
    expect(result.current).toBeUndefined();
  });

  // A fresh detail mount and a new detail identity both wait for the reveal delay.
  it('delays initial and reset indicators without delaying a settled detail', () => {
    // Arrange a pending detail on first mount.
    const { result, rerender } = renderHook(
      ({ key, pending }) =>
        useDelayedValue(pending ? true : undefined, {
          resetKey: key,
          delayInitial: true,
          showDelayMs: 150,
          minVisibleMs: 300,
          immediateHide: !pending,
        }),
      { initialProps: { key: 'one', pending: true } },
    );

    // Act by settling before the show threshold; assert no delayed indicator appears.
    expect(result.current).toBeUndefined();
    act(() => vi.advanceTimersByTime(149));
    rerender({ key: 'one', pending: false });
    act(() => vi.advanceTimersByTime(300));
    expect(result.current).toBeUndefined();

    // Act by waiting for a slow read to reach its threshold.
    rerender({ key: 'two', pending: true });
    act(() => vi.advanceTimersByTime(149));
    expect(result.current).toBeUndefined();
    act(() => vi.advanceTimersByTime(1));
    expect(result.current).toBe(true);

    // Assert a reset does not inherit the indicator and settlement hides immediately.
    rerender({ key: 'three', pending: true });
    expect(result.current).toBeUndefined();
    act(() => vi.advanceTimersByTime(150));
    expect(result.current).toBe(true);
    rerender({ key: 'three', pending: false });
    expect(result.current).toBeUndefined();
  });

  it('displays immediately when mounted with an already-defined value', () => {
    // Arrange & Act: mount directly with an active status label.
    const { result } = renderHook(() => useDelayedValue('Preparing antigravity…'));

    // Assert the label is visible right away.
    expect(result.current).toBe('Preparing antigravity…');
  });
});
