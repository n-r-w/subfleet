import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { TranscriptEntry } from '../../api/types';
import { renderStream as render } from '../../test/virtual';
import { type TranscriptPosition, TranscriptView } from './TranscriptView';
import { makeEntry, mockScrollMetrics } from './transcriptTestUtils';

// Opening an attached transcript while following ignores any previous reading anchor.
it.each([false, true])(
  'opens an attached transcript at the live end (saved: %s)',
  async (saved) => {
    // Arrange a compact overflowing cut with a unique row at each edge.
    const entries = Array.from({ length: 50 }, (_, index) =>
      makeEntry(index + 1, { kind: 'answer', text: `Message ${index + 1}` }),
    );
    const positions = new Map(
      saved ? [['fresh', { anchor: '1', offset: 0, top: 0, autoFollow: true, overrides: {} }]] : [],
    );
    // Act by opening the session after fresh data has already arrived.
    render(
      <TranscriptView
        sessionId="fresh"
        entries={entries}
        subagentRoles={{}}
        positions={positions}
      />,
    );
    const viewport = screen.getByTestId('transcript-scroll-container');

    // Assert the measured virtual window renders the last row, not the head.
    await waitFor(() => expect(viewport.querySelector('[data-cursor="50"]')).not.toBeNull());
    expect(viewport.querySelector('[data-cursor="1"]')).toBeNull();
  },
);

// A detached transcript opens at its saved member or physical fallback, then leaves the reader in control.
it.each(['50', 'missing', '', undefined])(
  'restores a detached transcript only on opening (saved member: %s)',
  async (anchor) => {
    // Arrange a saved position and a cut with a different marker at every row.
    const entries = Array.from({ length: 80 }, (_, index) =>
      makeEntry(index + 1, { kind: 'answer', text: `Passage ${index + 1}` }),
    );
    const positions = new Map<string, TranscriptPosition>([
      ['detached', { anchor, top: 2000, offset: 0, autoFollow: false, overrides: {} }],
    ]);
    const pane = (cut: TranscriptEntry[]) => (
      <TranscriptView sessionId="detached" entries={cut} subagentRoles={{}} positions={positions} />
    );

    // Act by reopening the transcript.
    const { rerender } = render(pane(entries));
    const viewport = screen.getByTestId('transcript-scroll-container');

    // Assert a resolvable member is shown; without one the saved physical offset is restored.
    if (anchor === '50') {
      const restored = await screen.findByText('Passage 50');
      await waitFor(() => expect(restored).toBeVisible());
      expect(screen.queryByText('Passage 1')).not.toBeInTheDocument();
    } else {
      expect(viewport.scrollTop).toBe(2000);
    }

    // Act by reading an earlier passage while a later member is withdrawn from the loaded cut.
    mockScrollMetrics(viewport, { scrollHeight: 3200, clientHeight: 600, scrollTop: 2000 });
    fireEvent.wheel(viewport, { deltaY: -800 });
    viewport.scrollTop = 1200;
    fireEvent.scroll(viewport);
    expect(await screen.findByText('Passage 34')).toBeVisible();
    rerender(pane(entries.filter((entry) => entry.index !== 50)));

    // Assert the saved offset was not replayed, then report the resulting scroll position to Virtuoso.
    expect(viewport.scrollTop).not.toBe(2000);
    fireEvent.scroll(viewport);
    expect(await screen.findByText('Passage 34')).toBeVisible();
  },
);

