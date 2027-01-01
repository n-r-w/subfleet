import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { board } from '../test/board';
import { original as sessionEntry, snapshot as sessionSnapshot } from '../test/monitorShell';
import { browse, PRIOR_DAY_ISO, page, StubEventSource } from '../test/shell';
import { transcriptHistory } from '../test/transcript';
import { activity, connect, managed as detail, managedTask as task } from '../test/workbench';

/** Creates a literal match anchored to a durable cursor. */
function match(cursor: number, snippet: string) {
  return {
    anchor_cursor: cursor,
    anchor_slot: 0,
    turn_ordinal: cursor,
    memory_ref: 'mref_YzpvcmNoLTE',
    created_at: PRIOR_DAY_ISO,
    block_kind: 'assistant',
    snippet,
    match_ranges: [{ start: 0, end: 4 }],
  };
}

/** A search result for a deliberately cold archived chat. */
const archived = { ...task, id: 'orch-old', title: 'Archived findings', archived: true };

// A delegated result chooses the exact slot and opens the corresponding tool output.
it('lands in cold Subagent Detail at the selected slot instead of its same-cursor neighbor', async () => {
  // Arrange two visible rows with one durable cursor, only one of which is the tool result.
  vi.stubGlobal('EventSource', StubEventSource);
  const targetSession = sessionSnapshot.session.id;
  const fetch = vi.fn(async (input) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
    if (url.pathname.endsWith('/memory/search'))
      return Response.json({
        mode: 'full_text',
        hits: [
          {
            ...match(88, 'delegated output'),
            anchor_slot: 1,
            block_kind: 'tool_output',
            id: 'tool-1',
            task_id: task.id,
            session_id: targetSession,
            role: 'coder',
            title: 'Delegated findings',
            archived: false,
            project_key: task.project.key,
            project_name: task.project.name,
            semantic_only: false,
          },
        ],
      });
    if (url.pathname.endsWith('/tasks/outcomes'))
      return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
    if (url.pathname.endsWith('/work-stages')) return Response.json({ stages: [] });
    if (url.pathname.endsWith(`/${task.id}`)) return Response.json(detail);
    if (url.pathname.endsWith(`/${targetSession}`)) {
      if (!url.searchParams.has('around_cursor')) return Response.json(sessionSnapshot);
      return Response.json({
        ...sessionSnapshot,
        history: transcriptHistory([
          { ...sessionEntry, index: 88, slot: 0, text: 'Same cursor neighbor' },
          {
            ...sessionEntry,
            index: 88,
            slot: 1,
            kind: 'tool',
            text: '',
            tool_name: 'read',
            tool_state: 'succeeded',
            result: 'Unique delegated result',
          },
        ]),
      });
    }
    return Response.json(page);
  });
  vi.stubGlobal('fetch', fetch);
  try {
    browse('/');
    // Act by selecting the global result while its parent and session are both cold.
    fireEvent.click(await screen.findByRole('button', { name: 'Search' }));
    fireEvent.change(await screen.findByRole('textbox', { name: 'Search query' }), {
      target: { value: 'delegated' },
    });
    fireEvent.click(await screen.findByRole('option', { name: /Delegated findings.*Tool output/ }));
    // Assert the exact slot is highlighted, tool output is expanded, and local find is available.
    const result = await screen.findByText('Unique delegated result');
    expect(result.closest('.sf-memory-landed')).not.toBeNull();
    expect(screen.queryByText('Same cursor neighbor')?.closest('.sf-memory-landed')).toBeFalsy();
    expect(await screen.findByRole('button', { name: 'Find in conversation' })).toBeVisible();
    expect(
      fetch.mock.calls.some(([url]) =>
        String(url).includes(`/sessions/${targetSession}?around_cursor=88`),
      ),
    ).toBe(true);
  } finally {
    vi.unstubAllGlobals();
  }
});

// Project changes refresh the sidebar policy and expose settings on plain directories.
it('refreshes the No memory badge over SSE and opens a non-Git project at its Memory tab', async () => {
  // Arrange a plain directory project whose policy can change from a second tab.
  let excluded = false;
  StubEventSource.instances = [];
  vi.stubGlobal('EventSource', StubEventSource);
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: false });
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages: [] });
      const project = {
        ...task.project,
        registered: true,
        path: '/repo',
        is_git: false,
        memory_excluded: excluded,
      };
      if (url.pathname.endsWith('/summary')) return Response.json({ project, registered: true });
      if (url.pathname.endsWith('/worktrees'))
        return Response.json({ main_checkout: { path: project.path }, worktrees: [] });
      return Response.json({
        ...page,
        projects: [project],
        tasks: [{ group_key: project.key, task: { ...task, project } }],
      });
    }),
  );
  try {
    browse('/');
    await screen.findByText(task.project.name);
    // Act by receiving a workspace policy update.
    await waitFor(() => expect(StubEventSource.instances.at(-1)).toBeDefined());
    excluded = true;
    act(() => StubEventSource.instances.at(-1)?.emitEvent('workspace_changed', { rev: 2 }));
    // Assert the project readback updates the group heading.
    expect(await screen.findByRole('img', { name: 'No memory' })).toBeVisible();
    // Act by opening settings from the project menu.
    fireEvent.click(screen.getByRole('button', { name: `Actions for ${task.project.name}` }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Project settings' }));
    fireEvent.click(await screen.findByRole('tab', { name: 'Memory' }));
    // Assert the directory has no Git-only controls and uses the global disabled state.
    await waitFor(() =>
      expect(screen.getByRole('tab', { name: 'Memory', selected: true })).toBeVisible(),
    );
    expect(screen.queryByRole('tab', { name: 'Worktrees' })).toBeNull();
    await waitFor(() => expect(screen.getByText('Disabled in config')).toBeVisible());
  } finally {
    vi.unstubAllGlobals();
  }
});

