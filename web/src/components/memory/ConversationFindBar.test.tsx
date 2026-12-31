import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react';
import { createRef, type ReactNode, useState } from 'react';
import { expect, it, vi } from 'vitest';
import type { HistoryTarget } from '../stream/historyCoordinates';
import { useHistorySeek } from '../stream/useHistorySeek';
import { ToolPayload } from '../transcript/ToolPayload';
import { BoundedPayloadBlock } from '../ui/BoundedPayloadBlock';
import ConversationFindBar from './ConversationFindBar';

// Range fragments reveal only canonical payload text, not synthetic punctuation or controls.
it.each([
  {
    query: 'arg: value',
    payload: (
      <ToolPayload args={{ arg: 'value' }} source={{ kind: 'task', item: 'x', cursor: 1 }} />
    ),
    fragments: ['arg', 'value'],
  },
  {
    query: 'cmd: line one\nline two',
    payload: (
      <ToolPayload
        args={{ cmd: 'line one\r\nline two', z: 'short' }}
        source={{ kind: 'task', item: 'x', cursor: 1 }}
      />
    ),
    fragments: ['cmd', 'line one\nline two'],
  },
  ...['1.0', '1e-3', '9007199254740993', '{\n  "id": 9007199254740993,\n  "ratio": 1.0\n}'].map(
    (value) => ({
      query: `arg: ${value}`,
      payload: (
        <ToolPayload
          args={JSON.parse(JSON.stringify({ arg: value }))}
          source={{ kind: 'task', item: 'x', cursor: 1 }}
        />
      ),
      fragments: ['arg', value],
      crosses: undefined,
    }),
  ),
  {
    query: 'arg: ""',
    payload: <ToolPayload args={{ arg: '' }} source={{ kind: 'task', item: 'x', cursor: 1 }} />,
    fragments: ['arg', '""'],
  },
  {
    query: 'path:  /foo/bar ',
    payload: (
      <ToolPayload
        args={{ path: ' /foo/bar ' }}
        links={{ path: [{ raw_target: '/foo/bar', token: 'grant' }] }}
        source={{ kind: 'task', item: 'x', cursor: 1 }}
      />
    ),
    fragments: ['path', ' /foo/bar '],
    crosses: 'A',
  },
  {
    query: 'result file.go done',
    payload: (
      <BoundedPayloadBlock text="result file.go done">
        result <code>file.go</code> done
      </BoundedPayloadBlock>
    ),
    fragments: ['result file.go done'],
    crosses: 'CODE',
  },
  {
    query: 'Copy',
    payload: (
      <div>
        <button type="button">Copy</button>
        <BoundedPayloadBlock label="Copy" text="unmatched" />
      </div>
    ),
    fragments: [],
  },
])(
  'maps the literal $query onto exact DOM text after detail is ready',
  async ({ query, payload, fragments, crosses }) => {
    // Arrange a pending detail and capture the browser highlight ranges.
    const field = createRef<HTMLInputElement>();
    const highlights = new Map<string, Set<Range>>();
    vi.stubGlobal('CSS', { ...globalThis.CSS, highlights });
    vi.stubGlobal(
      'Highlight',
      class extends Set<Range> {
        constructor(...ranges: Range[]) {
          super(ranges);
        }
      },
    );
    const client = new QueryClient();
    const landing = {
      aroundCursor: 1,
      anchorSlot: 0,
      expandTool: true,
      token: 1,
      findQuery: query,
    };
    const view = (state: string, child: ReactNode) => (
      <QueryClientProvider client={client}>
        <div className="sf-stream-body">
          <article className="sf-memory-landed" data-tool-detail-state={state}>
            {child}
          </article>
          <ConversationFindBar
            field={field}
            taskId="task"
            landing={landing}
            query=""
            selected={undefined}
            onQueryChange={vi.fn()}
            onSelectedChange={vi.fn()}
            ownerId="conv-test"
            isForegroundOwner
            onMatch={vi.fn()}
            onClose={vi.fn()}
          />
        </div>
      </QueryClientProvider>
    );
    const readRanges = () => [...(highlights.get('sf-find-active') ?? [])];
    const rendered = render(view('loading', query));
    try {
      // Assert neither transient body can become the Find landing.
      expect(readRanges()).toEqual([]);
      await act(async () => rendered.rerender(view('error', query)));
      expect(readRanges()).toEqual([]);

      // Act by mounting the ready body.
      await act(async () => rendered.rerender(view('ready', payload)));

      // Assert exact fragments and inclusion of the decorated inline text within a single range.
      const ranges = readRanges();
      expect(ranges.map((range) => range.toString())).toEqual(fragments);
      if (crosses) {
        expect([...(ranges.at(-1)?.cloneContents().querySelectorAll(crosses) ?? [])]).toHaveLength(
          1,
        );
      }
    } finally {
      rendered.unmount();
      vi.unstubAllGlobals();
    }
  },
);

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
    const client = new QueryClient();
    const view = (token: number) => (
      <QueryClientProvider client={client}>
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
              token,
              findQuery: query,
            }}
            query=""
            selected={undefined}
            onQueryChange={vi.fn()}
            onSelectedChange={vi.fn()}
            ownerId="conv-test"
            isForegroundOwner
            onMatch={vi.fn()}
            onClose={vi.fn()}
          />
        </div>
      </QueryClientProvider>
    );
    // Act by accepting a Find landing before the virtualizer finishes placing the tool row.
    const rendered = render(view(1));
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
    // Assert the mutation does not override either manual scroll position.
    expect(transcript.scrollTop).toBe(16);
    expect(inner.scrollTop).toBe(32);

    // Act on a shell rerender that supplies an equivalent but freshly allocated landing.
    rendered.rerender(view(1));
    // Assert neither scrollport re-reveals the same landing.
    expect(transcript.scrollTop).toBe(16);
    expect(inner.scrollTop).toBe(32);

    // Act on an explicit new landing for the same text.
    rerender({ target: { ...target, version: 2 } });
    rendered.rerender(view(2));
    await act(async () => seek.current.place(transcript));
    // Assert both scrollports reveal the new landing after placement.
    expect(inner.scrollTop).toBe(matchOffset + lineHeight - innerHeight);
    expect(transcript.scrollTop).toBe(outputTop + innerHeight - 40 - outerHeight);
  } finally {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  }
});