// A long transcript renders a viewport-sized subset and separates forward paging from jumping to latest.
it('virtualizes both cuts and routes head, adjacent, and live-tail navigation independently', async () => {
  // Arrange distant pages of collapsed thinking rows in a measured viewport.
  const older = vi.fn();
  const newer = vi.fn();
  const top = vi.fn(async () => true);
  const latest = vi.fn(async () => true).mockResolvedValueOnce(false);
  const positions = new Map<string, TranscriptPosition>();
  const entries = Array.from({ length: 200 }, (_, index) =>
    makeEntry(index + 1, { kind: 'thinking', text: `Passage ${index + 1}` }),
  );
  const head = Array.from({ length: 200 }, (_, index) =>
    makeEntry(index + 1, { kind: 'answer', text: `Archived reply ${index + 1}` }),
  );
  const live = Array.from({ length: 200 }, (_, index) =>
    makeEntry(index + 401, { kind: 'answer', text: `Live reply ${index + 1}` }),
  );
  const pane = (cut: 'initial' | 'head' | 'live', pagingError?: Error) => (
    <TranscriptView
      sessionId="s"
      entries={cut === 'head' ? head : cut === 'live' ? live : entries}
      subagentRoles={{}}
      positions={positions}
      pagingError={pagingError}
      pages={{
        before: cut !== 'head',
        after: cut === 'head',
        busy: false,
        older,
        newer,
        top,
        latest,
      }}
    />
  );
  const { rerender, unmount } = render(pane('initial'));
  const viewport = () => screen.getByTestId('transcript-scroll-container');
  expect(viewport().querySelectorAll('article')).toHaveLength(0);
  fireEvent.click(await screen.findByRole('button', { name: /200 thoughts/ }));
  expect(viewport().querySelectorAll('article').length).toBeLessThan(entries.length);
  expect(viewport().querySelectorAll('article').length).toBeGreaterThan(0);
  expect(screen.queryByRole('button', { name: /expand all|collapse all/ })).toBeNull();

  // Act by jumping from the middle to the true head, then requesting an adjacent newer page.
  mockScrollMetrics(viewport(), { scrollHeight: 1000, clientHeight: 400, scrollTop: 600 });
  fireEvent.wheel(viewport(), { deltaY: -400 });
  viewport().scrollTop = 200;
  fireEvent.scroll(viewport());
  fireEvent.click(await screen.findByRole('button', { name: 'Jump to top' }));
  await waitFor(() => expect(top).toHaveBeenCalledOnce());
  rerender(pane('head'));
  mockScrollMetrics(viewport(), { scrollHeight: 1000, clientHeight: 400, scrollTop: 0 });
  fireEvent.scroll(viewport());
  viewport().scrollTop = 600;
  fireEvent.scroll(viewport());
  expect(newer).not.toHaveBeenCalled();
  // Act by intentionally continuing from the edge.
  fireEvent.keyDown(viewport(), { key: 'PageDown' });
  await waitFor(() => expect(newer).toHaveBeenCalledOnce());
  expect(latest).not.toHaveBeenCalled();

  // Arrange a visible archived passage at the current offset.
  expect(await within(viewport()).findByText('Archived reply 18')).toBeVisible();
  // Act by jumping across skipped pages while the live page request fails.
  fireEvent.click(await screen.findByRole('button', { name: 'Jump to latest' }));
  await waitFor(() => expect(latest).toHaveBeenCalledOnce());
  rerender(pane('head', new Error('Offline')));
  // Assert the failed request preserved the current passage and offset without draining skipped pages.
  expect(within(viewport()).getByText('Archived reply 18')).toBeVisible();
  expect(viewport().scrollTop).toBe(600);
  expect(newer).toHaveBeenCalledOnce();
  expect(older).not.toHaveBeenCalled();

  // Act by retrying the direct jump and delivering the requested live cut.
  await act(async () => {
    fireEvent.click(within(screen.getByRole('alert')).getByRole('button'));
  });
  await waitFor(() => expect(latest).toHaveBeenCalledTimes(2));
  rerender(pane('live'));
  // Assert the live end is shown and follow intent persists when the view closes.
  await waitFor(() => expect(within(viewport()).getByText('Live reply 200')).toBeVisible());
  unmount();
  expect(positions.get('s')?.autoFollow).toBe(true);
});