// Reload can disable the global entry point while an open search still has keyboard focus.
it('closes global search and hides its trigger after a config reload warning disables memory', async () => {
  // Arrange a reload whose reply arrives after Search was opened.
  let enabled = true;
  let reply!: (response: Response) => void;
  const reloading = new Promise<Response>((resolve) => {
    reply = resolve;
  });
  StubEventSource.instances = [];
  vi.stubGlobal('EventSource', StubEventSource);
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input) => {
      const path = String(input);
      if (path.endsWith('/reload')) return reloading;
      if (path.includes('/memory/status')) return Response.json({ enabled });
      if (path.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (path.endsWith('/work-stages')) return Response.json({ stages: [] });
      return Response.json(page);
    }),
  );
  try {
    browse('/');
    const search = await screen.findByRole('button', { name: 'Search' });
    await waitFor(() => expect(StubEventSource.instances.at(-1)).toBeDefined());
    act(() => StubEventSource.instances.at(-1)?.emitOpen());
    // Act by starting reload and opening the still-available Search modal.
    fireEvent.click(screen.getByRole('button', { name: 'Reload config' }));
    fireEvent.click(search);
    await screen.findByRole('textbox', { name: 'Search query' });
    enabled = false;
    reply(Response.json({ warning: 'Memory was disabled' }));
    // Assert the warning still counts as a successful revalidation.
    await waitFor(() => expect(screen.queryByRole('textbox', { name: 'Search query' })).toBeNull());
    expect(screen.queryByRole('button', { name: 'Search' })).toBeNull();
  } finally {
    vi.unstubAllGlobals();
  }
});

// Repeat Cmd/Ctrl+F refocuses and selects the open local transcript find bar instead of opening browser find.
it('offers local find with memory disabled and refocuses on repeat shortcut', async () => {
  // Arrange a managed chat in an excluded project with global memory disabled.
  let superseded: AbortSignal | undefined;
  vi.stubGlobal('EventSource', StubEventSource);
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input, init?: RequestInit) => {
      const path = String(input);
      if (path.includes('/memory/status')) return Response.json({ enabled: false });
      if (path.includes('/memory/find')) {
        if (path.includes('q=superseded') && init?.signal) {
          const signal = init.signal;
          superseded = signal;
          return new Promise<Response>((_, reject) =>
            signal.addEventListener('abort', () => reject(signal.reason), { once: true }),
          );
        }
        const matches = path.includes('q=trace')
          ? [match(12, 'trace Alpha'), match(30, 'trace Beta'), match(76, 'trace Gamma')]
          : [];
        return Response.json({ total_entries: matches.length, has_more: false, matches });
      }
      if (path.endsWith('/tasks/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (path.endsWith('/work-stages')) return Response.json({ stages: [] });
      if (path.startsWith(`/api/v1/web/tasks/${task.id}`)) {
        const centered = Number(new URL(path, location.origin).searchParams.get('around_cursor'));
        const word = centered === 12 ? 'Alpha' : centered === 30 ? 'Beta' : 'Gamma';
        return Response.json({
          ...detail,
          cursor: 76,
          resolved_anchor_cursor: centered === 30 ? 25 : undefined,
          timeline:
            centered === 30
              ? [
                  { ...activity(22, 'thinking', 'Interleaved thought'), end_cursor: 35 },
                  { ...activity(25, 'text', `trace ${word}`), end_cursor: 34 },
                ]
              : [activity(centered || 76, 'text', `trace ${word}`)],
          has_after: Boolean(centered),
          task: { ...detail.task, project: { ...detail.task.project, memory_excluded: true } },
        });
      }
      return Response.json(page);
    }),
  );
  try {
    browse(`/tasks/${task.id}`);
    await screen.findByRole('button', { name: 'Find in conversation' });
    // Act by using the shortcut twice and entering a search.
    const first = new KeyboardEvent('keydown', { key: 'f', ctrlKey: true, cancelable: true });
    fireEvent(window, first);
    const bar = await screen.findByRole('search', { name: 'Find in conversation' });
    const input = within(bar).getByRole('textbox');
    const second = new KeyboardEvent('keydown', { key: 'f', ctrlKey: true, cancelable: true });
    fireEvent(window, second);
    // Assert local find takes both the initial shortcut and repeat refocus/select cleanly.
    expect(first.defaultPrevented).toBe(true);
    expect(second.defaultPrevented).toBe(true);
    expect(input).toHaveFocus();
    // Act by replacing a running query and stepping backwards through unloaded entries.
    fireEvent.change(input, { target: { value: 'superseded' } });
    await waitFor(() => expect(superseded).toBeDefined());
    fireEvent.change(input, { target: { value: 'trace' } });
    // Assert the obsolete request is canceled and the latest match is selected first.
    await waitFor(() => expect(superseded?.aborted).toBe(true));
    await waitFor(() => expect(within(bar).getByRole('status')).toHaveTextContent('3 / 3'));
    fireEvent.keyDown(input, { key: 'Enter', shiftKey: true });
    await waitFor(() =>
      expect(screen.getByText('trace Beta').closest('.sf-memory-landed')).not.toBeNull(),
    );
    expect(within(bar).getByRole('status')).toHaveTextContent('2 / 3');
    fireEvent.click(within(bar).getByRole('button', { name: 'Previous match' }));
    await waitFor(() =>
      expect(screen.getByText('trace Alpha').closest('.sf-memory-landed')).not.toBeNull(),
    );
    expect(within(bar).getByRole('status')).toHaveTextContent('1 / 3');
    // Act by reactivating Find from its header button.
    const trigger = screen.getByRole('button', { name: 'Find in conversation' });
    trigger.focus();
    fireEvent.click(trigger);
    // Assert the input is refocused without losing the selected hit.
    expect(input).toHaveFocus();
    expect(input).toHaveProperty('selectionEnd', 'trace'.length);
    expect(within(bar).getByRole('status')).toHaveTextContent('1 / 3');
    expect(screen.getByText('trace Alpha').closest('.sf-memory-landed')).not.toBeNull();
    // Act by replacing the known query.
    fireEvent.change(input, { target: { value: 'absent phrase' } });
    // Assert no match or old visual highlight survives the query edit.
    expect(within(bar).getByRole('status')).toHaveTextContent('0 / 0');
    expect(document.querySelector('.sf-memory-landed')).toBeNull();
  } finally {
    vi.unstubAllGlobals();
  }
});

