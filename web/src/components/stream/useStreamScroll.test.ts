import { act, fireEvent, renderHook, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { expect, it, vi } from 'vitest';
import { nextStreamFollow, streamEdges, useStreamScroll, useTailJump } from './useStreamScroll';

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

// A measuring virtualizer can have no sized items even when it has rows to render.
it.each([0, 1])('handles an unmeasured virtual viewport with %i logical rows', async (count) => {
  // Arrange identical viewport geometry for a deliberate empty list and an unmeasured list.
  const older = vi.fn();
  const items = Array.from({ length: count });
  const node = document.createElement('div');
  Object.defineProperties(node, { clientHeight: { value: 300 }, scrollHeight: { value: 300 } });
  const { result } = renderHook(() =>
    useStreamScroll({ before: true, after: false, busy: false, older }, items),
  );

  // Act by letting the initial viewport geometry settle without any sized rows.
  act(() => result.current.scrollerRef(node));
  await act(async () => {
    await new Promise(requestAnimationFrame);
  });

  // Assert only the deliberately empty window qualifies as underfilled at this point.
  expect(older).toHaveBeenCalledTimes(count === 0 ? 1 : 0);
  if (!count) return;

  // Act by committing the first measured item.
  const row = document.createElement('div');
  row.dataset.knownSize = '50';
  node.append(row);
  act(() => result.current.listChanged());

  // Assert the genuinely underfilled nonempty window can now backfill.
  await waitFor(() => expect(older).toHaveBeenCalledOnce());
});

// A scroll offset alone cannot authorize pagination; wheel and keyboard movement can.
it.each(['older', 'newer'] as const)(
  'paginates only intentional movement to the %s edge',
  async (direction) => {
    // Arrange an overflowing viewport positioned away from both edges.
    const older = direction === 'older';
    const load = vi.fn();
    const node = document.createElement('div');
    const end = older ? 0 : 300;
    node.scrollTop = 150;
    Object.defineProperties(node, { clientHeight: { value: 300 }, scrollHeight: { value: 600 } });
    const items = ['row'];
    const { result } = renderHook(() =>
      useStreamScroll({ before: older, after: !older, busy: false, [direction]: load }, items),
    );
    act(() => result.current.scrollerRef(node));

    // Act by simulating virtualizer positioning, with no preceding input.
    node.scrollTop = end;
    fireEvent.scroll(node);
    // Assert the geometry updates but no page is requested.
    expect(load).not.toHaveBeenCalled();

    // Act by moving to that same edge after a genuine navigation key.
    node.scrollTop = 150;
    fireEvent.scroll(node);
    fireEvent.keyDown(node, { key: older ? 'ArrowUp' : 'ArrowDown' });
    node.scrollTop = end;
    fireEvent.scroll(node);
    // Assert that moving to the edge intentionally continues paging.
    expect(load).toHaveBeenCalledOnce();
  },
);

// Wheel motion belongs to the inner payload until it reaches the matching edge.
it.each(['older', 'newer'] as const)(
  'pages %s only at the inner scroll boundary',
  async (direction) => {
    // Arrange an outer viewport at the corresponding loaded edge and a nested scrollable payload.
    const older = direction === 'older';
    const load = vi.fn();
    const viewport = document.createElement('div');
    const payload = document.createElement('pre');
    const content = document.createElement('span');
    viewport.append(payload);
    payload.append(content);
    payload.style.overflowY = 'auto';
    Object.defineProperties(viewport, {
      clientHeight: { value: 300 },
      scrollHeight: { value: 600 },
    });
    Object.defineProperties(payload, {
      clientHeight: { value: 100 },
      scrollHeight: { value: 400 },
    });
    viewport.scrollTop = older ? 0 : 300;
    payload.scrollTop = 150;
    const { result } = renderHook(() =>
      useStreamScroll({ before: older, after: !older, busy: false, [direction]: load }, ['row']),
    );
    act(() => result.current.scrollerRef(viewport));
    const deltaY = older ? -30 : 30;

    document.body.append(viewport);
    try {
      // Act inside the payload with room left; assert the outer stream stays on the current page.
      fireEvent.wheel(content, { deltaY });
      expect(load).not.toHaveBeenCalled();

      // Act at the matching boundary; assert the same gesture can now continue the outer stream.
      payload.scrollTop = older ? 0 : 300;
      await act(async () => {
        fireEvent.wheel(content, { deltaY });
      });
      expect(load).toHaveBeenCalledOnce();
    } finally {
      viewport.remove();
    }
  },
);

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
    const row = document.createElement('div');
    row.dataset.knownSize = '120';
    node.append(row);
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
        Array.from({ length: page + 1 }),
      );
    });

    // Act by measuring the page and letting the two continuations complete.
    act(() => result.current.scrollerRef(node));
    await waitFor(() => expect(called).toHaveBeenCalledTimes(2));
    await act(async () => {
      await new Promise(requestAnimationFrame);
    });
    expect(called).toHaveBeenCalledTimes(2);

    // Act by delivering a layout repositioning event at the capped edge.
    node.scrollTop = older ? 30 : 0;
    fireEvent.scroll(node);
    node.scrollTop = older ? 0 : 30;
    fireEvent.scroll(node);
    // Assert a reposition alone does not reopen the exhausted budget.
    expect(called).toHaveBeenCalledTimes(2);
    node.scrollTop = 0;
    fireEvent.scroll(node);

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

