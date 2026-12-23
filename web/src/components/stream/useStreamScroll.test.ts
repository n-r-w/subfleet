import { act, fireEvent, renderHook, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { expect, it, vi } from 'vitest';
import { streamEdges, useStreamScroll } from './useStreamScroll';

// Floating controls are hidden at the live tail and only latest is shown at true top.
it('uses loaded edges and a twenty-pixel tolerance', () => {
  // Arrange a viewport with an overflowing stream.
  const screen = { clientHeight: 100, scrollHeight: 200 };
  // Act and assert each equivalent navigational position.
  expect(streamEdges({ ...screen, scrollTop: 80 }, true, false)).toMatchObject({
    showTop: false,
    showLatest: false,
  });
  expect(streamEdges({ ...screen, scrollTop: 20 }, false, true)).toMatchObject({
    showTop: false,
    showLatest: true,
  });
  expect(streamEdges({ ...screen, scrollTop: 50 }, false, false)).toMatchObject({
    showTop: true,
    showLatest: true,
  });
  expect(
    streamEdges({ clientHeight: 100, scrollHeight: 100, scrollTop: 0 }, true, false),
  ).toMatchObject({ showTop: false, showLatest: false });
  expect(
    streamEdges({ clientHeight: 100, scrollHeight: 100, scrollTop: 0 }, false, true),
  ).toMatchObject({ showTop: false, showLatest: true });
});

// Underfill stops after two automatic requests, and user gestures can continue it in either direction.
it.each(['older', 'newer'] as const)(
  'caps underfill and continues by wheel or key toward %s',
  async (direction) => {
    // Arrange an underfilled measured viewport at the corresponding loaded edge.
    const older = direction === 'older';
    const called = vi.fn();
    const home = vi.fn();
    const node = document.createElement('div');
    Object.defineProperties(node, { clientHeight: { value: 300 }, scrollHeight: { value: 120 } });
    const { result } = renderHook(() => {
      const [page, next] = useState(0);
      const load = () => {
        called();
        next((value) => value + 1);
      };
      return useStreamScroll(
        {
          before: older,
          after: !older,
          busy: false,
          older: older ? load : undefined,
          newer: older ? undefined : load,
          top: home,
        },
        page,
      );
    });

    // Act by measuring the page and letting the two continuations complete.
    act(() => result.current.scrollerRef(node));
    await waitFor(() => expect(called).toHaveBeenCalledTimes(2));
    await act(async () => {
      await new Promise(requestAnimationFrame);
    });
    expect(called).toHaveBeenCalledTimes(2);

    // Act and assert each deliberate edge gesture continues ordered paging.
    fireEvent.wheel(node, { deltaY: older ? -30 : 30 });
    expect(called).toHaveBeenCalledTimes(3);
    await act(async () => {
      await Promise.resolve();
    });
    const beforeKey = called.mock.calls.length;
    fireEvent.keyDown(node, { key: older ? 'PageUp' : 'PageDown' });
    expect(called).toHaveBeenCalledTimes(beforeKey + 1);
    if (older) {
      fireEvent.keyDown(node, { key: 'Home' });
      expect(home).toHaveBeenCalledOnce();
    }
  },
);
