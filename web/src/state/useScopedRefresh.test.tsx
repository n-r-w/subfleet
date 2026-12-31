import { act, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { useScopedRefresh } from './useScopedRefresh';

describe('useScopedRefresh', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  // Verifies the 25s timeout aborts the request, surfaces the timeout error, and hides the spinner immediately.
  it('aborts after 25s with the timeout message and hides the delayed spinner immediately on error', async () => {
    // Arrange a pending refresh request using fake timers.
    vi.useFakeTimers();
    let aborted = false;
    const request = vi.fn(
      (signal: AbortSignal) =>
        new Promise<string>((_resolve, reject) => {
          signal.addEventListener('abort', () => {
            aborted = true;
            reject(new DOMException('Aborted', 'AbortError'));
          });
        }),
    );
    const onSuccess = vi.fn();
    const { result } = renderHook(() =>
      useScopedRefresh({
        scopeKey: 'scope-a',
        enabled: true,
        timeoutMessage: 'Model refresh timed out after 25s',
        request,
        onSuccess,
      }),
    );

    // Act by starting the refresh, advancing past the 150ms show delay, and then hitting the 25s timeout.
    act(() => {
      result.current.refresh();
    });
    expect(result.current.refreshing).toBe(true);
    expect(result.current.showSpinner).toBe(false);

    act(() => {
      vi.advanceTimersByTime(150);
    });
    expect(result.current.showSpinner).toBe(true);

    await act(async () => {
      vi.advanceTimersByTime(24_850);
      await Promise.resolve();
    });

    // Assert timeout aborted the request, reported the error, skipped onSuccess, and hid the spinner immediately.
    expect(aborted).toBe(true);
    expect(onSuccess).not.toHaveBeenCalled();
    expect(result.current.refreshing).toBe(false);
    expect(result.current.error).toBe('Model refresh timed out after 25s');
    expect(result.current.showSpinner).toBe(false);
  });

  // Verifies switching scopes aborts in-flight work, clears prior errors on return, and ignores stale settlements.
  it('aborts on scope change, drops stale completions, and clears prior errors when switching back', async () => {
    // Arrange a deferred request whose first call can settle after a scope switch.
    let resolveFirst!: (value: string) => void;
    let firstAborted = false;
    const request = vi.fn(
      (signal: AbortSignal) =>
        new Promise<string>((resolve) => {
          signal.addEventListener('abort', () => {
            firstAborted = true;
          });
          resolveFirst = resolve;
        }),
    );
    const onSuccess = vi.fn();
    const { result, rerender } = renderHook(
      ({ scopeKey, fail }: { scopeKey: string; fail?: boolean }) =>
        useScopedRefresh({
          scopeKey,
          enabled: true,
          request: fail ? () => Promise.reject(new Error('Provider error')) : request,
          onSuccess,
        }),
      { initialProps: { scopeKey: 'scope-a', fail: false } },
    );

    // Act by starting a refresh on scope-a, switching to scope-b, and resolving the aborted request.
    act(() => {
      result.current.refresh();
    });
    expect(result.current.refreshing).toBe(true);
    rerender({ scopeKey: 'scope-b', fail: false });
    await act(async () => {
      resolveFirst('stale');
      await Promise.resolve();
    });

    // Assert the first request was aborted and its late settlement did not call onSuccess.
    expect(firstAborted).toBe(true);
    expect(onSuccess).not.toHaveBeenCalled();

    // Act by recording an error on scope-b, switching to scope-a, and returning to scope-b.
    rerender({ scopeKey: 'scope-b', fail: true });
    await act(async () => {
      result.current.refresh();
      await Promise.resolve();
    });
    expect(result.current.error).toBe('Provider error');

    rerender({ scopeKey: 'scope-a', fail: true });
    expect(result.current.error).toBeUndefined();
    rerender({ scopeKey: 'scope-b', fail: true });

    // Assert the error was cleared when leaving scope-b rather than reappearing on return.
    expect(result.current.error).toBeUndefined();
  });

  // Verifies clearError dismisses an error without interrupting an active refresh and ignores async onSuccess after unmount.
  it('clears inline errors cleanly and guards async onSuccess against unmount', async () => {
    // Arrange a failing first refresh and a pending async onSuccess on the second refresh.
    let attempt = 0;
    let resolveSuccess!: () => void;
    const onSuccess = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          resolveSuccess = resolve;
        }),
    );
    const { result, unmount } = renderHook(() =>
      useScopedRefresh({
        scopeKey: 'chat-1',
        enabled: true,
        request: async () => {
          attempt++;
          if (attempt === 1) throw new Error('Upstream failed');
          return 'ok';
        },
        onSuccess,
      }),
    );

    // Act by triggering the failing refresh, clearing the error, then starting a second refresh and unmounting mid-onSuccess.
    await act(async () => {
      result.current.refresh();
      await Promise.resolve();
    });
    expect(result.current.error).toBe('Upstream failed');

    act(() => {
      result.current.clearError();
    });
    expect(result.current.error).toBeUndefined();

    await act(async () => {
      result.current.refresh();
      await Promise.resolve();
    });
    expect(onSuccess).toHaveBeenCalledWith('ok');
    expect(result.current.refreshing).toBe(true);

    unmount();
    await act(async () => {
      resolveSuccess();
      await Promise.resolve();
    });

    // Assert no error occurred during late async settlement after unmount.
    expect(onSuccess).toHaveBeenCalledTimes(1);
  });
});
