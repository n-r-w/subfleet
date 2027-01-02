import { act, fireEvent, renderHook, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { expect, it, vi } from 'vitest';
import { historySpans } from './historyCoordinates';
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

// Ordinary traversal through sparse history must not change the estimated visible share.
it('keeps the thumb scale during ordinary scrolling and adjacent paging', async () => {
  // Arrange mixed-height rows, including a large gap in the middle of the committed ranks.
  const node = document.createElement('div');
  const list = document.createElement('div');
  list.dataset.testid = 'virtuoso-item-list';
  node.append(list);
  const offsets = [0, 100, 180, 300, 400, 500, 600, 700, 800, 900, 1000];
  const ranks = [200, 204, 208, 600, 604, 608, 612, 616, 640, 644];
  let windowHeight = 800;
  let clientHeight = 200;
  Object.defineProperties(node, {
    clientHeight: { get: () => clientHeight },
    scrollHeight: { get: () => windowHeight },
  });
  Object.defineProperty(list, 'offsetHeight', { get: () => windowHeight });
  const renderRows = (count: number) => {
    for (let i = list.children.length; i < count; i++) {
      const row = document.createElement('div');
      const top = offsets[i] ?? 0;
      const height = (offsets[i + 1] ?? top) - top;
      row.dataset.index = String(i);
      row.dataset.knownSize = String(height);
      vi.spyOn(row, 'getBoundingClientRect').mockImplementation(
        () => new DOMRect(0, top - node.scrollTop, 400, height),
      );
      list.append(row);
    }
  };
  renderRows(8);
  const render = vi.fn();
  const { result, rerender } = renderHook(
    ({ count, within }) => {
      render();
      const items = ranks.slice(0, count);
      const position = {
        before: 200,
        within,
        after: 800 - within,
        indices: new Map(items.map((rank) => [rank + 1, rank])),
      };
      return useStreamScroll({ before: true, after: true, busy: false }, items, undefined, {
        position,
        spans: historySpans(
          position,
          items.map((rank) => [rank + 1]),
        ),
      });
    },
    { initialProps: { count: 8, within: 440 } },
  );
  act(() => result.current.scrollerRef(node));
  const scrollTo = async (top: number) => {
    node.scrollTop = top;
    fireEvent.scroll(node);
    await act(async () => void (await new Promise(requestAnimationFrame)));
  };
  const renders = render.mock.calls.length;

  // Act by scrolling down through the gap in ordinary small increments.
  const firstShare = result.current.getModelSnapshot()?.share ?? 0;
  const positions = [result.current.getModelSnapshot()?.progress ?? 0];
  const shares = [firstShare];
  for (const top of [50, 100, 150, 200, 250, 300, 350]) {
    await scrollTo(top);
    positions.push(result.current.getModelSnapshot()?.progress ?? 0);
    shares.push(result.current.getModelSnapshot()?.share ?? 0);
  }
  // Assert position moves forward and the thumb represents a fraction of the full history.
  expect(positions.at(-1)).toBeGreaterThan(positions[0] ?? 0);
  expect(positions).toEqual([...positions].sort((a, b) => a - b));
  expect(Math.max(...shares) - Math.min(...shares)).toBeLessThan(0.01);
  expect(firstShare).toBeGreaterThan(0.05);
  expect(firstShare).toBeLessThan(0.2);
  expect(render).toHaveBeenCalledTimes(renders);

  // Act by adding a sparser adjacent page without moving the visible rows or growing the history.
  const previousPosition = result.current.getModelSnapshot()?.progress;
  renderRows(10);
  windowHeight = 1000;
  rerender({ count: 10, within: 700 });
  await scrollTo(350);
  // Assert the same passage retains both the thumb scale and its position.
  expect(result.current.getModelSnapshot()?.share).toBeCloseTo(firstShare);
  expect(result.current.getModelSnapshot()?.progress).toBe(previousPosition);

  // Act by increasing the viewport height while keeping the same history.
  clientHeight = 300;
  await scrollTo(350);
  // Assert the thumb reflects the larger visible share rather than a fixed size.
  expect(result.current.getModelSnapshot()?.share).toBeGreaterThan(firstShare * 1.25);
});

// Disclosure changes the displayed layout, not the ordinal window.
it.each([400, 150])('recalibrates a folded history with a %ipx viewport', async (clientHeight) => {
  // Arrange a fully loaded history with ten ranks folded into a single display row.
  const node = document.createElement('div');
  const list = document.createElement('div');
  list.dataset.testid = 'virtuoso-item-list';
  node.append(list);
  let listHeight = 0;
  Object.defineProperties(node, {
    clientHeight: { value: clientHeight },
    scrollHeight: { get: () => Math.max(clientHeight, listHeight) },
  });
  Object.defineProperty(list, 'offsetHeight', { get: () => listHeight });
  const renderRows = (heights: number[]) => {
    let offset = 0;
    list.replaceChildren(
      ...heights.map((height, index) => {
        const top = offset;
        offset += height;
        const row = document.createElement('div');
        row.dataset.index = String(index);
        vi.spyOn(row, 'getBoundingClientRect').mockImplementation(
          () => new DOMRect(0, top - node.scrollTop, 400, height),
        );
        return row;
      }),
    );
    listHeight = offset;
  };
  const group = Array.from({ length: 10 }, (_, index) => index + 2);
  const position = {
    before: 0,
    within: 12,
    after: 0,
    indices: new Map([1, ...group, 12].map((cursor) => [cursor, cursor - 1])),
  };
  const collapsed = [[1], group, [12]];
  const expanded = [[1], [], ...group.map((cursor) => [cursor]), [12]];
  renderRows([50, 100, 50]);
  const { result, rerender } = renderHook(
    (rows) =>
      useStreamScroll(
        { before: false, after: false, busy: false, initialFollowing: false },
        rows,
        undefined,
        {
          position,
          spans: historySpans(position, rows),
        },
      ),
    { initialProps: collapsed },
  );
  act(() => result.current.scrollerRef(node));
  const collapsedShare = result.current.getModelSnapshot()?.share;
  if (clientHeight > listHeight) expect(collapsedShare).toBeUndefined();
  else expect(collapsedShare).toBeCloseTo(clientHeight / listHeight);

  // Act by opening the group without changing the rank window.
  renderRows([50, 100, ...group.map(() => 100), 50]);
  rerender(expanded);
  fireEvent.scroll(node);
  await act(async () => void (await new Promise(requestAnimationFrame)));
  // Assert the expanded history has usable rail travel, including on first overflow.
  const expandedShare = clientHeight / listHeight;
  expect(result.current.getModelSnapshot()?.share).toBeCloseTo(expandedShare);

  // Act as the virtualizer refines its row measurements during ordinary traversal.
  renderRows([50, 100, ...group.map(() => 160), 50]);
  node.scrollTop = 500;
  fireEvent.scroll(node);
  await act(async () => void (await new Promise(requestAnimationFrame)));
  // Assert estimate corrections alone do not resize the thumb.
  expect(result.current.getModelSnapshot()?.share).toBeCloseTo(expandedShare);

  // Act by closing the group.
  renderRows([50, 100, 50]);
  node.scrollTop = 0;
  rerender(collapsed);
  fireEvent.scroll(node);
  await act(async () => void (await new Promise(requestAnimationFrame)));
  // Assert the original coverage is restored.
  expect(result.current.getModelSnapshot()?.share).toBe(collapsedShare);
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
  await act(async () => {
    await new Promise(requestAnimationFrame);
  });
  expect(older).toHaveBeenCalledOnce();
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

// A discarded read has no layout notification and must not consume a page.
it.each([true, false])(
  'rechecks underfill after a fenced read (retry accepted: %s)',
  async (accepted) => {
    // Arrange a compact window whose first request loses to a refresh.
    const older = vi.fn(async () => accepted).mockResolvedValueOnce(false);
    const node = document.createElement('div');
    Object.defineProperties(node, { clientHeight: { value: 300 }, scrollHeight: { value: 120 } });
    node.innerHTML = '<div data-known-size="120"></div>';
    const { result } = renderHook(() =>
      useStreamScroll({ before: true, after: false, busy: false, older }, [1]),
    );

    // Act without another render or list notification.
    act(() => result.current.scrollerRef(node));

    // Assert a second discard stops automatic retries, otherwise both pages are available.
    const calls = accepted ? 3 : 2;
    await waitFor(() => expect(older).toHaveBeenCalledTimes(calls));
    await act(async () => {
      await new Promise(requestAnimationFrame);
    });
    expect(older).toHaveBeenCalledTimes(calls);
  },
);

// Underfill stops after two automatic requests, and user gestures can continue it in either direction.
it.each(['older', 'newer'] as const)(
  'caps underfill and continues by wheel or key toward %s',
  async (direction) => {
    // Arrange an underfilled measured viewport at the corresponding loaded edge.
    const older = direction === 'older';
    const called = vi.fn();
    const home = vi.fn(async () => true);
    const node = document.createElement('div');
    Object.defineProperties(node, { clientHeight: { value: 300 }, scrollHeight: { value: 120 } });
    const row = document.createElement('div');
    row.dataset.knownSize = '120';
    node.append(row);
    const { result } = renderHook(() => {
      const [page, next] = useState(0);
      const load = async () => {
        called();
        next((value) => value + 1);
        return true;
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

// Nested scrolling, control activation and zoom leave the outer stream following.
it('pauses only when upward input reaches the outer stream', () => {
  // Arrange an overflowing viewport with a nested scrollable payload.
  const viewport = document.createElement('div');
  const payload = document.createElement('pre');
  const content = document.createElement('button');
  const editor = document.createElement('textarea');
  viewport.append(payload, editor);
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
  viewport.scrollTop = 300;
  payload.scrollTop = 50;
  const { result } = renderHook(() =>
    useStreamScroll({ before: false, after: false, busy: false }, ['row']),
  );
  act(() => result.current.scrollerRef(viewport));
  document.body.append(viewport);
  try {
    // Act with wheel-up and a navigation key consumed by the payload.
    content.focus();
    fireEvent.wheel(content, { deltaY: -40 });
    fireEvent.keyDown(content, { key: 'PageUp' });
    // Assert the outer stream keeps following.
    expect(result.current.isFollowing()).toBe(true);

    // Act with zoom, editing, button activation, and modified or prevented navigation.
    payload.scrollTop = 0;
    fireEvent.wheel(content, { deltaY: -40, ctrlKey: true });
    editor.focus();
    fireEvent.keyDown(editor, { key: 'Home' });
    content.focus();
    fireEvent.keyDown(content, { key: ' ', shiftKey: true });
    fireEvent.keyDown(content, { key: 'Home', ctrlKey: true });
    content.addEventListener('keydown', (event) => event.preventDefault(), { once: true });
    fireEvent.keyDown(content, { key: 'Home' });
    // Assert none of these inputs detaches the stream.
    expect(result.current.isFollowing()).toBe(true);

    // Act with a chained wheel at the inner boundary.
    fireEvent.wheel(content, { deltaY: -40 });
    // Assert only the outer scroll gesture pauses follow.
    expect(result.current.isFollowing()).toBe(false);
  } finally {
    viewport.remove();
  }
});

// Small wheel ticks must accumulate across frames, even if passive input is delivered after movement.
it.each(['before', 'after'] as const)(
  'accumulates nudges when wheel arrives %s movement',
  async (timing) => {
    // Arrange a live viewport initially pinned to the tail.
    const viewport = document.createElement('div');
    Object.defineProperties(viewport, {
      clientHeight: { value: 400 },
      scrollHeight: { value: 1000 },
    });
    viewport.scrollTop = 600;
    const items = ['row'];
    const { result } = renderHook(() =>
      useStreamScroll({ before: false, after: false, busy: false }, items),
    );
    act(() => result.current.scrollerRef(viewport));

    for (const tick of [1, 2, 3]) {
      // Act with a passive -9px wheel tick and then the browser's scroll notification.
      if (timing === 'after') viewport.scrollTop -= 9;
      fireEvent.wheel(viewport, { deltaY: -9 });
      if (timing === 'before') viewport.scrollTop -= 9;
      fireEvent.scroll(viewport);
      await act(async () => {
        await new Promise(requestAnimationFrame);
      });

      // Assert each nudge survives the frame, but only travel beyond the tolerance detaches follow.
      expect(viewport.scrollTop).toBe(600 - tick * 9);
      expect(result.current.isFollowing()).toBe(tick < 3);
      expect(result.current.showLatest).toBe(tick === 3);
    }
  },
);

// A live update must not turn a small wheel nudge into deliberate travel away from the tail.
it.each([
  { timing: 'before', growth: 40, movedBeforeWheel: false },
  { timing: 'during', growth: 40, movedBeforeWheel: false },
  { timing: 'before', growth: 5, movedBeforeWheel: false },
  { timing: 'before', growth: 40, movedBeforeWheel: true },
])('follows $growth px growth $timing wheel (moved: $movedBeforeWheel)', async (scenario) => {
  // Arrange a live viewport initially pinned to the tail.
  const { timing, growth, movedBeforeWheel } = scenario;
  const viewport = document.createElement('div');
  let scrollHeight = 1000;
  Object.defineProperties(viewport, {
    clientHeight: { value: 400 },
    scrollHeight: { get: () => scrollHeight },
  });
  viewport.scrollTop = 600;
  const items = ['row'];
  const { result } = renderHook(() =>
    useStreamScroll({ before: false, after: false, busy: false }, items),
  );
  act(() => result.current.scrollerRef(viewport));

  // Act by growing the content before wheel input or before its native scroll callback.
  if (timing === 'before') scrollHeight += growth;
  if (movedBeforeWheel) viewport.scrollTop = 590;
  fireEvent.wheel(viewport, { deltaY: -10 });
  if (timing === 'during') scrollHeight += growth;
  if (!movedBeforeWheel) viewport.scrollTop = 590;
  fireEvent.scroll(viewport);
  await act(async () => {
    await new Promise(requestAnimationFrame);
  });

  // Assert the new content is pinned without needing Jump to latest.
  expect(viewport.scrollTop).toBe(600 + growth);
  expect(result.current.showLatest).toBe(false);

  // Act by measuring another append without a user gesture.
  scrollHeight += 50;
  act(() => result.current.listChanged());
  // Assert the stream still follows subsequent output.
  await waitFor(() => expect(viewport.scrollTop).toBe(650 + growth));
  expect(result.current.showLatest).toBe(false);
});

// Upward navigation keys cancel follow immediately when there is somewhere to scroll.
it.each([{ key: 'ArrowUp' }, { key: 'PageUp' }, { key: 'Home' }, { key: ' ', shiftKey: true }])(
  'pauses follow for upward navigation ($key) only when available',
  async (key) => {
    // Arrange a viewport initially at the very top without an older page and with a row control.
    const viewport = document.createElement('div');
    const control = document.createElement('button');
    viewport.append(control);
    const target = key.key === ' ' ? viewport : control;
    Object.defineProperties(viewport, {
      clientHeight: { value: 300 },
      scrollHeight: { value: 600 },
    });
    const { result } = renderHook(() =>
      useStreamScroll({ before: false, after: false, busy: false }, ['row']),
    );
    act(() => result.current.scrollerRef(viewport));
    // Act with the upward key at the top and then lower in the stream.
    fireEvent.keyDown(target, key);
    expect(result.current.isFollowing()).toBe(true);
    viewport.scrollTop = 300;
    fireEvent.keyDown(target, key);
    // Assert only the available upward navigation pauses follow.
    expect(result.current.isFollowing()).toBe(false);

    // Act by requesting the live end from the same focus target while still away from the tail.
    viewport.scrollTop = 150;
    fireEvent.scroll(viewport);
    fireEvent.keyDown(target, { key: 'End' });
    // Assert End resumes follow and reaches the live bottom without relying on native geometry.
    expect(result.current.isFollowing()).toBe(true);
    await waitFor(() => expect(viewport.scrollTop).toBe(300));
  },
);

// Direct manipulation must move away from the bottom before it detaches the stream.
it.each(['scrollbar', 'touch'])('pauses on upward %s travel but not on a shrink clamp', (input) => {
  // Arrange an overflowing viewport at the bottom with a mutable scrollHeight.
  const viewport = document.createElement('div');
  let scrollHeight = 900;
  Object.defineProperties(viewport, {
    clientHeight: { value: 300 },
    scrollHeight: { get: () => scrollHeight },
  });
  viewport.scrollTop = 600;
  const { result } = renderHook(() =>
    useStreamScroll({ before: false, after: false, busy: false }, ['row']),
  );
  act(() => result.current.scrollerRef(viewport));

  // Act with a shrink clamp during a gesture where the remaining gap stays zero.
  if (input === 'touch') {
    fireEvent.touchStart(viewport, { touches: [{ clientY: 100 }] });
    fireEvent.touchMove(viewport, { touches: [{ clientY: 120 }] });
  } else fireEvent.mouseDown(viewport, { button: 0 });
  expect(result.current.isFollowing()).toBe(true);
  scrollHeight = 800;
  viewport.scrollTop = 500;
  fireEvent.scroll(viewport);
  expect(result.current.isFollowing()).toBe(true);

  // Act by moving farther up with unchanged geometry.
  if (input === 'touch') fireEvent.touchMove(viewport, { touches: [{ clientY: 121 }] });
  viewport.scrollTop = 499;
  fireEvent.scroll(viewport);
  if (input === 'scrollbar') fireEvent.mouseUp(window);
  // Assert the genuine upward movement detaches.
  expect(result.current.isFollowing()).toBe(false);
});

// Shift+Space at the top pages older rows when available and stays idle otherwise.
it('pages older rows on Shift+Space at top only when before is true', () => {
  // Arrange a fitting viewport at scrollTop 0 with older page availability controlled by rerender.
  const older = vi.fn();
  const viewport = document.createElement('div');
  Object.defineProperties(viewport, {
    clientHeight: { value: 300 },
    scrollHeight: { value: 300 },
  });
  const { result, rerender } = renderHook(
    ({ before }: { before: boolean }) =>
      useStreamScroll({ before, after: false, busy: false, older }, ['row']),
    { initialProps: { before: false } },
  );
  act(() => result.current.scrollerRef(viewport));

  // Act with Shift+Space when no older page exists.
  const noOpEvent = new KeyboardEvent('keydown', { key: ' ', shiftKey: true, cancelable: true });
  viewport.dispatchEvent(noOpEvent);
  // Assert neither paging nor pause is triggered.
  expect(noOpEvent.defaultPrevented).toBe(false);
  expect(older).not.toHaveBeenCalled();
  expect(result.current.isFollowing()).toBe(true);

  // Act with Shift+Space when an older page exists.
  rerender({ before: true });
  const pageEvent = new KeyboardEvent('keydown', { key: ' ', shiftKey: true, cancelable: true });
  viewport.dispatchEvent(pageEvent);
  // Assert older paging and preventDefault run while follow is paused.
  expect(pageEvent.defaultPrevented).toBe(true);
  expect(older).toHaveBeenCalledOnce();
  expect(result.current.isFollowing()).toBe(false);
});

// Holds a navigation result until the scenario delivers it.
function deferredMove() {
  let resolve!: (moved: boolean) => void;
  const promise = new Promise<boolean>((accept) => {
    resolve = accept;
  });
  return { promise, resolve };
}

// Latest must replace pending or failed navigation instead of locally pinning the old tail.
it.each(['pending', 'failed'])('supersedes a %s Top from an attached cut', async (state) => {
  // Arrange deferred page results so completion order is independent of request order.
  const first = deferredMove();
  const live = deferredMove();
  const top = vi.fn(() => first.promise);
  const latest = vi.fn(() => live.promise);
  const viewport = document.createElement('div');
  Object.defineProperties(viewport, { clientHeight: { value: 300 }, scrollHeight: { value: 900 } });
  viewport.scrollTop = 600;
  const { result, rerender } = renderHook(
    ({ error }: { error?: Error }) =>
      useStreamScroll({ before: true, after: false, busy: false, top, latest }, ['row'], error),
    { initialProps: { error: undefined } as { error?: Error } },
  );
  act(() => result.current.scrollerRef(viewport));

  // Act by requesting Top and, in the failure case, receiving an error from the owner.
  act(() => result.current.jumpTop());
  if (state === 'failed') {
    await act(async () => first.resolve(false));
    rerender({ error: new Error('Offline') });
  }
  // Assert Top pauses immediately but does not move before a successful response.
  expect(result.current.isFollowing()).toBe(false);
  expect(viewport.scrollTop).toBe(600);

  // Act by requesting Latest while the old cut already includes the live tail.
  act(() => result.current.jumpLatest());
  // Assert Latest invokes the owner and does not claim arrival before acceptance.
  expect(latest).toHaveBeenCalledOnce();
  expect(result.current.isFollowing()).toBe(false);

  // Act by delivering Latest, followed by any obsolete success.
  await act(async () => live.resolve(true));
  if (state === 'pending') await act(async () => first.resolve(true));
  // Assert the obsolete request cannot detach the reader again.
  expect(result.current.isFollowing()).toBe(true);
});

// Single-page and busy/error streams still re-measure geometry when content grows without scrolling.
it('re-measures geometry when items grow on single-page or busy streams without a scroll event', async () => {
  // Arrange a detached single-page viewport within 20px of the bottom.
  let scrollHeight = 1000;
  const node = document.createElement('div');
  node.scrollTop = 590;
  Object.defineProperties(node, {
    clientHeight: { value: 400 },
    scrollHeight: { get: () => scrollHeight, configurable: true },
  });
  const { result, rerender } = renderHook(
    ({ items, busy, error }: { items: readonly string[]; busy: boolean; error?: Error }) =>
      useStreamScroll({ before: false, after: false, busy, initialFollowing: false }, items, error),
    { initialProps: { items: ['a'], busy: false, error: undefined as Error | undefined } },
  );
  act(() => result.current.scrollerRef(node));
  // Assert neither floating control shows while already within the bottom threshold.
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
  // Assert a geometry-only move into the bottom tolerance hides both controls without resuming follow.
  expect(result.current.showTop).toBe(false);
  expect(result.current.showLatest).toBe(false);
  expect(result.current.isFollowing()).toBe(false);
  scrollHeight = 1500;
  act(() => {
    rerender({ items: ['a', 'b', 'c'], busy: true, error: new Error('offline') });
  });
  await act(async () => {
    await new Promise(requestAnimationFrame);
  });

  // Assert geometry still updates while busy or errored so both controls reappear.
  expect(result.current.showTop).toBe(true);
  expect(result.current.showLatest).toBe(true);
});

// Touch drags at the top or bottom edge trigger paging even when scrollTop cannot move further.
it.each(['older', 'newer'] as const)(
  'pages %s from touchMove at the loaded boundary and respects nested scrollers',
  async (direction) => {
    // Arrange a viewport already at the matching boundary with an inner scrollable payload.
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
    document.body.append(viewport);
    try {
      // Act by swiping inside the inner scroller while it still has room.
      fireEvent.touchStart(content, { touches: [{ clientY: 200 }] });
      fireEvent.touchMove(content, { touches: [{ clientY: older ? 260 : 140 }] });
      expect(load).not.toHaveBeenCalled();

      // Act by swiping at the outer boundary when the inner scroller is already at its edge.
      payload.scrollTop = older ? 0 : 300;
      await act(async () => {
        fireEvent.touchStart(content, { touches: [{ clientY: 200 }] });
        fireEvent.touchMove(content, { touches: [{ clientY: older ? 260 : 140 }] });
      });
      // Assert touch paging fires without requiring a native scroll event past the clamp.
      expect(load).toHaveBeenCalledOnce();
      if (older) expect(result.current.isFollowing()).toBe(false);
    } finally {
      viewport.remove();
    }
  },
);

// Momentum scrolling to the top edge still pages older history when virtual rows grow or shrink mid-fling.
it.each([
  ['grows', 1080],
  ['shrinks', 720],
] as const)(
  'pages older history when virtual scrollHeight %s during an upward touch scroll to the top',
  (_label, nextHeight) => {
    // Arrange a viewport scrolling upward whose scrollHeight remeasures by >20px mid-fling.
    const older = vi.fn();
    const viewport = document.createElement('div');
    let scrollHeight = 900;
    Object.defineProperties(viewport, {
      clientHeight: { value: 300 },
      scrollHeight: { get: () => scrollHeight },
    });
    viewport.scrollTop = 120;
    const { result } = renderHook(() =>
      useStreamScroll({ before: true, after: false, busy: false, older }, ['row']),
    );
    act(() => result.current.scrollerRef(viewport));

    // Act with an upward touch gesture followed by scroll hitting 0 while rows remeasure.
    fireEvent.touchStart(viewport, { touches: [{ clientX: 50, clientY: 200 }] });
    fireEvent.touchMove(viewport, { touches: [{ clientX: 50, clientY: 280 }] });
    scrollHeight = nextHeight;
    viewport.scrollTop = 0;
    fireEvent.scroll(viewport);

    // Assert older paging triggers and follow pauses without repinning.
    expect(older).toHaveBeenCalledOnce();
    expect(result.current.isFollowing()).toBe(false);
  },
);

// Pure layout shrinkage clamping scrollTop to 0 without user travel does not trigger older paging.
it('does not page older history when layout shrinks to underfill and clamps scrollTop to 0', () => {
  // Arrange a viewport at scrollTop 120 with an armed touch gesture.
  const older = vi.fn();
  const viewport = document.createElement('div');
  let scrollHeight = 900;
  Object.defineProperties(viewport, {
    clientHeight: { value: 300 },
    scrollHeight: { get: () => scrollHeight },
  });
  viewport.scrollTop = 120;
  const { result } = renderHook(() =>
    useStreamScroll({ before: true, after: false, busy: false, older }, ['row']),
  );
  act(() => result.current.scrollerRef(viewport));

  // Act by shrinking scrollHeight below clientHeight so scrollTop clamps from 120 to 0.
  fireEvent.touchStart(viewport, { touches: [{ clientX: 50, clientY: 200 }] });
  fireEvent.touchMove(viewport, { touches: [{ clientX: 50, clientY: 240 }] });
  scrollHeight = 250;
  viewport.scrollTop = 0;
  fireEvent.scroll(viewport);

  // Assert the clamp is ignored as non-user movement.
  expect(older).not.toHaveBeenCalled();
});

// Horizontal panning across wide content at either loaded edge must not page or detach follow.
it.each(['older', 'newer'] as const)(
  'ignores horizontal touch panning with vertical drift at the %s edge before allowing vertical swipe',
  async (direction) => {
    // Arrange a viewport at the target edge containing a horizontally overflowing code block.
    const older = direction === 'older';
    const load = vi.fn();
    const viewport = document.createElement('div');
    const code = document.createElement('pre');
    viewport.append(code);
    code.style.overflowX = 'auto';
    Object.defineProperties(viewport, {
      clientHeight: { value: 300 },
      scrollHeight: { value: 600 },
    });
    Object.defineProperties(code, {
      clientHeight: { value: 80 },
      scrollHeight: { value: 80 },
      clientWidth: { value: 300 },
      scrollWidth: { value: 900 },
    });
    viewport.scrollTop = older ? 0 : 300;
    const { result } = renderHook(() =>
      useStreamScroll({ before: older, after: !older, busy: false, [direction]: load }, ['row']),
    );
    act(() => result.current.scrollerRef(viewport));
    document.body.append(viewport);
    try {
      const initialFollow = result.current.isFollowing();
      // Act by panning horizontally across the code block with noticeable vertical finger drift.
      fireEvent.touchStart(code, { touches: [{ clientX: 250, clientY: 200 }] });
      fireEvent.touchMove(code, { touches: [{ clientX: 100, clientY: older ? 215 : 185 }] });
      expect(load).not.toHaveBeenCalled();
      expect(result.current.isFollowing()).toBe(initialFollow);

      // Act with a genuine vertical swipe at the same location.
      await act(async () => {
        fireEvent.touchStart(code, { touches: [{ clientX: 100, clientY: 200 }] });
        fireEvent.touchMove(code, { touches: [{ clientX: 104, clientY: older ? 260 : 140 }] });
      });
      // Assert only the vertical swipe triggers paging.
      expect(load).toHaveBeenCalledOnce();
      if (older) expect(result.current.isFollowing()).toBe(false);
    } finally {
      viewport.remove();
    }
  },
);

// Shrinking a detached stream until it fits in the viewport hides Latest and resumes auto-follow on future growth.
it('resumes follow when a settled stream stops overflowing, without resetting unmeasured views', async () => {
  // Arrange an unmeasured detached stream whose placeholder height temporarily fits in the viewport.
  let scrollHeight = 120;
  const viewport = document.createElement('div');
  const list = document.createElement('div');
  list.dataset.testid = 'virtuoso-item-list';
  const row = document.createElement('div');
  row.dataset.knownSize = '0';
  list.append(row);
  viewport.append(list);
  Object.defineProperties(viewport, {
    clientHeight: { value: 400 },
    scrollHeight: { get: () => scrollHeight },
  });
  const onViewportChange = vi.fn();
  const { result } = renderHook(() =>
    useStreamScroll(
      { before: false, after: false, busy: false, initialFollowing: false, onViewportChange },
      ['row'],
    ),
  );

  // Act by attaching before measurement settles.
  act(() => result.current.scrollerRef(viewport));
  await act(async () => void (await new Promise(requestAnimationFrame)));
  // Assert unmeasured placeholders do not erase detached intent or show Latest at the bottom.
  expect(result.current.isFollowing()).toBe(false);
  expect(result.current.showLatest).toBe(false);

  // Act once rows are measured and the stream genuinely fits in the viewport.
  row.dataset.knownSize = '120';
  act(() => result.current.listChanged());
  await act(async () => void (await new Promise(requestAnimationFrame)));
  // Assert follow resumes and reports the attached state while keeping Latest hidden.
  expect(result.current.isFollowing()).toBe(true);
  expect(result.current.showLatest).toBe(false);
  expect(onViewportChange).toHaveBeenLastCalledWith(viewport, true);

  // Act by growing the stream past the viewport height.
  scrollHeight = 900;
  act(() => result.current.listChanged());
  await act(async () => void (await new Promise(requestAnimationFrame)));
  // Assert auto-follow pins to the new bottom as soon as content overflows.
  expect(viewport.scrollTop).toBe(500);
  expect(result.current.showLatest).toBe(false);
});

// Passive downward wheel and touch callbacks can run after the compositor already moved scrollTop near bottom.
it.each(['wheel', 'touch'] as const)(
  'resumes follow when passive downward %s arrives after scrollTop enters the bottom threshold',
  (mode) => {
    // Arrange a detached overflowing viewport above the bottom.
    const viewport = document.createElement('div');
    Object.defineProperties(viewport, {
      clientHeight: { value: 400 },
      scrollHeight: { value: 1000 },
    });
    viewport.scrollTop = 500;
    const { result } = renderHook(() =>
      useStreamScroll({ before: false, after: false, busy: false, initialFollowing: false }, [
        'row',
      ]),
    );
    act(() => result.current.scrollerRef(viewport));
    expect(result.current.isFollowing()).toBe(false);
    expect(result.current.showLatest).toBe(true);

    // Act by moving scrollTop into the 20px bottom tolerance (outside 2px epsilon) before passive input fires.
    viewport.scrollTop = 590;
    if (mode === 'wheel') {
      fireEvent.wheel(viewport, { deltaY: 90 });
    } else {
      fireEvent.touchStart(viewport, { touches: [{ clientX: 50, clientY: 200 }] });
      fireEvent.touchMove(viewport, { touches: [{ clientX: 50, clientY: 140 }] });
    }
    fireEvent.scroll(viewport);

    // Assert follow resumes and Latest hides even though scrollTop did not change between input and scroll.
    expect(result.current.isFollowing()).toBe(true);
    expect(result.current.showLatest).toBe(false);
  },
);

// Passive upward wheel reaching scrollTop 0 before the callback fires still pauses follow instead of snapping back.
it('pauses follow when passive upward wheel already scrolled scrollTop to 0', async () => {
  // Arrange a following overflowing viewport at the bottom.
  const viewport = document.createElement('div');
  Object.defineProperties(viewport, {
    clientHeight: { value: 500 },
    scrollHeight: { value: 650 },
  });
  viewport.scrollTop = 150;
  const { result } = renderHook(() =>
    useStreamScroll({ before: false, after: false, busy: false }, ['row']),
  );
  act(() => result.current.scrollerRef(viewport));
  expect(result.current.isFollowing()).toBe(true);

  // Act by moving scrollTop all the way to 0 before the passive wheel callback executes.
  viewport.scrollTop = 0;
  fireEvent.wheel(viewport, { deltaY: -300 });
  fireEvent.scroll(viewport);
  await act(async () => void (await new Promise(requestAnimationFrame)));

  // Assert follow pauses at 0 and shows Latest instead of snapping back to 150.
  expect(result.current.isFollowing()).toBe(false);
  expect(viewport.scrollTop).toBe(0);
  expect(result.current.showLatest).toBe(true);
});

// Downward momentum survives virtual row height jumps and concurrent tail growth at arrival.
it('resumes follow after mid-fling row remeasurement and concurrent growth at bottom', () => {
  // Arrange a detached stream with controllable time and scrollHeight.
  let now = 1000;
  const nowSpy = vi.spyOn(performance, 'now').mockImplementation(() => now);
  try {
    let scrollHeight = 1500;
    const viewport = document.createElement('div');
    Object.defineProperties(viewport, {
      clientHeight: { value: 400 },
      scrollHeight: { get: () => scrollHeight },
    });
    viewport.scrollTop = 300;
    const { result } = renderHook(() =>
      useStreamScroll({ before: false, after: false, busy: false, initialFollowing: false }, [
        'row',
      ]),
    );
    act(() => result.current.scrollerRef(viewport));

    // Act with a downward fling whose middle frame remeasures scrollHeight by >20px before landing past 250ms.
    fireEvent.touchStart(viewport, { touches: [{ clientX: 50, clientY: 300 }] });
    fireEvent.touchMove(viewport, { touches: [{ clientX: 50, clientY: 200 }] });
    now += 150;
    scrollHeight = 1620;
    viewport.scrollTop = 700;
    fireEvent.scroll(viewport);
    now += 150;
    viewport.scrollTop = 1220;
    fireEvent.scroll(viewport);
    // Assert genuine downward travel renewed the gesture window so landing at bottom resumed follow.
    expect(result.current.isFollowing()).toBe(true);
    expect(result.current.showLatest).toBe(false);

    // Act by detaching slightly above bottom, then wheeling down while scrollHeight grows in the same frame.
    fireEvent.wheel(viewport, { deltaY: -40 });
    viewport.scrollTop = 1180;
    fireEvent.scroll(viewport);
    expect(result.current.isFollowing()).toBe(false);
    fireEvent.wheel(viewport, { deltaY: 100 });
    scrollHeight = 1700;
    viewport.scrollTop = 1290;
    fireEvent.scroll(viewport);
    // Assert explicit downward arrival within the bottom tolerance resumes follow despite concurrent growth.
    expect(result.current.isFollowing()).toBe(true);
    expect(result.current.showLatest).toBe(false);
  } finally {
    nowSpy.mockRestore();
  }
});

// Micro-overflow upward ticks, empty-space clicks, automatic older backfill, and near-bottom rail moves stay consistent.
it('avoids spurious detach and Latest flashes on non-overflow, empty-space click, underfill, and near-bottom rail move', async () => {
  // Arrange a non-overflowing viewport (10px within the 20px tolerance) with automatic older backfill.
  let scrollHeight = 410;
  const viewport = document.createElement('div');
  const row = document.createElement('div');
  row.dataset.knownSize = '410';
  viewport.append(row);
  Object.defineProperties(viewport, {
    clientHeight: { value: 400 },
    scrollHeight: { get: () => scrollHeight },
  });
  Object.defineProperty(viewport, 'clientWidth', { value: 400 });
  vi.spyOn(viewport, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 400, 400));
  viewport.scrollTop = 10;
  const olderPending = deferredMove();
  const older = vi.fn(() => olderPending.promise.then(() => undefined));
  const latest = vi.fn(async () => true);
  const { result, rerender } = renderHook(
    ({ before }: { before: boolean }) =>
      useStreamScroll({ before, after: false, busy: false, older, latest }, ['row'], undefined, {
        position: { before: 0, within: 1, after: 0, indices: new Map([[1, 0]]) },
        spans: [{ start: 0, end: 1 }],
      }),
    { initialProps: { before: false } },
  );
  act(() => result.current.scrollerRef(viewport));

  // Act with an upward wheel notch on a <=20px non-overflowing range.
  fireEvent.wheel(viewport, { deltaY: -100 });
  viewport.scrollTop = 0;
  fireEvent.scroll(viewport);
  // Assert follow stays active and Latest stays hidden.
  expect(result.current.isFollowing()).toBe(true);
  expect(result.current.showLatest).toBe(false);

  // Act by growing to overflow, clicking inside the viewport content box (not a scrollbar gutter), and shifting scrollTop.
  scrollHeight = 1000;
  viewport.scrollTop = 600;
  fireEvent.scroll(viewport);
  fireEvent.mouseDown(viewport, { button: 0, clientX: 200 });
  viewport.scrollTop = 570;
  fireEvent.scroll(viewport);
  fireEvent.mouseUp(window);
  // Assert an ordinary click inside the content box does not arm a scrollbar drag or pause follow.
  expect(result.current.isFollowing()).toBe(true);

  // Act by triggering automatic older backfill while following at bottom.
  scrollHeight = 300;
  viewport.scrollTop = 0;
  rerender({ before: true });
  await act(async () => void (await new Promise(requestAnimationFrame)));
  // Assert pending automatic older backfill does not flash Latest at the bottom.
  expect(older).toHaveBeenCalledOnce();
  expect(result.current.showLatest).toBe(false);
  await act(async () => olderPending.resolve(false));

  // Act by overflowing, detaching, and moving the local rail within the bottom tolerance.
  scrollHeight = 1000;
  viewport.scrollTop = 600;
  rerender({ before: false });
  fireEvent.scroll(viewport);
  await act(async () => void (await new Promise(requestAnimationFrame)));
  fireEvent.wheel(viewport, { deltaY: -300 });
  viewport.scrollTop = 300;
  fireEvent.scroll(viewport);
  expect(result.current.isFollowing()).toBe(false);
  act(() => result.current.move(590));
  await act(async () => void (await new Promise(requestAnimationFrame)));
  // Assert moving the rail into the bottom tolerance resumes follow and pins to the bottom.
  expect(result.current.isFollowing()).toBe(true);
  expect(viewport.scrollTop).toBe(600);
  expect(result.current.showLatest).toBe(false);
});