// Find opens a direct-child response and reveals a deep match without overriding manual scrolling.
it.each(['child response', 'tool output'])('reveals a match inside %s', async (kind) => {
  // Arrange an overflowing payload and simulate browser range geometry in the shell test.
  const text = `${'Earlier output\n'.repeat(80)}Needle at the end`;
  const child = kind === 'child response';
  const event = child
    ? {
        cursor: 76,
        created_at: PRIOR_DAY_ISO,
        kind: 'turn_finished',
        child_settlement: {
          session_id: sessionSnapshot.session.id,
          agent: 'reviewer',
          prompt_number: 1,
          outcome: 'completed',
          response: text,
        },
      }
    : {
        ...activity(80, 'tool_result', '', false, 1, 'tool'),
        chat: {
          ...activity(80, 'tool_result', '', false, 1, 'tool').chat,
          tool: 'read',
          tool_id: 'read',
          tool_anchor_cursor: 76,
          tool_failed: true,
          tool_payload_deferred: true,
          tool_preview: 'Summary',
        },
      };
  let releaseDetail!: (response: Response) => void;
  const detailResponse = new Promise<Response>((resolve) => {
    releaseDetail = resolve;
  });
  const readDetail = vi.fn(() => detailResponse);
  const makeRect = (range: Range) =>
    new DOMRect(
      0,
      1000 - (range.startContainer.parentElement?.closest('.sf-payload-scroll')?.scrollTop ?? 0),
      30,
      18,
    );
  const height = vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockImplementation(function (
    this: Element,
  ) {
    return this.matches('.sf-payload-scroll') ? 1100 : 0;
  });
  const viewport = vi.spyOn(Element.prototype, 'clientHeight', 'get').mockImplementation(function (
    this: Element,
  ) {
    return this.matches('.sf-payload-scroll') ? 220 : 0;
  });
  const range = vi.spyOn(Range.prototype, 'getBoundingClientRect').mockImplementation(function (
    this: Range,
  ) {
    return makeRect(this);
  });
  vi.stubGlobal(
    'Highlight',
    class extends Set<Range> {
      constructor(...ranges: Range[]) {
        super(ranges);
      }
    },
  );
  vi.stubGlobal('CSS', { ...globalThis.CSS, highlights: new Map() });
  vi.stubGlobal('EventSource', StubEventSource);
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input) => {
      const path = new URL(String(input), location.origin).pathname;
      if (path.endsWith('/memory/status')) return Response.json({ enabled: true });
      if (path.endsWith('/memory/find'))
        return Response.json({ total_entries: 1, matches: [match(76, 'Needle')] });
      if (path.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (path.endsWith('/work-stages')) return Response.json({ stages: [] });
      if (path.endsWith(`/tasks/${task.id}/activity/80`)) return readDetail();
      if (path.endsWith(`/tasks/${task.id}`))
        return Response.json({
          ...detail,
          cursor: 82,
          timeline: child
            ? [event]
            : [
                { ...activity(40, 'text', 'First folded item'), end_cursor: 82 },
                { ...activity(50, 'thinking', 'Second folded item'), end_cursor: 79 },
                event,
              ],
        });
      return Response.json(page);
    }),
  );
  try {
    browse(`/tasks/${task.id}`);
    // Act by finding the text in the collapsed payload, already mounted in the tool case.
    const heading = child
      ? undefined
      : await screen.findByText('read', { selector: 'summary span' });
    expect(readDetail).not.toHaveBeenCalled();
    fireEvent.click(await screen.findByRole('button', { name: 'Find in conversation' }));
    fireEvent.change(await screen.findByRole('textbox', { name: 'Find in full history' }), {
      target: { value: 'Needle' },
    });
    if (heading) {
      await waitFor(() => expect(readDetail).toHaveBeenCalledTimes(1));
      expect(screen.queryByText(/Needle at the end/)).not.toBeInTheDocument();
      await act(async () =>
        releaseDetail(Response.json({ resolved_cursor: 76, kind: 'tool_result', text })),
      );
    }
    // Assert the response is rendered and its first match is within the inner viewport.
    const response = await screen.findByText(/Needle at the end/, {
      selector: '.sf-payload-scroll *',
    });
    await waitFor(() => expect(response).toBeVisible());
    const scroll = response.closest('.sf-payload-scroll');
    if (!scroll) throw new Error('Expected a bounded payload');
    await waitFor(() => expect(scroll.scrollTop).toBeGreaterThanOrEqual(798));
    expect([...(CSS.highlights.get('sf-find-active') ?? [])].map(String)).toEqual(['Needle']);
    // Act by manually scrolling and causing a later render mutation in the stream.
    scroll.scrollTop = 42;
    await act(async () => {
      response.classList.add('test-update');
    });
    // Assert the subsequent mutation does not steal the manual scroll position.
    expect(scroll.scrollTop).toBe(42);
  } finally {
    height.mockRestore();
    viewport.mockRestore();
    range.mockRestore();
    vi.unstubAllGlobals();
  }
});