// Upward user input cancels follow immediately unless an inner scroller consumes it or there is nowhere to scroll up.
it('reports onUserScrollUp for wheel and upward navigation keys only when scrolling up is possible', () => {
  // Arrange an overflowing viewport with a nested scrollable payload.
  const onUserScrollUp = vi.fn();
  const viewport = document.createElement('div');
  const payload = document.createElement('pre');
  const content = document.createElement('span');
  viewport.append(payload);
  payload.append(content);
  payload.style.overflowY = 'auto';
  Object.defineProperties(viewport, {
    clientHeight: { value: 300 },
    scrollHeight: { value: 600 },
  });
  Object.defineProperties(payload, {
    clientHeight: { value: 100 },
    scrollHeight: { value: 400 },
  });
  viewport.scrollTop = 200;
  payload.scrollTop = 50;
  const { result, rerender } = renderHook(
    ({ before }: { before: boolean }) =>
      useStreamScroll({ before, after: false, busy: false, onUserScrollUp }, ['row']),
    { initialProps: { before: false } },
  );
  act(() => result.current.scrollerRef(viewport));
  document.body.append(viewport);
  try {
    // Act with wheel-up inside an inner scroller that still has room to scroll up.
    fireEvent.wheel(content, { deltaY: -40 });
    // Assert the outer stream does not cancel follow when the inner scroller consumes the gesture.
    expect(onUserScrollUp).not.toHaveBeenCalled();

    // Act with wheel-up at the inner top boundary while the outer viewport is scrolled down.
    payload.scrollTop = 0;
    fireEvent.wheel(content, { deltaY: -40 });
    // Assert onUserScrollUp fires once.
    expect(onUserScrollUp).toHaveBeenCalledTimes(1);

    // Act with upward navigation keys while scrolled down.
    fireEvent.keyDown(viewport, { key: 'ArrowUp' });
    fireEvent.keyDown(viewport, { key: 'PageUp' });
    fireEvent.keyDown(viewport, { key: 'Home' });
    fireEvent.keyDown(viewport, { key: ' ', shiftKey: true });
    // Assert each upward key notifies onUserScrollUp.
    expect(onUserScrollUp).toHaveBeenCalledTimes(5);

    // Act with wheel-up and upward key at top when no older page exists.
    onUserScrollUp.mockClear();
    viewport.scrollTop = 0;
    fireEvent.wheel(viewport, { deltaY: -40 });
    fireEvent.keyDown(viewport, { key: 'ArrowUp' });
    // Assert onUserScrollUp does not fire on a non-scrollable top edge.
    expect(onUserScrollUp).not.toHaveBeenCalled();

    // Act with wheel-up and upward key at top when an older page exists.
    rerender({ before: true });
    fireEvent.wheel(viewport, { deltaY: -40 });
    fireEvent.keyDown(viewport, { key: 'PageUp' });
    // Assert older-page availability still triggers onUserScrollUp.
    expect(onUserScrollUp).toHaveBeenCalledTimes(2);
  } finally {
    viewport.remove();
  }
});

