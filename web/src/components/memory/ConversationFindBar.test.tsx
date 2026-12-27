import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, renderHook, screen } from '@testing-library/react';
import { createRef } from 'react';
import { expect, it, vi } from 'vitest';
import type { HistoryTarget } from '../stream/historyCoordinates';
import { useHistorySeek } from '../stream/useHistorySeek';
import { ToolPayload } from '../transcript/ToolPayload';
import ConversationFindBar from './ConversationFindBar';

// A deep tool output match below a tall command must be visible in both scrollports.
it('reveals a tool output match in the payload and the transcript once per landing', async () => {
  // Arrange a 35-line command above an 81-line result, with simulated viewport geometry.
  const field = createRef<HTMLInputElement>();
  const query = 'Needle at the end';
  const outerHeight = 400;
  const innerHeight = 220;
  const outputTop = 340;
  const matchOffset = 1240;
  const lineHeight = 16;
  const outerSelector = '[data-virtuoso-scroller]';
  const innerSelector = '.sf-payload-scroll';
  const outputBounds = (scroll: Element) =>
    new DOMRect(0, outputTop - (scroll.closest(outerSelector)?.scrollTop ?? 0), 800, innerHeight);
  const matchBounds = (scroll: Element) =>
    new DOMRect(0, outputBounds(scroll).top + matchOffset - scroll.scrollTop, 160, lineHeight);
  vi.spyOn(Element.prototype, 'clientHeight', 'get').mockImplementation(function (this: Element) {
    return this.matches(innerSelector)
      ? innerHeight
      : this.matches(outerSelector)
        ? outerHeight
        : 0;
  });
  vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockImplementation(function (this: Element) {
    return this.matches(innerSelector) ? 1280 : this.matches(outerSelector) ? 640 : 0;
  });
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function (this: Element) {
    if (this.matches(innerSelector)) return outputBounds(this);
    if (this.matches(outerSelector)) return new DOMRect(0, 40, 800, outerHeight);
    if (this.hasAttribute('data-index')) return new DOMRect(0, 88, 800, 512);
    return new DOMRect();
  });
  vi.stubGlobal(
    'Range',
    class extends Range {
      override getBoundingClientRect() {
        const inner = this.startContainer.parentElement?.closest(innerSelector);
        return inner ? matchBounds(inner) : new DOMRect();
      }
    },
  );
  try {
    const target: HistoryTarget = { displayIndex: 0, version: 1 };
    const { result: seek, rerender } = renderHook(
      ({ target }: { target?: HistoryTarget }) =>
        useHistorySeek(target, undefined, [], 0, vi.fn(), vi.fn()),
      { initialProps: {} },
    );
    rerender({ target });
    // Act by accepting a Find landing before the virtualizer finishes placing the tool row.
    render(
      <QueryClientProvider client={new QueryClient()}>
        <div className="sf-stream-body">
          <section data-virtuoso-scroller="true" aria-label="Transcript">
            <div data-testid="virtuoso-item-list">
              <div className="sf-memory-landed" data-index={0}>
                <ToolPayload
                  args={{ command: 'echo preparation\n'.repeat(35).trimEnd() }}
                  result={`${'Earlier output\n'.repeat(80)}${query}`}
                  source={{ kind: 'task', item: 'command', cursor: 76 }}
                />
              </div>
            </div>
          </section>
          <ConversationFindBar
            field={field}
            taskId="chat"
            landing={{
              aroundCursor: 76,
              anchorSlot: 0,
              expandTool: true,
              token: 1,
              findQuery: query,
            }}
            onMatch={vi.fn()}
            onClose={vi.fn()}
          />
        </div>
      </QueryClientProvider>,
    );
    // Assert Find has not moved either scrollport ahead of history placement.
    const transcript = screen.getByRole('region', { name: 'Transcript' });
    const output = screen.getByText(/Needle at the end/);
    const inner = output.closest(innerSelector);
    if (!inner) throw new Error('Expected a bounded tool output');
    expect(inner.scrollTop).toBe(0);
    expect(transcript.scrollTop).toBe(0);

    // Act by completing the measured history placement.
    await act(async () => {
      seek.current.place(transcript);
    });
    // Assert both scrollports contain the match with no extra outer movement.
    const rect = matchBounds(inner);
    expect(rect.top).toBeGreaterThanOrEqual(outputBounds(inner).top);
    expect(rect.bottom).toBe(outputBounds(inner).bottom);
    expect(rect.bottom).toBe(transcript.getBoundingClientRect().bottom);
    expect(inner.scrollTop).toBe(matchOffset + lineHeight - innerHeight);
    expect(transcript.scrollTop).toBe(outputTop + innerHeight - 40 - outerHeight);

    // Act by manually scrolling and then receiving a transcript mutation.
    transcript.scrollTop = 16;
    inner.scrollTop = 32;
    await act(async () => {
      output.classList.add('later-update');
    });
    // Assert the landing does not override either manual scroll position.
    expect(transcript.scrollTop).toBe(16);
    expect(inner.scrollTop).toBe(32);
  } finally {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  }
});

// Slow in-conversation searches replace the stale 0 / 0 counter with a delayed loading indicator.
it('shows delayed searching indicator in the find counter while a query is pending', async () => {
  // Arrange a pending find request for a typed query.
  vi.useFakeTimers();
  let resolveFind: ((response: Response) => void) | undefined;
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(
    () =>
      new Promise<Response>((resolve) => {
        resolveFind = resolve;
      }),
  );
  try {
    const field = createRef<HTMLInputElement>();
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ConversationFindBar field={field} taskId="chat" onMatch={vi.fn()} onClose={vi.fn()} />
      </QueryClientProvider>,
    );
    const input = screen.getByRole('textbox', { name: 'Find in full history' });
    // Act by typing fewer than 3 characters and asserting no request fires while guidance appears.
    fireEvent.change(input, { target: { value: 'ne' } });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(250);
    });
    expect(fetch).not.toHaveBeenCalled();
    expect(screen.getByRole('status')).toHaveTextContent('min 3');
    expect(screen.getByRole('status')).toHaveAttribute(
      'aria-label',
      'Enter at least 3 characters to search',
    );
    // Act by entering a 3+ character query and waiting past debounce and indicator delay.
    fireEvent.change(input, { target: { value: 'needle' } });
    expect(fetch).not.toHaveBeenCalled();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(220);
    });
    // Assert the status slot reports searching instead of 0 / 0.
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('status')).toHaveAttribute('aria-label', 'Searching');
    expect(screen.getByRole('search')).toHaveAttribute('aria-busy', 'true');
    // Act by resolving with two matches and asserting the live match counter returns.
    await act(async () => {
      resolveFind?.(
        Response.json({
          total_entries: 2,
          has_more: false,
          matches: [
            {
              anchor_cursor: 10,
              anchor_slot: 0,
              turn_ordinal: 1,
              block_kind: 'assistant',
              created_at: '2026-12-10T14:22:05Z',
              snippet: 'first needle',
              match_ranges: [{ start: 6, end: 12 }],
            },
            {
              anchor_cursor: 20,
              anchor_slot: 0,
              turn_ordinal: 2,
              block_kind: 'assistant',
              created_at: '2026-12-10T14:23:05Z',
              snippet: 'second needle',
              match_ranges: [{ start: 7, end: 13 }],
            },
          ],
        }),
      );
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(screen.getByRole('status')).toHaveTextContent('2 / 2');
  } finally {
    vi.useRealTimers();
    fetch.mockRestore();
  }
});