describe('TranscriptView folding and auto-follow', () => {
  // Verifies auto-follow scrolls on arrival at bottom, pauses on user scroll-up, and resumes on Jump to live tail.
  it('auto-follows at bottom, pauses on user scroll-up, and resumes via Jump to live tail', async () => {
    // Arrange a transcript whose content extends beyond the viewport.
    const entries = [makeEntry(0, { text: 'first' }), makeEntry(1, { text: 'second' })];
    const { rerender } = render(
      <TranscriptView sessionId="sf-1" entries={entries} subagentRoles={{}} />,
    );

    const scroller = screen.getByTestId('transcript-scroll-container');
    mockScrollMetrics(scroller, { scrollHeight: 1000, clientHeight: 400, scrollTop: 600 });

    // Act by appending an entry while following.
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1200 });
    rerender(
      <TranscriptView
        sessionId="sf-1"
        entries={[...entries, makeEntry(2, { text: 'third' })]}
        subagentRoles={{}}
      />,
    );
    // Assert the viewport reaches the new bottom after measurement.
    await waitFor(() => expect(scroller.scrollTop).toBe(800));
    expect(screen.queryByRole('button', { name: /latest/i })).not.toBeInTheDocument();

    // Act by scrolling up well beyond the bottom threshold.
    fireEvent.wheel(scroller, { deltaY: -600 });
    scroller.scrollTop = 200;
    fireEvent.scroll(scroller);

    // Assert Latest button appears and incoming entries do not jump scrollTop.
    const jumpButton = screen.getByRole('button', { name: /latest/i });
    expect(jumpButton).toBeVisible();
    expect(screen.getByRole('button', { name: 'Jump to top' })).toBeVisible();

    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1500 });
    rerender(
      <TranscriptView
        sessionId="sf-1"
        entries={[...entries, makeEntry(2, { text: 'third' }), makeEntry(3, { text: 'fourth' })]}
        subagentRoles={{}}
      />,
    );
    expect(scroller.scrollTop).toBe(200);

    // Act click Latest -> scrolls to bottom and hides the button.
    fireEvent.click(jumpButton);
    // Assert the jump reaches the latest content after layout.
    await waitFor(() => expect(scroller.scrollTop).toBe(1100));
    expect(screen.queryByRole('button', { name: /latest/i })).not.toBeInTheDocument();
  });

  // Shrinking a viewport keeps tail followers pinned without moving paused readers.
  it('repins the transcript on viewport shrink only while following', async () => {
    // Arrange stable rows and a viewport observer with browser-like scroll clamping.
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
      render(
        <TranscriptView
          sessionId="resize"
          entries={[makeEntry(1, { kind: 'answer', text: 'Latest reply' })]}
          subagentRoles={{}}
        />,
      );
      await screen.findByText('Latest reply');
      const viewport = screen.getByTestId('transcript-scroll-container');
      let height = 600;
      let top = 600;
      Object.defineProperties(viewport, {
        clientHeight: { get: () => height },
        scrollHeight: { value: 1200 },
        scrollTop: {
          get: () => top,
          set: (value: number) => {
            top = Math.min(value, 1200 - height);
          },
        },
      });
      fireEvent.scroll(viewport);

      // Act by shrinking the viewport while following.
      height = 500;
      act(() => callbacks.get(viewport)?.());
      // Assert the new tail stays visible with unchanged rows.
      await waitFor(() => expect(viewport.scrollTop).toBe(700));
      expect(screen.queryByRole('button', { name: /latest/i })).toBeNull();

      // Act by leaving the tail and shrinking again.
      fireEvent.wheel(viewport, { deltaY: -100 });
      viewport.scrollTop = 600;
      fireEvent.scroll(viewport);
      height = 400;
      act(() => callbacks.get(viewport)?.());
      // Assert the paused reader stays put after measurement.
      await act(async () => {
        await new Promise(requestAnimationFrame);
      });
      expect(viewport.scrollTop).toBe(600);
      expect(screen.getByRole('button', { name: /latest/i })).toBeVisible();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  // In-place changes to both the tail and earlier rows keep the current tail in view.
  it('re-scrolls to bottom on in-place subagent_wait result growth and earlier entry updates while auto-follow is active', async () => {
    // Arrange a pending wait entry and a command above it.
    const earlierTool = makeEntry(0, {
      kind: 'tool',
      tool_name: 'run_command',
      tool_state: 'pending',
      detail: 'initial',
    });
    const waitEntry = makeEntry(1, {
      kind: 'subagent',
      status: 'info',
      subagent: {
        op: 'subagent_wait',
        state: 'pending',
        session_ids: ['child-1'],
        list_parsed: false,
        wait_parsed: false,
        wait_timeout: false,
        status_parsed: false,
      },
    });

    const { rerender } = render(
      <TranscriptView
        sessionId="sf-inplace"
        entries={[earlierTool, waitEntry]}
        subagentRoles={{}}
      />,
    );

    const scroller = screen.getByTestId('transcript-scroll-container');
    mockScrollMetrics(scroller, { scrollHeight: 800, clientHeight: 400, scrollTop: 400 });

    // Act update expanded subagent_wait entry in place with wait_results (same entry count, same text/result fields).
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1150 });
    const updatedWait: TranscriptEntry = {
      ...waitEntry,
      status: 'success',
      subagent: {
        op: 'subagent_wait',
        state: 'succeeded',
        session_ids: ['child-1'],
        list_parsed: false,
        wait_parsed: true,
        wait_timeout: false,
        status_parsed: false,
        wait_results: [{ id: 'child-1', outcome: 'completed', response: 'Detailed report body' }],
      },
    };
    rerender(
      <TranscriptView
        sessionId="sf-inplace"
        entries={[earlierTool, updatedWait]}
        subagentRoles={{ 'child-1': 'investigator' }}
      />,
    );

    // Assert the viewport sticks to the end of the expanded wait.
    await waitFor(() => expect(scroller.scrollTop).toBe(750));

    // Act update an earlier non-final entry's detail in place.
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1400 });
    rerender(
      <TranscriptView
        sessionId="sf-inplace"
        entries={[
          { ...earlierTool, tool_state: 'succeeded', detail: 'expanded output' },
          updatedWait,
        ]}
        subagentRoles={{ 'child-1': 'investigator' }}
      />,
    );

    // Assert scrollTop again followed the grown scrollHeight.
    await waitFor(() => expect(scroller.scrollTop).toBe(1000));
  });

  // A gentle upward wheel tick within 20px of bottom cancels live follow immediately.
  it('cancels auto-follow on a gentle upward wheel tick within the bottom threshold', async () => {
    // Arrange a transcript positioned at the bottom with auto-follow active.
    const first = makeEntry(0, { kind: 'prompt', text: 'First' });
    const second = makeEntry(1, { kind: 'answer', text: 'Answer' });
    const { rerender } = render(
      <TranscriptView sessionId="sf-wheel" entries={[first, second]} subagentRoles={{}} />,
    );
    const scroller = screen.getByTestId('transcript-scroll-container');
    mockScrollMetrics(scroller, { scrollHeight: 1000, clientHeight: 400, scrollTop: 600 });
    fireEvent.scroll(scroller);

    // Act with a small upward wheel tick and a 10px scroll inside the 20px bottom tolerance.
    fireEvent.wheel(scroller, { deltaY: -10 });
    scroller.scrollTop = 590;
    fireEvent.scroll(scroller);

    // Act by appending a new entry and growing scrollHeight.
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1200 });
    rerender(
      <TranscriptView
        sessionId="sf-wheel"
        entries={[first, second, makeEntry(2, { kind: 'answer', text: 'More' })]}
        subagentRoles={{}}
      />,
    );

    // Assert the viewport stays at 590 after growth.
    await act(async () => {
      await new Promise(requestAnimationFrame);
    });
    expect(scroller.scrollTop).toBe(590);
  });

  // Shrinking scrollHeight that clamps scrollTop to newMax while paused must not re-enable follow.
  it('does not re-enable auto-follow when scrollHeight shrinks to clamp scrollTop, and resumes when scrolling down', async () => {
    // Arrange a transcript scrolled away from bottom so auto-follow is paused.
    const first = makeEntry(0, { kind: 'prompt', text: 'First' });
    const second = makeEntry(1, { kind: 'answer', text: 'Answer' });
    const { rerender } = render(
      <TranscriptView sessionId="sf-shrink" entries={[first, second]} subagentRoles={{}} />,
    );
    const scroller = screen.getByTestId('transcript-scroll-container');
    mockScrollMetrics(scroller, { scrollHeight: 2000, clientHeight: 400, scrollTop: 1600 });
    fireEvent.scroll(scroller);

    fireEvent.wheel(scroller, { deltaY: -600 });
    scroller.scrollTop = 1000;
    fireEvent.scroll(scroller);

    // Act by shrinking scrollHeight so the browser clamps scrollTop down to newMax (bottom === 0).
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1100 });
    scroller.scrollTop = 700;
    fireEvent.scroll(scroller);

    // Act by growing the list again.
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1500 });
    rerender(
      <TranscriptView
        sessionId="sf-shrink"
        entries={[first, second, makeEntry(2, { kind: 'answer', text: 'New' })]}
        subagentRoles={{}}
      />,
    );

    // Assert follow remained paused after growth.
    await act(async () => {
      await new Promise(requestAnimationFrame);
    });
    expect(scroller.scrollTop).toBe(700);

    // Act by genuinely scrolling downward to the bottom and then appending another entry.
    fireEvent.keyDown(scroller, { key: 'End' });
    scroller.scrollTop = 1100;
    fireEvent.scroll(scroller);
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1700 });
    rerender(
      <TranscriptView
        sessionId="sf-shrink"
        entries={[
          first,
          second,
          makeEntry(2, { kind: 'answer', text: 'New' }),
          makeEntry(3, { kind: 'answer', text: 'Latest' }),
        ]}
        subagentRoles={{}}
      />,
    );

    // Assert follow resumed and tracked the new bottom.
    await waitFor(() => expect(scroller.scrollTop).toBe(1300));
  });

  // Scrolling upward away from bottom still pauses follow even when scrollHeight shrinks simultaneously.
  it('pauses auto-follow when scrolling upward away from bottom while scrollHeight shrinks', async () => {
    // Arrange a transcript following at the bottom.
    const first = makeEntry(0, { kind: 'prompt', text: 'First' });
    const second = makeEntry(1, { kind: 'answer', text: 'Answer' });
    const { rerender } = render(
      <TranscriptView sessionId="sf-dual" entries={[first, second]} subagentRoles={{}} />,
    );
    const scroller = screen.getByTestId('transcript-scroll-container');
    mockScrollMetrics(scroller, { scrollHeight: 2000, clientHeight: 400, scrollTop: 1600 });
    fireEvent.scroll(scroller);

    // Act by shrinking scrollHeight while dragging upward further than the shrink.
    fireEvent.mouseDown(scroller, { button: 0 });
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1800 });
    scroller.scrollTop = 1200;
    fireEvent.scroll(scroller);
    fireEvent.mouseUp(window);

    // Act by appending new content.
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 2200 });
    rerender(
      <TranscriptView
        sessionId="sf-dual"
        entries={[first, second, makeEntry(2, { kind: 'answer', text: 'More' })]}
        subagentRoles={{}}
      />,
    );

    // Assert follow stayed paused at 1200.
    await act(async () => {
      await new Promise(requestAnimationFrame);
    });
    expect(scroller.scrollTop).toBe(1200);
  });

  // The same bottom geometry resumes following only after genuine downward input.
  it.each([false, true])('handles silent growth with downward wheel input = %s', async (wheel) => {
    // Arrange a transcript paused 5px above the bottom within one virtual row span (605..635 stays inside row 12).
    const initial = Array.from({ length: 25 }, (_, i) =>
      makeEntry(i, { kind: 'answer', text: `Answer ${i}` }),
    );
    const setViewport = vi.fn();
    const { rerender } = render(
      <TranscriptView
        sessionId="sf-comp"
        entries={initial}
        subagentRoles={{}}
        setViewport={setViewport}
      />,
    );
    const scroller = screen.getByTestId('transcript-scroll-container');
    await waitFor(() =>
      expect(scroller.querySelectorAll('[data-member]').length).toBeGreaterThan(0),
    );
    mockScrollMetrics(scroller, { scrollHeight: 1010, clientHeight: 400, scrollTop: 610 });
    const rectSpy = vi
      .spyOn(HTMLElement.prototype, 'getBoundingClientRect')
      .mockImplementation(function (this: HTMLElement) {
        return this === scroller ? new DOMRect(0, 0, 500, 400) : new DOMRect(0, 0, 500, 100);
      });
    try {
      fireEvent.scroll(scroller);

      fireEvent.wheel(scroller, { deltaY: -5 });
      scroller.scrollTop = 605;
      fireEvent.scroll(scroller);

      // Act after silent growth, either returning toward the tail or compensating without user input.
      Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1040 });
      if (wheel) fireEvent.wheel(scroller, { deltaY: 30 });
      scroller.scrollTop = 635;
      fireEvent.scroll(scroller);

      // Assert viewport consumers immediately see the updated follow state before any new rows arrive.
      expect(setViewport.mock.calls.at(-1)?.[2]).toBe(wheel);

      // Act by appending new content.
      Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1300 });
      rerender(
        <TranscriptView
          sessionId="sf-comp"
          entries={[...initial, makeEntry(25, { kind: 'answer', text: 'More' })]}
          subagentRoles={{}}
          setViewport={setViewport}
        />,
      );

      // Assert only the genuine gesture resumed follow and caught the append.
      await act(async () => {
        await new Promise(requestAnimationFrame);
      });
      expect(scroller.scrollTop).toBe(wheel ? 900 : 635);
    } finally {
      rectSpy.mockRestore();
    }
  });

  // A small upward scrollbar drag pauses follow so subsequent appends preserve reading position.
  it('pauses auto-follow on a small upward scrollbar drag', async () => {
    // Arrange a transcript following at the bottom.
    const first = makeEntry(0, { kind: 'prompt', text: 'First' });
    const second = makeEntry(1, { kind: 'answer', text: 'Answer' });
    const { rerender } = render(
      <TranscriptView sessionId="sf-drag" entries={[first, second]} subagentRoles={{}} />,
    );
    const scroller = screen.getByTestId('transcript-scroll-container');
    mockScrollMetrics(scroller, { scrollHeight: 1000, clientHeight: 400, scrollTop: 600 });
    fireEvent.scroll(scroller);

    // Act with a 10px upward scrollbar drag.
    fireEvent.mouseDown(scroller, { button: 0 });
    scroller.scrollTop = 590;
    fireEvent.scroll(scroller);
    fireEvent.mouseUp(window);

    // Act by appending new content.
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1200 });
    rerender(
      <TranscriptView
        sessionId="sf-drag"
        entries={[first, second, makeEntry(2, { kind: 'answer', text: 'More' })]}
        subagentRoles={{}}
      />,
    );

    // Assert reading position stayed at 590.
    await act(async () => {
      await new Promise(requestAnimationFrame);
    });
    expect(scroller.scrollTop).toBe(590);
  });

  // Single-click Jump to latest on an attached transcript settles through tail height growth and yields to user scroll up.
  it('settles Jump to latest on one click when attached tail items grow and yields to user scroll up', async () => {
    // Arrange an attached transcript scrolled away from the bottom with Jump to latest visible.
    const latest = vi.fn(async () => true);
    const first = makeEntry(0, { kind: 'prompt', text: 'First' });
    const second = makeEntry(1, { kind: 'answer', text: 'Answer' });
    const { rerender } = render(
      <TranscriptView
        sessionId="sf-jump-settle"
        entries={[first, second]}
        subagentRoles={{}}
        pages={{ before: true, after: false, busy: false, latest }}
      />,
    );
    const scroller = screen.getByTestId('transcript-scroll-container');
    let height = 1000;
    Object.defineProperties(scroller, {
      clientHeight: { configurable: true, get: () => 400 },
      scrollHeight: { configurable: true, get: () => height },
    });
    scroller.scrollTop = 600;
    fireEvent.scroll(scroller);
    fireEvent.wheel(scroller, { deltaY: -500 });
    scroller.scrollTop = 100;
    fireEvent.scroll(scroller);
    const jump = await screen.findByRole('button', { name: 'Jump to latest' });

    // Act by clicking Jump to latest once while tail measurement grows scrollHeight and shifts scrollTop.
    fireEvent.click(jump);
    scroller.scrollTop = 550;
    fireEvent.scroll(scroller);
    height = 1400;
    scroller.scrollTop = 520;
    fireEvent.scroll(scroller);
    await act(async () => {
      await new Promise(requestAnimationFrame);
      await new Promise(requestAnimationFrame);
    });

    // Assert local jump reached the expanded bottom without refetching and kept auto-follow active.
    expect(latest).not.toHaveBeenCalled();
    expect(scroller.scrollTop).toBe(1000);
    await waitFor(() =>
      expect(screen.queryByRole('button', { name: 'Jump to latest' })).toBeNull(),
    );

    // Act by appending new content after the single click.
    height = 1600;
    rerender(
      <TranscriptView
        sessionId="sf-jump-settle"
        entries={[first, second, makeEntry(2, { kind: 'answer', text: 'More' })]}
        subagentRoles={{}}
        pages={{ before: true, after: false, busy: false, latest }}
      />,
    );
    await waitFor(() => expect(scroller.scrollTop).toBe(1200));
    // Assert the paged row body mounts after Virtuoso settles.
    expect(await screen.findByText('More')).toBeInTheDocument();

    // Act by scrolling up, clicking Jump to latest, and immediately interrupting with an upward wheel tick.
    fireEvent.wheel(scroller, { deltaY: -1000 });
    scroller.scrollTop = 200;
    fireEvent.scroll(scroller);
    fireEvent.click(await screen.findByRole('button', { name: 'Jump to latest' }));
    fireEvent.wheel(scroller, { deltaY: -30 });
    scroller.scrollTop = 170;
    fireEvent.scroll(scroller);
    await act(async () => {
      await new Promise(requestAnimationFrame);
    });

    // Assert user upward input canceled the tail jump.
    expect(scroller.scrollTop).toBe(170);
  });
});
