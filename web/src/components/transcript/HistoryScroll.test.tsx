import { act, fireEvent, screen, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { Activity } from '../../api/types';
import * as sourceFiles from '../../state/sourceFiles';
import { taskState } from '../../state/taskHistory';
import { detail } from '../../test/fixtures';
import { renderStream } from '../../test/virtual';
import { History, type HistoryPositions } from './History';
import { history } from './historyTestUtils';
import { mockScrollMetrics } from './transcriptTestUtils';

// The isolated rail reflects scroll frames without revisiting an already-mounted answer row.
it('updates the rail independently and commits drag against the current scroll range', async () => {
  // Arrange one tall answer with a scrollbar and enter detached reading mode.
  const row: Activity = {
    cursor: 1,
    kind: 'text',
    chat: { attempt_id: 1, item_id: 'answer', text: 'Tall answer' },
    created_at: '2026-01-01T00:00:00Z',
  };
  const snapshot = taskState({
    ...detail,
    task: { ...detail.task, kind: 'external', origin: 'observed', status: 'external' },
    timeline: [row],
  });
  const positions: HistoryPositions = new Map();
  const rowRender = vi.spyOn(sourceFiles, 'useTaskFiles');
  try {
    const { container } = renderStream(
      <History
        snapshot={snapshot}
        historyPosition={{ before: 0, within: 1, after: 0, indices: new Map([[1, 0]]) }}
        positions={positions}
        onSelect={vi.fn()}
        onFile={vi.fn()}
        hasMore={false}
        loadingOlder={false}
        loadOlder={vi.fn()}
      />,
    );
    await screen.findByText('Tall answer');
    const viewport = container.querySelector<HTMLElement>('.sf-timeline');
    if (!viewport) throw new Error('Missing timeline');
    mockScrollMetrics(viewport, { scrollHeight: 1000, clientHeight: 300, scrollTop: 700 });
    const scroll = (top: number) => {
      viewport.scrollTop = top;
      fireEvent.scroll(viewport);
    };
    fireEvent.wheel(viewport, { deltaY: -350 });
    scroll(350);
    const bar = await screen.findByRole('scrollbar');
    expect(bar).toHaveAttribute('aria-valuenow', '50');
    const renders = rowRender.mock.calls.length;

    // Act and assert: rail progress advances on frames without re-rendering the answer.
    for (const [top, percent] of [
      [280, '40'],
      [210, '30'],
    ] as const) {
      scroll(top);
      await act(async () => void (await new Promise(requestAnimationFrame)));
      expect(bar).toHaveAttribute('aria-valuenow', percent);
    }
    expect(rowRender).toHaveBeenCalledTimes(renders);
    expect(positions.has(snapshot.task.id)).toBe(true);

    // Act and assert: a captured thumb keeps its size until cancelled, then shows the new share.
    const thumb = screen.getByTestId('history-scroll-thumb');
    vi.spyOn(bar, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 20, 200));
    vi.spyOn(thumb, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 20, 60));
    Object.defineProperty(bar, 'setPointerCapture', { value: vi.fn() });
    const share = () => bar.style.getPropertyValue('--sf-history-share');
    const initialShare = share();
    fireEvent.pointerDown(thumb, { pointerId: 1, button: 0, clientY: 10 });
    fireEvent.pointerMove(bar, { pointerId: 1, clientY: 80 });
    Object.defineProperty(viewport, 'clientHeight', { configurable: true, value: 400 });
    scroll(210);
    await act(async () => void (await new Promise(requestAnimationFrame)));
    expect(share()).toBe(initialShare);
    fireEvent.pointerCancel(bar, { pointerId: 1 });
    expect(share()).toBe('40%');
    expect(bar).toHaveAttribute('aria-valuenow', '35');

    // Act and assert: release reads a larger range even before a new frame can measure it.
    fireEvent.pointerDown(thumb, { pointerId: 2, button: 0, clientY: 10 });
    Object.defineProperty(viewport, 'scrollHeight', { configurable: true, value: 1300 });
    fireEvent.pointerUp(bar, { pointerId: 2, clientY: 80 });
    expect(viewport.scrollTop).toBe(450);
    fireEvent.keyDown(bar, { key: 'ArrowDown' });
    expect(viewport.scrollTop).toBe(490);
    fireEvent.keyDown(bar, { key: 'End' });
    expect(positions.has(snapshot.task.id)).toBe(false);
  } finally {
    rowRender.mockRestore();
  }
});