/** Stateful controlled wrapper matching MonitorShell's ConversationFindBar contract for unit tests. */
function ControlledConversationFind({
  field,
  taskId,
}: {
  /** Find input ref. */
  field: ReturnType<typeof createRef<HTMLInputElement>>;
  /** Task ID passed to the search endpoint. */
  taskId: string;
}) {
  const [query, setQuery] = useState('');
  const [selected, setSelected] = useState<number>();
  return (
    <ConversationFindBar
      field={field}
      taskId={taskId}
      query={query}
      selected={selected}
      onQueryChange={setQuery}
      onSelectedChange={setSelected}
      ownerId="conv-pending"
      isForegroundOwner
      onMatch={vi.fn()}
      onClose={vi.fn()}
    />
  );
}

// Slow in-conversation searches show a held ring spinner after real fetch delay and abort superseded requests immediately.
it('shows delayed searching indicator in the find counter while a query is pending', async () => {
  // Arrange controlled find fetches recording each request's abort signal.
  vi.useFakeTimers();
  let resolveFind: ((response: Response) => void) | undefined;
  const signals: AbortSignal[] = [];
  const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation((_input, init) => {
    if (init?.signal) signals.push(init.signal);
    return new Promise<Response>((resolve) => {
      resolveFind = resolve;
    });
  });
  try {
    const field = createRef<HTMLInputElement>();
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ControlledConversationFind field={field} taskId="chat" />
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
    // Act by entering a 3+ character query and advancing just past debounce (no spinner yet).
    fireEvent.change(input, { target: { value: 'needle' } });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(190);
    });
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(screen.queryByTestId('find-spinner')).toBeNull();
    // Act by editing mid-fetch; the superseded request must abort immediately before the next debounce expires.
    fireEvent.change(input, { target: { value: 'needles' } });
    expect(signals[0]?.aborted).toBe(true);
    expect(fetch).toHaveBeenCalledTimes(1);
    // Act by waiting past debounce + 200ms real-fetch delay so the held spinner appears.
    await act(async () => {
      await vi.advanceTimersByTimeAsync(190);
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(210);
    });
    expect(fetch).toHaveBeenCalledTimes(2);
    expect(screen.getByTestId('find-spinner')).toBeVisible();
    expect(screen.getByRole('status')).toHaveAttribute('aria-label', 'Searching');
    expect(screen.getByRole('search')).toHaveAttribute('aria-busy', 'true');
    // Act by resolving with two matches; live counter appears immediately while spinner honors minimum hold.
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
              snippet: 'first needles',
              match_ranges: [{ start: 6, end: 13 }],
            },
            {
              anchor_cursor: 20,
              anchor_slot: 0,
              turn_ordinal: 2,
              block_kind: 'assistant',
              created_at: '2026-12-10T14:23:05Z',
              snippet: 'second needles',
              match_ranges: [{ start: 7, end: 14 }],
            },
          ],
        }),
      );
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(screen.getByRole('status')).toHaveTextContent('2 / 2');
    expect(screen.getByTestId('find-spinner')).toBeVisible();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(320);
    });
    expect(screen.queryByTestId('find-spinner')).toBeNull();
  } finally {
    vi.useRealTimers();
    fetch.mockRestore();
  }
});

