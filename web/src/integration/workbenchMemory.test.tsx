import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { original as sessionEntry, snapshot as sessionSnapshot } from '../test/monitorShell';
import { browse, PRIOR_DAY_ISO, page, StubEventSource } from '../test/shell';
import { transcriptHistory } from '../test/transcript';
import { activity, managed as detail, managedTask as task } from '../test/workbench';

/** Creates a literal match anchored to a durable cursor. */
function match(cursor: number, snippet: string) {
  return {
    anchor_cursor: cursor,
    anchor_slot: 0,
    turn_ordinal: cursor,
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
    if (url.pathname.endsWith('/tasks/outcomes')) return Response.json({ outcomes: [] });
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
    fireEvent.click(await screen.findByRole('button', { name: /Delegated findings.*Tool output/ }));
    // Assert the exact slot is highlighted, tool output is expanded, and local find is available.
    const result = await screen.findByText('Unique delegated result');
    expect(result.closest('.sf-memory-landed')).not.toBeNull();
    expect(screen.queryByText('Same cursor neighbor')?.closest('.sf-memory-landed')).toBeFalsy();
    expect(screen.getByRole('button', { name: 'Find in conversation' })).toBeVisible();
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
      if (url.pathname.endsWith('/outcomes')) return Response.json({ outcomes: [] });
      if (url.pathname.endsWith('/work-stages')) return Response.json({ stages: [] });
      const project = { ...task.project, is_git: false, memory_excluded: excluded };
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
    expect(await screen.findByText('No memory')).toBeVisible();
    // Act by opening settings from the project menu.
    fireEvent.click(screen.getByRole('button', { name: `Actions for ${task.project.name}` }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Project settings' }));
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
      if (path.endsWith('/outcomes')) return Response.json({ outcomes: [] });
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

// Native browser find is not suppressed once the local transcript find bar is open.
it('offers local find with memory disabled and leaves the second shortcut to the browser', async () => {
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
      if (path.endsWith('/tasks/outcomes')) return Response.json({ outcomes: [] });
      if (path.endsWith('/work-stages')) return Response.json({ stages: [] });
      if (path.startsWith(`/api/v1/web/tasks/${task.id}`)) {
        const centered = Number(new URL(path, location.origin).searchParams.get('around_cursor'));
        const word = centered === 12 ? 'Alpha' : centered === 30 ? 'Beta' : 'Gamma';
        return Response.json({
          ...detail,
          cursor: 76,
          timeline: [activity(centered || 76, 'text', `trace ${word}`)],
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
    // Assert local find takes the first shortcut without suppressing the second.
    expect(first.defaultPrevented).toBe(true);
    expect(second.defaultPrevented).toBe(false);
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
    // Act by replacing the known query.
    fireEvent.change(input, { target: { value: 'absent phrase' } });
    // Assert no match or old visual highlight survives the query edit.
    expect(within(bar).getByRole('status')).toHaveTextContent('0 / 0');
    expect(document.querySelector('.sf-memory-landed')).toBeNull();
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
    if (url.pathname.endsWith('/tasks/outcomes')) return Response.json({ outcomes: [] });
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
    // Act by opening global search and selecting the archived result.
    fireEvent.click(await screen.findByRole('button', { name: 'Search' }));
    fireEvent.change(await screen.findByRole('textbox', { name: 'Search query' }), {
      target: { value: 'Cold' },
    });
    fireEvent.click(await screen.findByRole('button', { name: /Archived findings.*Cold/ }));
    // Assert the exact centered cursor was requested and only a surviving row is highlighted.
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
      });
    }
  } finally {
    vi.unstubAllGlobals();
  }
});