// The timeline distinguishes an expanded group's header from its first child on reopening.
it.each(['header', 'first child'] as const)(
  'restores an expanded timeline group at its %s',
  async (row) => {
    // Arrange an expanded group near the middle of a measured timeline.
    const rows: Activity[] = Array.from({ length: 60 }, (_, cursor) => ({
      cursor,
      created_at: '2026-12-21T01:21:38Z',
      kind: cursor === 40 || cursor === 41 ? 'thinking' : 'text',
      chat: { attempt_id: 1, item_id: String(cursor), text: `Passage ${cursor}` },
    }));
    const { close, container, update } = history(rows);
    await screen.findByText('Passage 59');
    const scroll = container.querySelector<HTMLElement>('.sf-timeline');
    if (!scroll) throw new Error('Missing timeline');
    mockScrollMetrics(scroll, { scrollHeight: 3000, clientHeight: 600, scrollTop: 2400 });
    fireEvent.wheel(scroll, { deltaY: -800 });
    scroll.scrollTop = 1600;
    fireEvent.scroll(scroll);
    const group = await screen.findByRole('button', { name: /2 thoughts/ });
    fireEvent.click(group);
    const child = await screen.findByText('Passage 40', { selector: 'summary .sf-step-preview' });
    const anchor = (row === 'header' ? group : child).closest('[data-anchor]');
    if (!anchor) throw new Error('Missing reading row');
    vi.spyOn(anchor, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, -7, 300, 50));

    // Act by recording the partial row before leaving the timeline and coming back.
    fireEvent.scroll(scroll);
    close();
    update(rows);

    // Assert the restored viewport starts at the same virtual row.
    const reopened = container.querySelector<HTMLElement>('.sf-timeline');
    await waitFor(() => {
      const first = reopened?.querySelector<HTMLElement>('[data-item-index]');
      expect(first?.textContent).toContain(row === 'header' ? '2 thoughts' : 'Passage 40');
    });
  },
);

// A reader returns to the saved passage, then can move on without a correction taking them back.
it.each(['text', 'thinking'] as const)(
  'restores a saved %s passage after reopening the timeline',
  async (kind) => {
    // Arrange equally sized virtual rows with a distinct marker for each passage.
    const rows: Activity[] = Array.from({ length: 81 }, (_, cursor) => ({
      cursor,
      created_at: '2026-12-21T01:21:38Z',
      kind: cursor === 50 ? kind : 'text',
      chat: { attempt_id: 1, item_id: String(cursor), text: `Passage ${cursor}` },
    }));
    const { close, container, update } = history(rows.slice(0, -1));
    await screen.findByText('Passage 79');
    const viewport = container.querySelector<HTMLElement>('.sf-timeline');
    if (!viewport) throw new Error('Missing timeline');
    mockScrollMetrics(viewport, { scrollHeight: 3200, clientHeight: 600, scrollTop: 2600 });
    const selector = kind === 'thinking' ? 'pre' : undefined;

    // Act by scrolling up and opening the passage if it is in a step disclosure.
    fireEvent.wheel(viewport, { deltaY: -600 });
    viewport.scrollTop = 2000;
    fireEvent.scroll(viewport);
    const body = await screen.findByText('Passage 50', {
      selector: kind === 'thinking' ? 'summary .sf-step-preview' : undefined,
    });
    const passage = body.closest<HTMLElement>('[data-anchor]');
    if (!passage) throw new Error('Missing reading anchor');
    if (kind === 'thinking') {
      const summary = passage.querySelector('summary');
      if (!summary) throw new Error('Missing step disclosure');
      fireEvent.click(summary);
      await waitFor(() => {
        expect(
          screen.getByText('Passage 50', { selector: 'pre' }).closest('details'),
        ).toHaveAttribute('open');
      });
    }

    // Act by leaving the view with the passage partially scrolled and returning after an append.
    vi.spyOn(passage, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, -7, 500, 50));
    fireEvent.scroll(viewport);
    close();
    update(rows);

    // Assert the reopened window contains the saved passage, including its open disclosure.
    const restored = await screen.findByText('Passage 50', { selector });
    if (kind === 'thinking') expect(restored.closest('details')).toHaveAttribute('open');
    await waitFor(() => expect(restored).toBeVisible());
    expect(screen.queryByText('Passage 0')).not.toBeInTheDocument();
    expect(screen.queryByText('Passage 80')).not.toBeInTheDocument();

    // Act by reading an earlier passage before an activity correction retracts the saved member.
    const reopened = container.querySelector<HTMLElement>('.sf-timeline');
    if (!reopened) throw new Error('Missing reopened timeline');
    mockScrollMetrics(reopened, { scrollHeight: 3240, clientHeight: 600, scrollTop: 2000 });
    fireEvent.wheel(reopened, { deltaY: -800 });
    reopened.scrollTop = 1200;
    fireEvent.scroll(reopened);
    expect(await screen.findByText('Passage 34')).toBeVisible();
    update(rows.filter((row) => row.cursor !== 50));

    // Assert the saved offset was not replayed, then report the resulting scroll position to Virtuoso.
    expect(reopened.scrollTop).not.toBe(2000);
    fireEvent.scroll(reopened);
    expect(await screen.findByText('Passage 34')).toBeVisible();
  },
);