// Pure scroll-follow state transitions distinguish upward travel, clamps, upward compensation, and genuine return.
it('computes tail-follow transitions without false pauses or false resumes', () => {
  // Assert detached windows always pause.
  expect(
    nextStreamFollow({
      following: true,
      hasAfter: true,
      top: 600,
      max: 600,
      prevTop: 600,
      prevMax: 600,
    }),
  ).toBe('pause');
  // Assert upward travel beyond the threshold pauses, including during a smaller simultaneous shrink.
  expect(
    nextStreamFollow({
      following: true,
      hasAfter: false,
      top: 550,
      max: 600,
      prevTop: 600,
      prevMax: 600,
    }),
  ).toBe('pause');
  expect(
    nextStreamFollow({
      following: true,
      hasAfter: false,
      top: 450,
      max: 500,
      prevTop: 600,
      prevMax: 600,
    }),
  ).toBe('pause');
  // Assert pure bottom shrink clamps keep following.
  expect(
    nextStreamFollow({
      following: true,
      hasAfter: false,
      top: 500,
      max: 500,
      prevTop: 600,
      prevMax: 600,
    }),
  ).toBe('keep');
  // Assert upward size compensation keeping bottom constant at 10px does not falsely resume.
  expect(
    nextStreamFollow({
      following: false,
      hasAfter: false,
      top: 690,
      max: 700,
      prevTop: 590,
      prevMax: 600,
    }),
  ).toBe('keep');
  // Assert genuine downward return toward the bottom within 20px resumes follow.
  expect(
    nextStreamFollow({
      following: false,
      hasAfter: false,
      top: 595,
      max: 600,
      prevTop: 590,
      prevMax: 600,
    }),
  ).toBe('resume');
});

// Scrollbar dragging upward (including 1px steps) reports onUserScrollUp, while pure shrink clamps do not.
it('reports onUserScrollUp on upward scrollbar drags but ignores pure shrink clamps', () => {
  // Arrange an overflowing viewport at the bottom with a mutable scrollHeight.
  const onUserScrollUp = vi.fn();
  const viewport = document.createElement('div');
  let scrollHeight = 900;
  Object.defineProperties(viewport, {
    clientHeight: { value: 300 },
    scrollHeight: { get: () => scrollHeight, configurable: true },
  });
  viewport.scrollTop = 600;
  const { result } = renderHook(() =>
    useStreamScroll({ before: false, after: false, busy: false, onUserScrollUp }, ['row']),
  );
  act(() => result.current.scrollerRef(viewport));

  // Act by dragging upward 10px and then in 1px steps.
  fireEvent.mouseDown(viewport, { button: 0 });
  viewport.scrollTop = 590;
  fireEvent.scroll(viewport);
  viewport.scrollTop = 589;
  fireEvent.scroll(viewport);
  viewport.scrollTop = 588;
  fireEvent.scroll(viewport);
  // Assert each genuine upward drag step notifies onUserScrollUp.
  expect(onUserScrollUp).toHaveBeenCalledTimes(3);

  // Act with a pure height-shrink clamp during a drag where bottom stays 0.
  onUserScrollUp.mockClear();
  scrollHeight = 900;
  viewport.scrollTop = 600;
  fireEvent.scroll(viewport);
  fireEvent.mouseDown(viewport, { button: 0 });
  scrollHeight = 800;
  viewport.scrollTop = 500;
  fireEvent.scroll(viewport);
  fireEvent.mouseUp(window);
  // Assert the shrink clamp does not notify onUserScrollUp.
  expect(onUserScrollUp).not.toHaveBeenCalled();
});

// Shift+Space at the top of an underfilled viewport pages older rows when available and stays idle otherwise.
it('pages older rows on Shift+Space at top only when before is true', () => {
  // Arrange a fitting viewport at scrollTop 0 with older page availability controlled by rerender.
  const older = vi.fn();
  const onUserScrollUp = vi.fn();
  const viewport = document.createElement('div');
  Object.defineProperties(viewport, {
    clientHeight: { value: 300 },
    scrollHeight: { value: 300 },
  });
  viewport.scrollTop = 0;
  const { result, rerender } = renderHook(
    ({ before }: { before: boolean }) =>
      useStreamScroll({ before, after: false, busy: false, older, onUserScrollUp }, ['row']),
    { initialProps: { before: false } },
  );
  act(() => result.current.scrollerRef(viewport));

  // Act with Shift+Space when no older page exists.
  const noOpEvent = new KeyboardEvent('keydown', { key: ' ', shiftKey: true, cancelable: true });
  viewport.dispatchEvent(noOpEvent);
  // Assert neither paging nor pause is triggered.
  expect(noOpEvent.defaultPrevented).toBe(false);
  expect(older).not.toHaveBeenCalled();
  expect(onUserScrollUp).not.toHaveBeenCalled();

  // Act with Shift+Space when an older page exists.
  rerender({ before: true });
  const pageEvent = new KeyboardEvent('keydown', { key: ' ', shiftKey: true, cancelable: true });
  viewport.dispatchEvent(pageEvent);
  // Assert older paging and preventDefault run.
  expect(pageEvent.defaultPrevented).toBe(true);
  expect(older).toHaveBeenCalledOnce();
  expect(onUserScrollUp).toHaveBeenCalledOnce();
});