// Search diagnostics replaces cached healthy status with the current provider error.
it('shows fresh degraded Settings diagnostics from Search', async () => {
  // Arrange a previously viewed healthy status and delay the next detailed status response.
  let degraded = false;
  let release!: (response: Response) => void;
  const response = new Promise<Response>((resolve) => {
    release = resolve;
  });
  vi.stubGlobal('EventSource', StubEventSource);
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      if (url.pathname.endsWith('/memory/status')) {
        if (url.searchParams.has('summary')) return Response.json({ enabled: true });
        if (degraded) return response;
        return Response.json({ enabled: true, interactive_mode: 'hybrid' });
      }
      if (url.pathname.endsWith('/memory/search'))
        return Response.json({
          hits: [],
          mode: 'full_text_fallback',
          degraded_reason: 'Provider unavailable',
        });
      if (url.pathname.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages: [] });
      return Response.json(page);
    }),
  );
  try {
    browse('/');
    const settings = screen.getByRole('button', { name: 'Settings' });
    fireEvent.click(settings);
    fireEvent.click(await screen.findByRole('tab', { name: 'Memory & Search' }));
    await waitFor(() => expect(screen.getByText('Hybrid')).toBeVisible());
    fireEvent.keyDown(window, { key: 'Escape' });
    degraded = true;
    // Act by opening diagnostics from the fallback search banner.
    fireEvent.click(await screen.findByRole('button', { name: 'Search' }));
    fireEvent.change(await screen.findByRole('textbox', { name: 'Search query' }), {
      target: { value: 'Needle' },
    });
    fireEvent.click(await screen.findByRole('button', { name: 'View diagnostics' }));
    // Assert Search diagnostics opens directly on Memory & Search without showing stale healthy data.
    const section = await screen.findByRole('region', { name: 'Memory & Search' });
    await waitFor(() =>
      expect(screen.getByRole('tab', { name: 'Memory & Search', selected: true })).toBeVisible(),
    );
    expect(within(section).queryByText('Hybrid')).toBeNull();
    release(
      Response.json({
        enabled: true,
        interactive_mode: 'full_text_fallback',
        embeddings: {
          model: 'embedding-model',
          status: 'unavailable',
          error: 'Embedding endpoint returned HTTP 503',
        },
      }),
    );
    await waitFor(() =>
      expect(within(section).getByText('Embedding endpoint returned HTTP 503')).toBeVisible(),
    );
  } finally {
    vi.unstubAllGlobals();
  }
});

// A global hit loads archived history without guessing the virtual index from its durable cursor.
it.each([false, true])('navigates to a cold archived hit (stale: %s)', async (stale) => {
  // Arrange an older transcript and a result whose hit cursor is not in the initial window.
  vi.stubGlobal('EventSource', StubEventSource);
  const fetch = vi.fn(async (input) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
    if (url.pathname.endsWith('/memory/search'))
      return Response.json({
        mode: 'full_text',
        hits: [
          {
            ...match(577, 'Cold archived result'),
            block_kind: 'tool_output',
            id: 'match-1',
            task_id: archived.id,
            title: archived.title,
            archived: true,
            project_key: task.project.key,
            project_name: task.project.name,
            semantic_only: false,
          },
        ],
      });
    if (url.pathname.endsWith('/board')) return Response.json(board);
    if (url.pathname.endsWith('/tasks/outcomes'))
      return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
    if (url.pathname.endsWith('/work-stages')) return Response.json({ stages: [] });
    if (url.pathname.endsWith(`/${archived.id}`)) {
      const cursor = url.searchParams.get('around_cursor');
      if (cursor && stale) return Response.json({ error: 'Anchor missing' }, { status: 404 });
      const tool = activity(577, 'tool_call', 'Cold archived result');
      return Response.json({
        ...detail,
        task: archived,
        cursor: 800,
        timeline: cursor
          ? [{ ...tool, chat: { ...tool.chat, tool: 'read' } }]
          : [activity(800, 'text', 'Newer result')],
        has_before: true,
      });
    }
    return Response.json(page);
  });
  vi.stubGlobal('fetch', fetch);
  try {
    browse('/');
    const search = await screen.findByRole('button', { name: 'Search' });
    fireEvent.click(screen.getByRole('button', { name: 'Workspace board' }));
    await screen.findByRole('region', { name: 'Workspace board' });
    // Act by canceling Search over the board.
    fireEvent.click(search);
    fireEvent.keyDown(await screen.findByRole('textbox', { name: 'Search query' }), {
      key: 'Escape',
    });
    // Assert cancellation leaves the board open.
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.getByRole('region', { name: 'Workspace board' })).toBeVisible();
    // Act by reopening Search and selecting the archived result.
    fireEvent.click(search);
    fireEvent.change(await screen.findByRole('textbox', { name: 'Search query' }), {
      target: { value: 'Cold' },
    });
    fireEvent.click(await screen.findByRole('option', { name: /Archived findings.*Cold/ }));
    // Assert selection uncovers the destination and seeks the exact cursor.
    await waitFor(() =>
      expect(screen.queryByRole('region', { name: 'Workspace board' })).toBeNull(),
    );
    await waitFor(() =>
      expect(fetch.mock.calls.some(([url]) => String(url).includes('around_cursor=577'))).toBe(
        true,
      ),
    );
    if (stale) {
      expect(
        await screen.findByText('This entry is no longer available in the conversation.'),
      ).toBeVisible();
      expect(await screen.findByText('Newer result')).not.toHaveClass('sf-memory-landed');
      expect(document.querySelector('.sf-memory-landed')).toBeNull();
    } else {
      await waitFor(() => {
        const result = screen.getByText('Cold archived result');
        expect(result.closest('.sf-memory-landed')).not.toBeNull();
        expect(result.closest('details')).toHaveAttribute('open');
        expect(result.closest('[inert]')).toBeNull();
      });
    }
  } finally {
    vi.unstubAllGlobals();
  }
});