// Only readers at the end should move when layout measurements change.
it('follows resize until scrolling up and resumes at Latest', async () => {
  // Arrange a measured scroller and capture its resize notifications.
  const callbacks = new Map<Element, () => void>();
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(private callback: ResizeObserverCallback) {}
      observe(el: Element) {
        callbacks.set(el, () => this.callback([{ target: el } as ResizeObserverEntry], this));
      }
      disconnect() {}
      unobserve() {}
    },
  );
  try {
    const { container, findByTitle, isFollowing } = history();
    fireEvent.click(await screen.findByRole('button', { name: /2 thoughts/ }));
    await findByTitle(/Short/);
    const el = container.querySelector<HTMLElement>('.sf-timeline');
    if (!el) throw new Error('Missing timeline');
    let height = 900;
    let viewportHeight = 600;
    Object.defineProperties(el, {
      clientHeight: { get: () => viewportHeight },
      scrollHeight: { get: () => height },
    });
    await new Promise(requestAnimationFrame);
    el.scrollTop = 300;
    fireEvent.scroll(el);
    const footer = screen.getByText('Pending message').closest('article')?.parentElement;
    if (!footer) throw new Error('Missing footer');
    Object.defineProperty(footer, 'offsetParent', { value: el });
    const notifyFooter = callbacks.get(footer);
    if (!notifyFooter) throw new Error('Missing footer resize observation');
    const footerRect = vi.spyOn(footer, 'getBoundingClientRect');
    footerRect.mockReturnValue(new DOMRect(0, 0, 500, 0));
    await act(async () => {
      notifyFooter();
      await new Promise(requestAnimationFrame);
      await new Promise(requestAnimationFrame);
    });

    // Act grow only the footer. Without a notification the new height is silent.
    footerRect.mockReturnValue(new DOMRect(0, 0, 500, 80));
    height = 980;
    await act(async () => {
      await new Promise(requestAnimationFrame);
      await new Promise(requestAnimationFrame);
    });
    // Assert no already queued work pinned to the new height.
    expect(el.scrollTop).toBe(300);

    // Act deliver only the footer measurement, without dispatching a scroll event.
    act(notifyFooter);
    // Assert the footer notification pins to the new bottom.
    await waitFor(() => expect(el.scrollTop).toBe(380));
    // Act shrink the viewport during delivery.
    viewportHeight = 560;
    callbacks.get(el)?.();
    // Assert follow survives that independent measurement too.
    await waitFor(() => expect(el.scrollTop).toBe(420));
    // Act shrink scrollHeight (layout clamp when pending footer unmounts) while following.
    height = 900;
    el.scrollTop = 320;
    fireEvent.scroll(el);
    // Assert layout clamp does not cancel follow.
    expect(isFollowing()).toBe(true);
    // Act: the footer disappears and its replacement grows before the clamp's scroll event.
    height = 820;
    el.scrollTop = height - viewportHeight;
    height = 980;
    callbacks.get(el)?.();
    fireEvent.scroll(el);
    // Assert: the queued follow still brings the replacement into view.
    await waitFor(() => expect(el.scrollTop).toBe(420));
    expect(isFollowing()).toBe(true);
    // Act: a late virtualizer correction moves the offset up after the previous pin has run.
    await new Promise(requestAnimationFrame);
    el.scrollTop = 320;
    fireEvent.scroll(el);
    // Assert: geometry alone does not detach, and the next frame restores the latest content.
    await waitFor(() => expect(el.scrollTop).toBe(420));
    expect(isFollowing()).toBe(true);
    // Act: scroll away while another pin is pending, then resize again.
    viewportHeight = 540;
    callbacks.get(el)?.();
    fireEvent.wheel(el, { deltaY: -320 });
    el.scrollTop = 100;
    fireEvent.scroll(el);
    viewportHeight = 600;
    height = 1100;
    callbacks.get(el)?.();
    // Assert the passage is preserved past the scheduled frame.
    await new Promise(requestAnimationFrame);
    expect(isFollowing()).toBe(false);
    expect(el.scrollTop).toBe(100);
    // Act return to the bottom.
    fireEvent.wheel(el, { deltaY: 400 });
    el.scrollTop = 500;
    fireEvent.scroll(el);
    // Assert following is restored.
    expect(isFollowing()).toBe(true);
  } finally {
    vi.unstubAllGlobals();
  }
});