// Tail-jump settling repins through height growth, yields on upward scroll from settled bottom, and expires quietly.
it('settles programmatic tail jumps across height growth and cancels cleanly on settle or upward jump', () => {
  // Arrange a tail-jump controller under fake timers.
  vi.useFakeTimers();
  try {
    const { result } = renderHook(() => useTailJump());

    // Act before starting a jump; assert scroll updates fall through to normal tracking.
    expect(result.current.handleScroll({ top: 500, max: 1000, prevTop: 600, prevMax: 1000 })).toBe(
      'fallthrough',
    );

    // Act by starting a tail jump, landing short of bottom, and receiving taller height growth with offset shift.
    act(() => result.current.start());
    expect(result.current.handleScroll({ top: 960, max: 1000, prevTop: 200, prevMax: 1000 })).toBe(
      'repin',
    );
    expect(result.current.handleScroll({ top: 940, max: 1200, prevTop: 960, prevMax: 1000 })).toBe(
      'repin',
    );

    // Act by arriving at the bottom and staying quiet for the settle window.
    expect(result.current.handleScroll({ top: 1200, max: 1200, prevTop: 940, prevMax: 1200 })).toBe(
      'ignore',
    );
    expect(result.current.active.current).toBe(true);
    act(() => {
      vi.advanceTimersByTime(200);
    });
    // Assert settling ends automatically after the quiet window.
    expect(result.current.active.current).toBe(false);

    // Act by starting another jump, arriving at bottom, then scrolling up with unchanged height before quiet expires.
    act(() => result.current.start());
    expect(result.current.handleScroll({ top: 1200, max: 1200, prevTop: 200, prevMax: 1200 })).toBe(
      'ignore',
    );
    expect(result.current.handleScroll({ top: 0, max: 1200, prevTop: 1200, prevMax: 1200 })).toBe(
      'fallthrough',
    );
    // Assert upward movement from a settled bottom immediately cancels tail-jump settling.
    expect(result.current.active.current).toBe(false);
  } finally {
    vi.useRealTimers();
  }
});

// Single-page and busy/error streams still re-measure geometry when content grows without scrolling.
it('re-measures geometry when items grow on single-page or busy streams without a scroll event', async () => {
  // Arrange a single-page overflowing viewport paused within 20px of the bottom so both controls stay hidden.
  let scrollHeight = 1000;
  const node = document.createElement('div');
  node.scrollTop = 590;
  Object.defineProperties(node, {
    clientHeight: { value: 400 },
    scrollHeight: { get: () => scrollHeight, configurable: true },
  });
  const { result, rerender } = renderHook(
    ({ items, busy, error }: { items: readonly string[]; busy: boolean; error?: Error }) =>
      useStreamScroll({ before: false, after: false, busy }, items, error),
    { initialProps: { items: ['a'], busy: false, error: undefined as Error | undefined } },
  );
  act(() => result.current.scrollerRef(node));
  expect(result.current.showTop).toBe(false);
  expect(result.current.showLatest).toBe(false);

  // Act by growing content downward and updating items (and scheduling listChanged as Virtuoso does on commit).
  scrollHeight = 1200;
  act(() => {
    result.current.listChanged();
    rerender({ items: ['a', 'b'], busy: false, error: undefined });
  });
  await act(async () => {
    await new Promise(requestAnimationFrame);
  });

  // Assert both floating controls appear once the viewport is no longer at the bottom.
  expect(result.current.showTop).toBe(true);
  expect(result.current.showLatest).toBe(true);

  // Act by growing further from the bottom while busy with an error present.
  node.scrollTop = 795;
  fireEvent.scroll(node);
  expect(result.current.showTop).toBe(false);
  expect(result.current.showLatest).toBe(false);
  scrollHeight = 1500;
  act(() => {
    rerender({ items: ['a', 'b', 'c'], busy: true, error: new Error('offline') });
  });
  await act(async () => {
    await new Promise(requestAnimationFrame);
  });

  // Assert geometry still updates while busy/errored so both controls reappear.
  expect(result.current.showTop).toBe(true);
  expect(result.current.showLatest).toBe(true);
});