// Navigating between active and archived chats keeps the left sidebar synchronized without overriding manual browsing.
it('synchronizes the left sidebar between Active and Archive on search navigation without breaking manual browsing', async () => {
  // Arrange one active chat and one archived chat served separately according to the sidebar archived query.
  vi.stubGlobal('EventSource', StubEventSource);
  const fetch = vi.fn(async (input) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
    if (url.pathname.endsWith('/memory/search')) {
      const q = url.searchParams.get('q') ?? '';
      const target = q.includes('archived') ? archived : task;
      return Response.json({
        mode: 'full_text',
        hits: [
          {
            ...match(10, q.includes('archived') ? 'archived note' : 'active note'),
            block_kind: 'assistant',
            id: `hit-${target.id}`,
            task_id: target.id,
            title: target.title,
            archived: Boolean(target.archived),
            project_key: target.project.key,
            project_name: target.project.name,
            semantic_only: false,
          },
        ],
      });
    }
    if (url.pathname.endsWith('/tasks/outcomes'))
      return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
    if (url.pathname.endsWith('/work-stages')) return Response.json({ stages: [] });
    if (url.pathname.endsWith(`/tasks/${archived.id}`)) {
      return Response.json({
        ...detail,
        task: archived,
        timeline: [activity(10, 'text', 'archived note')],
      });
    }
    if (url.pathname.endsWith(`/tasks/${task.id}`)) {
      return Response.json({
        ...detail,
        task,
        timeline: [activity(10, 'text', 'active note')],
      });
    }
    if (url.pathname.endsWith('/tasks')) {
      const isArchived = url.searchParams.get('archived') === 'true';
      const item = isArchived ? archived : task;
      return Response.json({
        ...page,
        archived_count: 1,
        groups: [{ key: item.project.key, count: 1, waiting_count: 0, on_hold_count: 0 }],
        tasks: [{ group_key: item.project.key, task: item }],
      });
    }
    return Response.json(page);
  });
  vi.stubGlobal('fetch', fetch);
  try {
    // Act by opening an active chat, then jumping to an archived chat via Global Search.
    browse(`/tasks/${task.id}`);
    expect(await screen.findByRole('textbox', { name: 'Projects & chats' })).toBeVisible();
    const search = await screen.findByRole('button', { name: 'Search' });
    fireEvent.click(search);
    fireEvent.change(await screen.findByRole('textbox', { name: 'Search query' }), {
      target: { value: 'archived' },
    });
    fireEvent.click(await screen.findByRole('option', { name: /Archived findings/ }));
    await connect({ taskId: archived.id });

    // Assert the left sidebar switches to Archive and selects the opened archived chat.
    expect(await screen.findByRole('textbox', { name: 'Search archive' })).toBeVisible();
    await waitFor(() =>
      expect(screen.getByRole('button', { current: 'page' })).toHaveTextContent(
        'Archived findings',
      ),
    );

    // Act by manually returning to active chats while keeping the archived chat open.
    fireEvent.click(screen.getByRole('button', { name: 'Back to chats' }));
    expect(await screen.findByRole('textbox', { name: 'Projects & chats' })).toBeVisible();

    // Act by entering Archive manually, then jumping back to the active chat via Global Search.
    fireEvent.click(await screen.findByRole('button', { name: 'Archive 1' }));
    expect(await screen.findByRole('textbox', { name: 'Search archive' })).toBeVisible();
    fireEvent.click(search);
    fireEvent.change(await screen.findByRole('textbox', { name: 'Search query' }), {
      target: { value: 'active' },
    });
    fireEvent.click(await screen.findByRole('option', { name: new RegExp(task.title, 'i') }));
    await connect({ taskId: task.id });

    // Assert the left sidebar switches back to Active chats and selects the opened active chat.
    expect(await screen.findByRole('textbox', { name: 'Projects & chats' })).toBeVisible();
    await waitFor(() =>
      expect(screen.getByRole('button', { current: 'page' })).toHaveTextContent(task.title),
    );

    // Act by manually opening Archive while viewing the active chat; sidebar must stay in Archive.
    fireEvent.click(await screen.findByRole('button', { name: 'Archive 1' }));
    expect(await screen.findByRole('textbox', { name: 'Search archive' })).toBeVisible();
  } finally {
    vi.unstubAllGlobals();
  }
});

// Leaving a chat via browser Back expires a manual Archive override so Forward resynchronizes the sidebar.
it('expires manual Archive browsing when leaving to root and resynchronizes on browser Forward', async () => {
  // Arrange browser history starting at root with one active chat and one archived chat.
  vi.stubGlobal('EventSource', StubEventSource);
  StubEventSource.instances = [];
  const fetch = vi.fn(async (input) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
    if (url.pathname.endsWith('/tasks/outcomes'))
      return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
    if (url.pathname.endsWith('/work-stages')) return Response.json({ stages: [] });
    if (url.pathname.endsWith(`/tasks/${task.id}`)) {
      return Response.json({
        ...detail,
        task,
        timeline: [activity(10, 'text', 'active note')],
      });
    }
    if (url.pathname.endsWith('/tasks')) {
      const isArchived = url.searchParams.get('archived') === 'true';
      const item = isArchived ? archived : task;
      return Response.json({
        ...page,
        archived_count: 1,
        groups: [{ key: item.project.key, count: 1, waiting_count: 0, on_hold_count: 0 }],
        tasks: [{ group_key: item.project.key, task: item }],
      });
    }
    return Response.json(page);
  });
  vi.stubGlobal('fetch', fetch);
  try {
    // Act by opening an active chat from root and manually browsing Archive.
    browse('/', { browser: true });
    fireEvent.click(await screen.findByText(task.title));
    await waitFor(() =>
      expect(screen.getByRole('button', { current: 'page' })).toHaveTextContent(task.title),
    );
    fireEvent.click(await screen.findByRole('button', { name: 'Archive 1' }));
    expect(await screen.findByRole('textbox', { name: 'Search archive' })).toBeVisible();

    // Act by refreshing the same route; manual Archive browsing must persist.
    act(() => {
      StubEventSource.instances.at(-1)?.emitEvent('workspace_changed', {});
    });
    expect(await screen.findByRole('textbox', { name: 'Search archive' })).toBeVisible();

    // Act by navigating Back to root and Forward back to the active chat.
    act(() => {
      window.history.back();
    });
    await waitFor(() => expect(window.location.pathname).toBe('/'));
    act(() => {
      window.history.forward();
    });
    await waitFor(() => expect(window.location.pathname).toBe(`/tasks/${task.id}`));
    await connect({ taskId: task.id });

    // Assert Forward arrival resynchronizes the sidebar back to Active chats and selects the chat.
    expect(await screen.findByRole('textbox', { name: 'Projects & chats' })).toBeVisible();
    await waitFor(() =>
      expect(screen.getByRole('button', { current: 'page' })).toHaveTextContent(task.title),
    );
  } finally {
    vi.unstubAllGlobals();
  }
});