// Only downward input resumes follow within 20px of bottom after silent growth.
it.each([false, true])(
  'handles silent timeline growth with downward wheel input = %s',
  async (wheel) => {
    // Arrange a history timeline paused 10px above bottom (scrollHeight 1200, clientHeight 600, max 600, top 590).
    const { container, findByTitle, isFollowing } = history();
    fireEvent.click(await screen.findByRole('button', { name: /2 thoughts/ }));
    await findByTitle(/Short/);
    const el = container.querySelector<HTMLElement>('.sf-timeline');
    if (!el) throw new Error('Missing timeline');
    let height = 1200;
    Object.defineProperties(el, {
      clientHeight: { value: 600 },
      scrollHeight: { get: () => height, configurable: true },
    });
    await new Promise(requestAnimationFrame);
    el.scrollTop = 600;
    fireEvent.scroll(el);

    // Act by pausing follow with a small upward drag.
    fireEvent.mouseDown(el, { button: 0 });
    el.scrollTop = 590;
    fireEvent.scroll(el);
    fireEvent.mouseUp(window);
    expect(isFollowing()).toBe(false);
    fireEvent(el, new Event('scrollend'));

    // Act after silent growth, either returning toward the tail or compensating without user input.
    height = 1240;
    if (wheel) fireEvent.wheel(el, { deltaY: 40 });
    el.scrollTop = 630;
    fireEvent.scroll(el);
    // Assert only the genuine gesture resumes follow.
    expect(isFollowing()).toBe(wheel);
  },
);