// Two-tier conversation highlights tint mounted non-landed rows while emphasizing the landed row, and pause when covered.
it('paints mounted rows with sf-find-match, landed entry with sf-find-active, and pauses paint when covered', async () => {
  // Arrange a controlled ConversationFindBar backed by a server match response and highlight registry mock.
  const field = createRef<HTMLInputElement>();
  const highlights = new Map<string, Set<Range>>();
  vi.stubGlobal('CSS', { ...globalThis.CSS, highlights });
  vi.stubGlobal('Highlight', Set);
  const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValue(
    Response.json({
      total_entries: 2,
      has_more: false,
      matches: [
        {
          anchor_cursor: 1,
          anchor_slot: 0,
          turn_ordinal: 1,
          block_kind: 'assistant',
          created_at: '2026-12-10T14:22:05Z',
          snippet: 'First trace message',
          match_ranges: [{ start: 6, end: 11 }],
        },
        {
          anchor_cursor: 2,
          anchor_slot: 0,
          turn_ordinal: 2,
          block_kind: 'assistant',
          created_at: '2026-12-10T14:23:05Z',
          snippet: 'Landed trace message',
          match_ranges: [{ start: 7, end: 12 }],
        },
      ],
    }),
  );
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const landing = {
    aroundCursor: 2,
    anchorSlot: 0,
    expandTool: false,
    token: 7,
    findQuery: 'trace',
  };
  const renderView = (isForegroundOwner: boolean, query = 'trace') => (
    <QueryClientProvider client={client}>
      <div className="sf-stream-body">
        <div data-find-row="">First trace message</div>
        <div data-find-row="" className="sf-memory-landed">
          Landed trace message
        </div>
        <ConversationFindBar
          field={field}
          taskId="chat"
          landing={query ? landing : undefined}
          query={query}
          selected={1}
          onQueryChange={vi.fn()}
          onSelectedChange={vi.fn()}
          ownerId="conv-owner"
          isForegroundOwner={isForegroundOwner}
          onMatch={vi.fn()}
          onClose={vi.fn()}
        />
      </div>
    </QueryClientProvider>
  );

  // Act by rendering with an active controlled query, covering the conversation, returning, and clearing query.
  const rendered = render(renderView(true));
  try {
    await waitFor(() =>
      expect([...(highlights.get('sf-find-match') ?? [])].map((r) => r.toString())).toEqual([
        'trace',
      ]),
    );
    expect([...(highlights.get('sf-find-active') ?? [])].map((r) => r.toString())).toEqual([
      'trace',
    ]);

    rendered.rerender(renderView(false));
    expect(highlights.has('sf-find-match')).toBe(false);
    expect(highlights.has('sf-find-active')).toBe(false);

    rendered.rerender(renderView(true));
    expect([...(highlights.get('sf-find-match') ?? [])].map((r) => r.toString())).toEqual([
      'trace',
    ]);
    expect([...(highlights.get('sf-find-active') ?? [])].map((r) => r.toString())).toEqual([
      'trace',
    ]);

    rendered.rerender(renderView(true, ''));
    expect(highlights.has('sf-find-match')).toBe(false);
    expect(highlights.has('sf-find-active')).toBe(false);
  } finally {
    rendered.unmount();
    fetchSpy.mockRestore();
    vi.unstubAllGlobals();
  }
});