// Project menus open search directly for zero-chat projects and allow switching projects inside Search.
it('opens project-scoped search from an empty project menu, omits excluded projects, and switches projects in overlay', async () => {
  // Arrange one active-chat project, one registered empty project, and one memory-excluded project.
  vi.stubGlobal('EventSource', StubEventSource);
  const emptyProject = {
    ...task.project,
    key: 'agent-rules',
    name: 'agent-rules-improvement',
    path: '/work/agent-rules-improvement',
    registered: true,
    memory_excluded: false,
  };
  const excludedProject = {
    ...task.project,
    key: 'secret-repo',
    name: 'secret-repo',
    path: '/work/secret-repo',
    registered: true,
    memory_excluded: true,
  };
  const allProjects = [task.project, emptyProject, excludedProject];
  const fetch = vi.fn(async (input) => {
    const url = new URL(String(input), location.origin);
    if (url.pathname.endsWith('/memory/status')) return Response.json({ enabled: true });
    if (url.pathname.endsWith('/memory/search')) {
      const projectKey = url.searchParams.get('project_key') ?? '';
      return Response.json({
        mode: 'full_text',
        hits: [
          {
            ...match(12, `result from ${projectKey}`),
            id: `hit-${projectKey}`,
            task_id: projectKey === emptyProject.key ? archived.id : task.id,
            title: projectKey === emptyProject.key ? 'Archived rules chat' : task.title,
            archived: projectKey === emptyProject.key,
            project_key: projectKey,
            project_name: allProjects.find((item) => item.key === projectKey)?.name ?? projectKey,
            semantic_only: false,
          },
        ],
      });
    }
    if (url.pathname.endsWith('/projects')) {
      return Response.json(
        allProjects.map((project) => ({
          key: project.key,
          name: project.name,
          root_path: project.path,
          is_git: project.is_git,
          memory_excluded: project.memory_excluded,
        })),
      );
    }
    if (url.pathname.endsWith('/summary')) {
      return Response.json({
        key: emptyProject.key,
        name: emptyProject.name,
        path: emptyProject.path,
        is_git: true,
        memory_excluded: false,
        active_count: 0,
        archived_count: 1,
        managed_worktrees_count: 0,
      });
    }
    if (url.pathname.endsWith('/tasks/outcomes'))
      return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
    if (url.pathname.endsWith('/work-stages')) return Response.json({ stages: [] });
    if (url.pathname.endsWith(`/tasks/${task.id}`)) return Response.json(detail);
    if (url.pathname.endsWith('/tasks')) {
      return Response.json({
        ...page,
        projects: allProjects,
        groups: [
          { key: task.project.key, count: 1, waiting_count: 0, on_hold_count: 0 },
          { key: emptyProject.key, count: 0, waiting_count: 0, on_hold_count: 0 },
          { key: excludedProject.key, count: 0, waiting_count: 0, on_hold_count: 0 },
        ],
        tasks: [{ group_key: task.project.key, task }],
      });
    }
    return Response.json(page);
  });
  vi.stubGlobal('fetch', fetch);
  try {
    browse(`/tasks/${task.id}`);
    await screen.findByText(emptyProject.name);

    // Act by opening the excluded project menu.
    fireEvent.click(screen.getByRole('button', { name: `Actions for ${excludedProject.name}` }));

    // Assert Search history is omitted for excluded projects.
    expect(await screen.findByRole('menuitem', { name: 'Project settings' })).toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: 'Search history' })).toBeNull();

    // Act by closing the menu and launching Search history from the zero-chat project menu while another chat is open.
    fireEvent.keyDown(document.activeElement ?? document.body, { key: 'Escape' });
    const emptyMenuTrigger = screen.getByRole('button', {
      name: `Actions for ${emptyProject.name}`,
    });
    fireEvent.click(emptyMenuTrigger);
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Search history' }));

    // Assert Search opens scoped to Project.
    expect(await screen.findByRole('button', { name: 'Project' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );

    // Act by entering a query inside the zero-chat project search.
    fireEvent.change(screen.getByRole('textbox', { name: 'Search query' }), {
      target: { value: 'rules' },
    });

    // Assert Search queries and displays the zero-chat project's archived history.
    expect(await screen.findByText('Archived rules chat')).toBeVisible();
    const firstSearch = new URL(
      String(fetch.mock.calls.find(([u]) => String(u).includes('/memory/search'))?.[0]),
      location.origin,
    );
    expect(firstSearch.searchParams.get('scope')).toBe('project');
    expect(firstSearch.searchParams.get('project_key')).toBe(emptyProject.key);

    // Act by switching to the active-chat project inside the overlay picker.
    const picker = screen.getByRole('combobox', { name: 'Project scope' });
    fireEvent.mouseDown(picker);
    fireEvent.click(await screen.findByRole('option', { name: new RegExp(task.project.name) }));

    // Assert the query switches to the newly selected project.
    await waitFor(() => {
      const searchCalls = fetch.mock.calls.filter(([u]) => String(u).includes('/memory/search'));
      const latest = new URL(String(searchCalls.at(-1)?.[0]), location.origin);
      expect(latest.searchParams.get('scope')).toBe('project');
      expect(latest.searchParams.get('project_key')).toBe(task.project.key);
    });
  } finally {
    vi.unstubAllGlobals();
  }
});