// A small wheel nudge and viewport clamp do not detach Main Chat from later growth.
it('follows new content after a small wheel nudge and viewport clamp', async () => {
  // Arrange a history timeline following at the bottom.
  const rows: Activity[] = [
    {
      cursor: 1,
      created_at: '2026-12-21T01:21:38Z',
      kind: 'text',
      chat: { attempt_id: 1, item_id: 'a', text: 'Answer' },
    },
  ];
  const { container, isFollowing, update } = history(rows);
  const el = container.querySelector<HTMLElement>('.sf-timeline');
  if (!el) throw new Error('Missing timeline');
  let height = 1000;
  let clientHeight = 400;
  Object.defineProperties(el, {
    clientHeight: { get: () => clientHeight },
    scrollHeight: { get: () => height },
  });
  el.scrollTop = 600;
  fireEvent.scroll(el);

  // Act with a small upward wheel tick and a scroll within 20px of the bottom.
  fireEvent.wheel(el, { deltaY: -10 });
  el.scrollTop = 590;
  fireEvent.scroll(el);
  expect(screen.queryByRole('button', { name: 'Jump to top' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Jump to latest' })).toBeNull();

  // Act by enlarging the viewport to clamp the small offset to the bottom, then append.
  clientHeight = 420;
  el.scrollTop = 580;
  fireEvent.scroll(el);
  height = 1200;
  update([
    ...rows,
    {
      cursor: 2,
      created_at: '2026-12-21T01:21:40Z',
      kind: 'text',
      chat: { attempt_id: 1, item_id: 'b', text: 'More' },
    },
  ]);
  await act(async () => {
    await new Promise(requestAnimationFrame);
  });

  // Assert the append is pinned and there is no need to jump back to the live tail.
  expect(el.scrollTop).toBe(780);
  expect(isFollowing()).toBe(true);
  expect(screen.queryByRole('button', { name: 'Jump to latest' })).toBeNull();
});

// Streaming growth on an existing row keeps Latest available and updates the Top control.
it('remeasures floating scroll controls when a row grows while paused near bottom', async () => {
  // Arrange a single-page history timeline at the live tail.
  const rows: Activity[] = [
    {
      cursor: 1,
      created_at: '2026-12-21T01:21:38Z',
      kind: 'text',
      chat: { attempt_id: 1, item_id: 'a', text: 'Answer' },
    },
  ];
  const { container, update } = history(rows);
  const el = container.querySelector<HTMLElement>('.sf-timeline');
  if (!el) throw new Error('Missing timeline');
  let height = 1000;
  Object.defineProperties(el, {
    clientHeight: { get: () => 400 },
    scrollHeight: { get: () => height },
  });
  el.scrollTop = 600;
  fireEvent.scroll(el);
  // Act with a deliberate upward key and a small native offset.
  fireEvent.keyDown(el, { key: 'ArrowUp' });
  el.scrollTop = 590;
  fireEvent.scroll(el);
  // Assert Latest is available immediately, even though Top stays hidden near the bottom.
  expect(screen.queryByRole('button', { name: 'Jump to top' })).toBeNull();
  expect(screen.getByRole('button', { name: 'Jump to latest' })).toBeVisible();

  // Act by growing scrollHeight on one update and immediately receiving another streaming update in the same frame.
  height = 1200;
  update([
    {
      cursor: 1,
      created_at: '2026-12-21T01:21:38Z',
      kind: 'text',
      chat: { attempt_id: 1, item_id: 'a', text: 'Answer\n\nStreamed continuation' },
    },
  ]);
  update([
    {
      cursor: 1,
      created_at: '2026-12-21T01:21:38Z',
      kind: 'text',
      chat: { attempt_id: 1, item_id: 'a', text: 'Answer\n\nStreamed continuation!' },
    },
  ]);
  await act(async () => {
    await new Promise(requestAnimationFrame);
  });

  // Assert both floating navigation controls appear even without a user scroll event.
  expect(screen.getByRole('button', { name: 'Jump to top' })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Jump to latest' })).toBeVisible();
});

// Shrinking scrollHeight that clamps scrollTop to newMax while paused must not re-enable follow.
it('does not re-enable follow when scrollHeight shrinks to clamp scrollTop, and resumes when scrolling down', async () => {
  // Arrange a history timeline scrolled away from bottom so follow is paused.
  const rows: Activity[] = [
    {
      cursor: 1,
      created_at: '2026-12-21T01:21:38Z',
      kind: 'text',
      chat: { attempt_id: 1, item_id: 'a', text: 'Answer' },
    },
  ];
  const { container, isFollowing, update } = history(rows);
  const el = container.querySelector<HTMLElement>('.sf-timeline');
  if (!el) throw new Error('Missing timeline');
  let height = 2000;
  Object.defineProperties(el, {
    clientHeight: { get: () => 400 },
    scrollHeight: { get: () => height },
  });
  el.scrollTop = 1600;
  fireEvent.scroll(el);
  fireEvent.wheel(el, { deltaY: -600 });
  el.scrollTop = 1000;
  fireEvent.scroll(el);
  expect(isFollowing()).toBe(false);

  // Act by shrinking scrollHeight so the browser clamps scrollTop down to newMax (bottom === 0).
  height = 1100;
  el.scrollTop = 700;
  fireEvent.scroll(el);

  // Act by appending a new row and letting any queued follow frame run.
  height = 1500;
  update([
    ...rows,
    {
      cursor: 2,
      created_at: '2026-12-21T01:21:40Z',
      kind: 'text',
      chat: { attempt_id: 1, item_id: 'b', text: 'New' },
    },
  ]);
  await act(async () => {
    await new Promise(requestAnimationFrame);
  });

  // Assert follow was not re-enabled by the shrink clamp.
  expect(isFollowing()).toBe(false);
  expect(el.scrollTop).toBe(700);

  // Act by scrolling downward to the bottom.
  fireEvent.keyDown(el, { key: 'End' });
  el.scrollTop = 1100;
  fireEvent.scroll(el);

  // Assert follow resumes on genuine downward arrival at the bottom.
  expect(isFollowing()).toBe(true);
});

// Scrolling upward away from bottom still pauses follow even when scrollHeight shrinks simultaneously.
it('pauses follow when scrolling upward away from bottom while scrollHeight shrinks', async () => {
  // Arrange a history timeline following at the bottom.
  const rows: Activity[] = [
    {
      cursor: 1,
      created_at: '2026-12-21T01:21:38Z',
      kind: 'text',
      chat: { attempt_id: 1, item_id: 'a', text: 'Answer' },
    },
  ];
  const { container, isFollowing } = history(rows);
  const el = container.querySelector<HTMLElement>('.sf-timeline');
  if (!el) throw new Error('Missing timeline');
  let height = 2000;
  Object.defineProperties(el, {
    clientHeight: { get: () => 400 },
    scrollHeight: { get: () => height },
  });
  el.scrollTop = 1600;
  fireEvent.scroll(el);

  // Act by shrinking scrollHeight while dragging upward further than the shrink.
  fireEvent.mouseDown(el, { button: 0 });
  height = 1800;
  el.scrollTop = 1200;
  fireEvent.scroll(el);
  fireEvent.mouseUp(window);

  // Assert follow is paused immediately.
  expect(isFollowing()).toBe(false);
});

// Single-click Jump to latest settles to the real bottom even as unmeasured tail items grow scrollHeight.
it('settles Jump to latest to the true bottom on one click while height grows, and still yields to user scroll up', async () => {
  // Arrange a history timeline scrolled partway up with Jump to latest visible.
  const rows: Activity[] = [
    {
      cursor: 1,
      created_at: '2026-12-21T01:21:38Z',
      kind: 'text',
      chat: { attempt_id: 1, item_id: 'a', text: 'Answer' },
    },
  ];
  const { container, isFollowing } = history(rows);
  const el = container.querySelector<HTMLElement>('.sf-timeline');
  if (!el) throw new Error('Missing timeline');
  let height = 1000;
  Object.defineProperties(el, {
    clientHeight: { get: () => 400 },
    scrollHeight: { get: () => height },
  });
  el.scrollTop = 600;
  fireEvent.scroll(el);
  fireEvent.wheel(el, { deltaY: -500 });
  el.scrollTop = 100;
  fireEvent.scroll(el);
  expect(isFollowing()).toBe(false);
  const latest = await screen.findByRole('button', { name: 'Jump to latest' });

  // Act by clicking Jump to latest once, then simulating Virtuoso landing short and measuring taller tail rows.
  fireEvent.click(latest);
  el.scrollTop = 550;
  fireEvent.scroll(el);
  height = 1400;
  el.scrollTop = 520;
  fireEvent.scroll(el);
  await act(async () => {
    await new Promise(requestAnimationFrame);
    await new Promise(requestAnimationFrame);
  });

  // Assert one click resumes follow, reaches the updated bottom, and hides Jump to latest.
  expect(isFollowing()).toBe(true);
  expect(el.scrollTop).toBe(1000);
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Jump to latest' })).toBeNull());

  // Act by scrolling away, clicking Jump to latest again, and immediately interrupting with an upward wheel gesture.
  fireEvent.wheel(el, { deltaY: -500 });
  el.scrollTop = 100;
  fireEvent.scroll(el);
  const latestAgain = await screen.findByRole('button', { name: 'Jump to latest' });
  fireEvent.click(latestAgain);
  fireEvent.wheel(el, { deltaY: -30 });
  el.scrollTop = 80;
  fireEvent.scroll(el);
  await act(async () => {
    await new Promise(requestAnimationFrame);
  });

  // Assert genuine user upward input cancels the tail jump immediately.
  expect(isFollowing()).toBe(false);
  expect(el.scrollTop).toBe(80);
});