// Preserves conversation find across CenterInspectionStage open/close and routes Cmd/Ctrl+F strictly to the topmost surface.
it('preserves conversation find across CenterInspectionStage file inspection and routes Ctrl+F to the active foreground surface', async () => {
  // Arrange a managed chat containing a granted file link and a matching conversation entry.
  const highlights = new Map<string, Set<Range>>();
  vi.stubGlobal('EventSource', StubEventSource);
  vi.stubGlobal('CSS', { ...globalThis.CSS, highlights });
  vi.stubGlobal('Highlight', Set);
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input) => {
      const path = String(input);
      if (path.includes('/memory/status')) return Response.json({ enabled: false });
      if (path.includes('/memory/find')) {
        return Response.json({
          total_entries: 1,
          has_more: false,
          matches: [match(76, 'trace Gamma')],
        });
      }
      if (path.endsWith('/tasks/outcomes')) {
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      }
      if (path.endsWith('/work-stages')) return Response.json({ stages: [] });
      if (path.includes('/file-availability')) {
        return Response.json({ available: ['tok-src'], expired: [] });
      }
      if (path.includes('/files/tok-src/blame/status')) {
        return Response.json({ status: 'unavailable', reason: 'untracked' });
      }
      if (path.endsWith('/files/tok-src')) {
        return Response.json({
          token: 'tok-src',
          path: '/repo/src/demo.ts',
          name: 'demo.ts',
          preview_kind: 'text',
          size: 28,
          text: 'export const demo = "hello";\n',
          content_hash: 'h-demo',
          media_type: 'text/plain',
          origin: { kind: 'task', id: task.id },
        });
      }
      if (path.startsWith(`/api/v1/web/tasks/${task.id}`)) {
        return Response.json({
          ...detail,
          cursor: 76,
          timeline: [
            {
              ...activity(76, 'turn_finished', ''),
              chat: {
                attempt_id: 1,
                item_id: 'reply',
                text: 'trace Gamma [demo.ts](src/demo.ts)',
                file_links: [{ raw_target: 'src/demo.ts', token: 'tok-src' }],
              },
            },
          ],
        });
      }
      return Response.json(page);
    }),
  );

  try {
    browse(`/tasks/${task.id}`);
    await waitFor(() => expect(StubEventSource.instances.length).toBeGreaterThan(0));
    act(() => {
      for (const stream of StubEventSource.instances) stream.emitOpen();
    });
    // Act 1: open conversation find and enter a query.
    fireEvent.click(await screen.findByRole('button', { name: 'Find in conversation' }));
    const chatBar = await screen.findByRole('search', { name: 'Find in conversation' });
    const chatInput = within(chatBar).getByRole('textbox', { name: 'Find in full history' });
    fireEvent.change(chatInput, { target: { value: 'trace' } });
    await waitFor(() => expect(within(chatBar).getByRole('status')).toHaveTextContent('1 / 1'));
    await waitFor(() => expect(highlights.get('sf-find-active')?.size).toBe(1));

    // Act 2: open the file link in CenterInspectionStage; chat highlights pause while FileViewer takes Ctrl+F.
    fireEvent.click(await screen.findByRole('link', { name: 'demo.ts' }));
    expect(await screen.findByRole('button', { name: 'Find in file' })).toBeVisible();
    await waitFor(() => expect(highlights.has('sf-find-active')).toBe(false));

    const fileShortcut = new KeyboardEvent('keydown', {
      key: 'f',
      ctrlKey: true,
      bubbles: true,
      cancelable: true,
    });
    fireEvent(window, fileShortcut);
    expect(fileShortcut.defaultPrevented).toBe(true);
    const fileBar = await screen.findByRole('search', { name: 'Find in file' });
    fireEvent.change(within(fileBar).getByRole('textbox', { name: 'Find in file' }), {
      target: { value: 'demo' },
    });
    expect(within(fileBar).getByRole('status')).toHaveTextContent('1 / 1');

    // Act 3: Escape #1 closes only FileViewer's FindBar (leaving FileViewer open); Escape #2 steps back to chat.
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.queryByRole('search', { name: 'Find in file' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Find in file' })).toBeVisible();

    fireEvent.keyDown(window, { key: 'Escape' });
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Find in file' })).toBeNull());

    // Assert returning to chat preserved the open conversation find bar, query, counter, and restored highlights.
    const restoredBar = await screen.findByRole('search', { name: 'Find in conversation' });
    expect(within(restoredBar).getByRole('textbox')).toHaveValue('trace');
    expect(within(restoredBar).getByRole('status')).toHaveTextContent('1 / 1');
    await waitFor(() => expect(highlights.get('sf-find-active')?.size).toBe(1));
  } finally {
    vi.unstubAllGlobals();
  }
});

// Returning from a transcript file link after an earlier global search jump keeps local conversation find intact while a new global jump resets it.
it('preserves conversation find when Back restores an already-consumed global jump route token, and resets on a new global jump', async () => {
  // Arrange a task with two matching entries and a file link, plus global search results.
  let aroundCalls = 0;
  vi.stubGlobal('EventSource', StubEventSource);
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input) => {
      const url = new URL(String(input), location.origin);
      const path = url.pathname;
      if (path.endsWith('/memory/status')) return Response.json({ enabled: true });
      if (path.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (path.endsWith('/work-stages')) return Response.json({ stages: [] });
      if (path.endsWith('/memory/search')) {
        return Response.json({
          mode: 'full_text',
          hits: [
            {
              ...match(76, 'Global jump target trace'),
              id: 'hit-global-1',
              task_id: task.id,
              title: task.title,
              archived: false,
              project_key: task.project.key,
              project_name: task.project.name,
              semantic_only: false,
            },
          ],
        });
      }
      if (path.endsWith('/memory/find')) {
        return Response.json({
          total_entries: 2,
          has_more: false,
          matches: [
            {
              anchor_cursor: 40,
              anchor_slot: 0,
              turn_ordinal: 1,
              block_kind: 'assistant',
              created_at: '2026-12-10T14:20:05Z',
              snippet: 'First local trace',
              match_ranges: [{ start: 12, end: 17 }],
            },
            {
              anchor_cursor: 76,
              anchor_slot: 0,
              turn_ordinal: 2,
              block_kind: 'assistant',
              created_at: '2026-12-10T14:22:05Z',
              snippet: 'Second local trace',
              match_ranges: [{ start: 13, end: 18 }],
            },
          ],
        });
      }
      if (path.endsWith('/file-availability')) {
        return Response.json({ available: ['tok-src'], expired: [] });
      }
      if (path.endsWith('/files/tok-src/blame/status')) {
        return Response.json({ status: 'unavailable', reason: 'untracked' });
      }
      if (path.endsWith('/files/tok-src')) {
        return Response.json({
          token: 'tok-src',
          name: 'demo.ts',
          path: '/repo/src/demo.ts',
          size: 20,
          preview_kind: 'text',
          text: 'const demo = 1;\n',
          content_hash: 'h-demo',
          media_type: 'text/plain',
          origin: { kind: 'task', id: task.id },
        });
      }
      if (path.startsWith(`/api/v1/web/tasks/${task.id}`)) {
        if (url.searchParams.has('around_cursor')) aroundCalls += 1;
        return Response.json({
          ...detail,
          cursor: 76,
          timeline: [
            {
              ...activity(40, 'turn_finished', ''),
              chat: { attempt_id: 1, item_id: 'r1', text: 'First local trace' },
            },
            {
              ...activity(76, 'turn_finished', ''),
              chat: {
                attempt_id: 2,
                item_id: 'r2',
                text: 'Second local trace [demo.ts](src/demo.ts)',
                file_links: [{ raw_target: 'src/demo.ts', token: 'tok-src' }],
              },
            },
          ],
        });
      }
      return Response.json(page);
    }),
  );

  try {
    // Act 1: take an initial global history search jump into the task.
    browse('/');
    fireEvent.click(await screen.findByRole('button', { name: 'Search' }));
    fireEvent.change(await screen.findByRole('textbox', { name: 'Search query' }), {
      target: { value: 'trace' },
    });
    fireEvent.click(await screen.findByRole('option', { name: new RegExp(task.title) }));
    await waitFor(() => expect(StubEventSource.instances.length).toBeGreaterThan(0));
    act(() => {
      for (const stream of StubEventSource.instances) {
        if (stream.readyState === StubEventSource.CONNECTING) stream.emitOpen();
      }
    });
    expect(await screen.findByRole('link', { name: 'demo.ts' })).toBeVisible();

    // Act 2: open local Find in the conversation, search, and step to non-default index 1 / 2.
    fireEvent.click(await screen.findByRole('button', { name: 'Find in conversation' }));
    const chatBar = await screen.findByRole('search', { name: 'Find in conversation' });
    const chatInput = within(chatBar).getByRole('textbox', { name: 'Find in full history' });
    fireEvent.change(chatInput, { target: { value: 'trace' } });
    await waitFor(() => expect(within(chatBar).getByRole('status')).toHaveTextContent('2 / 2'));
    fireEvent.click(within(chatBar).getByRole('button', { name: 'Previous match' }));
    await waitFor(() => expect(within(chatBar).getByRole('status')).toHaveTextContent('1 / 2'));
    const aroundBeforeInspection = aroundCalls;

    // Act 3: open a transcript file link (pushes route without memoryJump), then press Escape Back.
    fireEvent.click(screen.getByRole('link', { name: 'demo.ts' }));
    expect(await screen.findByRole('button', { name: 'Find in file' })).toBeVisible();
    fireEvent.keyDown(window, { key: 'Escape' });
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Find in file' })).toBeNull());

    // Assert restoring the old route entry preserved local Find, query, index 1 / 2, and fired no extra landing request.
    const restoredBar = await screen.findByRole('search', { name: 'Find in conversation' });
    expect(within(restoredBar).getByRole('textbox')).toHaveValue('trace');
    expect(within(restoredBar).getByRole('status')).toHaveTextContent('1 / 2');
    expect(aroundCalls).toBe(aroundBeforeInspection);

    // Act 4: take a genuinely new global search jump -> must reset local conversation Find cleanly.
    fireEvent.click(screen.getByRole('button', { name: 'Search' }));
    fireEvent.change(await screen.findByRole('textbox', { name: 'Search query' }), {
      target: { value: 'trace' },
    });
    fireEvent.click(await screen.findByRole('option', { name: new RegExp(task.title) }));
    await waitFor(() =>
      expect(screen.queryByRole('search', { name: 'Find in conversation' })).toBeNull(),
    );
  } finally {
    vi.unstubAllGlobals();
  }
});
