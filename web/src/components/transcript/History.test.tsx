import { QueryClient, QueryClientProvider, skipToken, useQuery } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { expect, it, onTestFinished, vi } from 'vitest';
import * as api from '../../api/client';
import type { Activity, TaskSnapshot } from '../../api/types';
import {
  appendActivity,
  itemKey,
  replaceTimeline,
  type TaskState,
  taskState,
} from '../../state/taskHistory';
import baseStyles from '../../styles.css?inline';
import { detail } from '../../test/fixtures';
import { MeasuredStream, renderStream } from '../../test/virtual';
import styles from '../../workbench.css?inline';
import { COPY_CALL_REFERENCE, COPY_RESULT_REFERENCE } from '../memory/referenceLabels';
import * as streamScroll from '../stream/useStreamScroll';
import { History, type HistoryPositions } from './History';
import { history } from './historyTestUtils';

// The active answer can lag visually without losing its newest verbatim copy text.
it('copies the current streaming source and flushes on interruption', async () => {
  // Arrange a working managed attempt and a clipboard observer.
  const writeText = vi.fn(async () => {});
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
  const positions: HistoryPositions = new Map();
  const select = vi.fn();
  const openFile = vi.fn();
  const loadOlder = vi.fn();
  const initial: Activity = {
    cursor: 1,
    kind: 'text',
    chat: { attempt_id: 1, item_id: 'a', text: 'First answer' },
    created_at: '2026-01-01T00:00:00Z',
  };
  const snapshot = taskState({
    ...detail,
    cursor: initial.cursor,
    task: { ...detail.task, kind: 'managed', origin: 'registered', status: 'working' },
    chat: {
      status: 'working',
      attempt_id: 1,
      revision: 1,
      epoch: 1,
      can_send: false,
      can_open: false,
    },
    timeline: [initial],
  });
  const view = (state: typeof snapshot) => (
    <History
      snapshot={state}
      positions={positions}
      onSelect={select}
      onFile={openFile}
      hasMore={false}
      loadingOlder={false}
      loadOlder={loadOlder}
    />
  );
  const { rerender, unmount } = renderStream(view(snapshot));
  try {
    await screen.findByText('First answer');
    vi.useFakeTimers();

    // Act by adding more source and copying before the Markdown deadline.
    const latest = 'First answer **with more**';
    const updated = appendActivity(snapshot, {
      ...initial,
      cursor: 2,
      chat: { attempt_id: 1, item_id: 'a', text: latest },
    });
    if (!updated) throw new Error('Missing updated history');
    rerender(view(updated));
    const first = screen.getByText('First answer');
    fireEvent.contextMenu(first, { clientX: 25, clientY: 25 });
    await act(async () => {
      fireEvent.click(screen.getByRole('menuitem', { name: /Copy message/ }));
    });

    // Assert the latest original Markdown was copied even though the view has not rendered it.
    expect(writeText).toHaveBeenCalledWith(latest);
    expect(screen.queryByText('with more')).not.toBeInTheDocument();

    // Act and assert: an interruption flushes before the chat summary changes status.
    const interrupted = appendActivity(updated, {
      cursor: 3,
      kind: 'turn_finished',
      outcome: 'failed',
      chat: { attempt_id: 1, item_id: '', interrupted_answer_id: 'a' },
      created_at: initial.created_at,
    });
    if (!interrupted) throw new Error('Missing interrupted history');
    rerender(view(interrupted));
    expect(screen.getByText('with more')).toBeInTheDocument();
    expect(screen.getByText('Partial')).toBeInTheDocument();
  } finally {
    unmount();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  }
});

// Independent child settlements in the parent timeline are outside settled parent memory.
it('keeps the original timing menu for a managed child settlement', async () => {
  // Arrange a child outcome with no corresponding parent block.
  const fetchRefs = vi.fn(async () => Response.json([]));
  vi.stubGlobal('fetch', fetchRefs);
  try {
    history(
      [
        {
          cursor: 76,
          created_at: '2026-01-01T00:00:00Z',
          kind: 'turn_finished',
          child_settlement: {
            session_id: 'sf-1',
            agent: 'reviewer',
            description: 'Review',
            prompt_number: 1,
            outcome: 'completed',
            response: 'Review complete',
          },
        },
      ],
      undefined,
      'mref_task',
    );
    // Act on the child outcome in the parent stream.
    const article = await screen.findByText('reviewer');
    fireEvent.contextMenu(article);
    // Assert the local row keeps its timestamp without requesting an unavailable block.
    const menu = await screen.findByRole('menu');
    expect(within(menu).getAllByRole('menuitem')).toHaveLength(1);
    expect(fetchRefs).not.toHaveBeenCalled();
  } finally {
    vi.unstubAllGlobals();
  }
});

// A completed tool stays unavailable for reference copying until its turn settles.
it('keeps call and output reference actions visible through settlement', async () => {
  // Arrange a tool with a result in an open turn.
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
  const fetchRefs = vi
    .fn()
    .mockResolvedValueOnce(Response.json([]))
    .mockResolvedValueOnce(
      Response.json([
        { block_kind: 'tool_call', memory_ref: 'mref_call' },
        { block_kind: 'tool_output', memory_ref: 'mref_output' },
      ]),
    );
  vi.stubGlobal('fetch', fetchRefs);
  try {
    const rows: Activity[] = [
      {
        cursor: 18,
        kind: 'tool_result',
        created_at: '2026-01-01T00:00:00Z',
        chat: { attempt_id: 2, item_id: 'tool', tool: 'execute', text: 'done' },
      },
    ];
    const view = history(rows, undefined, 'mref_task');
    // Act by opening the context menu on the completed call.
    fireEvent.contextMenu(await screen.findByText('execute'));
    const call = await screen.findByRole('menuitem', { name: COPY_CALL_REFERENCE });
    const output = screen.getByRole('menuitem', { name: COPY_RESULT_REFERENCE });
    // Assert both actions remain visible but disabled.
    expect(call).toHaveAttribute('aria-disabled', 'true');
    expect(output).toHaveAttribute('aria-disabled', 'true');
    expect(output).toHaveAttribute('title', expect.stringMatching(/\S/));
    await waitFor(() => expect(fetchRefs).toHaveBeenCalled());
    // Act by settling the turn with the menu open and copying the result.
    view.update([
      ...rows,
      {
        cursor: 19,
        kind: 'turn_finished',
        created_at: '2026-01-01T00:01:00Z',
        outcome: 'completed',
        chat: { attempt_id: 2, item_id: 'answer', text: 'ok' },
      },
    ]);
    await waitFor(() => expect(output).not.toHaveAttribute('aria-disabled', 'true'));
    fireEvent.click(output);
    // Assert the result token is distinct from the invocation.
    await waitFor(() => expect(writeText).toHaveBeenCalledWith('mref_output'));
  } finally {
    vi.unstubAllGlobals();
  }
});

// An isolated live background result keeps its durable reference separate from its paging cursor.
it('uses the invocation anchor for a live background result outside its call window', async () => {
  // Arrange a loaded tail without the invocation and a reference resolver.
  const fetchRefs = vi.fn(async (_url: string) => Response.json([]));
  vi.stubGlobal('fetch', fetchRefs);
  try {
    const tail: Activity = {
      cursor: 15,
      kind: 'text',
      created_at: detail.task.created_at,
      chat: { attempt_id: 1, item_id: 'text', text: 'Current tail' },
    };
    const snapshot = taskState({
      ...detail,
      cursor: tail.cursor,
      task: { ...detail.task, memory_ref: 'mref_task' },
      timeline: [tail],
      count_within: 1,
      history_indices: [0],
    } as TaskSnapshot);

    // Act on the isolated result and open its context menu and output disclosure.
    const updated = appendActivity(snapshot, {
      cursor: 18,
      kind: 'tool_result',
      created_at: tail.created_at,
      chat: {
        attempt_id: 1,
        item_id: 'result',
        tool_id: 'tool',
        tool: 'execute',
        tool_anchor_cursor: 6,
        tool_background: true,
      },
    });
    if (!updated) throw new Error('Expected the live result');
    renderStream(
      <History
        snapshot={updated}
        positions={new Map()}
        onSelect={vi.fn()}
        onFile={vi.fn()}
        hasMore={false}
        loadingOlder={false}
        loadOlder={vi.fn()}
      />,
    );
    const heading = await screen.findByText('execute');
    fireEvent.contextMenu(heading);

    // Assert the reference lookup uses the invocation while the loaded tail ends at the result.
    await waitFor(() => expect(fetchRefs).toHaveBeenCalled());
    const [referenceRequest] = fetchRefs.mock.calls;
    if (!referenceRequest) throw new Error('Expected the block reference lookup');
    const url = new URL(referenceRequest[0], window.location.origin);
    expect(url.searchParams.get('anchor_cursor')).toBe('6');
    expect(updated.loadedBounds).toEqual({ firstCursor: 15, lastCursor: 18 });
    expect(updated.history.rows.last()).toMatchObject({ cursor: 18, firstDisplayCursor: 18 });

    // Act on the disclosure; a successful background result exposes even an empty output.
    fireEvent.click(heading);
    expect(await screen.findByText('(no output)')).toBeInTheDocument();
  } finally {
    vi.unstubAllGlobals();
  }
});

// Summary tools defer the request until opening and use the inline preview in the meantime.
it('loads the deferred body from the mounted summary disclosure', async () => {
  // Arrange a result without inline output, and a detail endpoint which can supply it.
  const fetcher = vi.fn(async () =>
    Response.json({ resolved_cursor: 9, kind: 'tool_result', text: 'Resolved output' }),
  );
  vi.stubGlobal('fetch', fetcher);
  try {
    const view = history([
      {
        cursor: 9,
        kind: 'tool_result',
        created_at: '2026-01-01T00:00:00Z',
        chat: {
          attempt_id: 1,
          item_id: 'invoke',
          tool_id: 'tool',
          tool: 'read',
          tool_payload_deferred: true,
          tool_preview: 'Summary preview',
        },
      },
    ]);
    const heading = await view.findByText('read', { selector: 'summary span' });
    expect(fetcher).not.toHaveBeenCalled();
    // Act by opening the result.
    fireEvent.click(heading);
    // Assert the complete body and no loading flash after a fast read.
    expect(await view.findByText('Resolved output')).toBeInTheDocument();
    expect(view.queryByText('Loading tool details…')).toBeNull();
    expect(fetcher).toHaveBeenCalledTimes(1);
  } finally {
    vi.unstubAllGlobals();
  }
});

// Reflects task cache updates into the real timeline, as the shell does for its selected task.
function CachedHistory({ taskId, positions }: { taskId: string; positions: HistoryPositions }) {
  const { data } = useQuery<TaskState>({ queryKey: ['task', taskId], queryFn: skipToken });
  if (!data) return null;
  return (
    <History
      snapshot={data}
      positions={positions}
      onSelect={vi.fn()}
      onFile={vi.fn()}
      hasMore={false}
      loadingOlder={false}
      loadOlder={vi.fn()}
    />
  );
}

// A collapsed retained task tool keeps the server preview and leaves the full output in its detail query.
it('repairs a retained task tool without copying its payload into the timeline', async () => {
  // Arrange a pending inline tool and a result-only detail with a bounded preview.
  const client = new QueryClient();
  const taskId = detail.task.id;
  const taskKey = ['task', taskId];
  const call: Activity = {
    cursor: 9,
    kind: 'tool_call',
    created_at: detail.task.created_at,
    chat: {
      attempt_id: 1,
      item_id: 'invoke',
      tool_id: 'tool',
      tool: 'read',
      tool_subject: 'Old inline subject',
      tool_args: { cmd: 'old' },
    },
  };
  const state = taskState({ ...detail, timeline: [call] } as TaskSnapshot);
  client.setQueryData(taskKey, {
    ...state,
    toolRevisions: state.toolRevisions.set(itemKey(call), { revision: 1, stale: true }),
  });
  const output = '🔧'.repeat(1000);
  const toolPreview = `${'🔧'.repeat(199)}…`;
  const payload = {
    resolved_cursor: 9,
    kind: 'tool_result',
    completed_at: '2026-01-01T00:01:00Z',
    text: output,
    tool_preview: toolPreview,
  };
  const fetch = vi.spyOn(api, 'fetchTaskActivityDetail').mockResolvedValue(payload);
  onTestFinished(() => fetch.mockRestore());
  const positions: HistoryPositions = new Map();

  // Act by rendering the retained window with the stale tool visible but closed.
  render(
    <QueryClientProvider client={client}>
      <MeasuredStream>
        <CachedHistory taskId={taskId} positions={positions} />
      </MeasuredStream>
    </QueryClientProvider>,
  );
  // Supply physical bounds for the production visibility check in jsdom.
  const originalHeading = await screen.findByTitle('Old inline subject');
  const row = originalHeading.closest('article');
  if (!row) throw new Error('Missing retained tool row');
  const scroller = screen.getByTestId('virtuoso-scroller');
  vi.spyOn(row, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 400, 50));
  vi.spyOn(scroller, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 400, 600));
  fireEvent.scroll(scroller);

  // Assert the collapsed heading and timeline use the bounded preview, not the result.
  const heading = await screen.findByTitle(toolPreview);
  expect(heading.closest('details')).not.toHaveAttribute('open');
  expect(screen.queryByText(output)).not.toBeInTheDocument();
  const repaired = client.getQueryData<typeof state>(taskKey)?.timeline.first();
  expect(repaired?.chat).toMatchObject({
    tool_preview: toolPreview,
    tool_subject: undefined,
    tool_args: undefined,
    text: undefined,
    tool_payload_deferred: true,
  });
  // Act by expanding the repaired row.
  const summary = heading.closest('summary');
  if (!summary) throw new Error('Missing tool summary');
  fireEvent.click(summary);

  // Assert the full payload is ready from the settled detail cache without a second read.
  expect(await screen.findByText(output)).toBeInTheDocument();
  expect(fetch).toHaveBeenCalledOnce();
});

// Managed allowlisted arguments open the exact task source independent of display sorting.
it('opens a tool argument grant from the timeline instead of inferring tool output paths', async () => {
  // Arrange an allowed path argument and an ungranted textual result.
  const probe = vi.fn(async () => Response.json({ available: ['available'], expired: [] }));
  vi.stubGlobal('fetch', probe);
  try {
    const view = history([
      {
        cursor: 9,
        kind: 'tool_result',
        created_at: '2026-01-01T00:00:00Z',
        chat: {
          attempt_id: 1,
          item_id: 'invoke',
          tool_id: 'call',
          tool: 'read',
          tool_failed: false,
          text: 'not-linked.md',
          tool_args: { z: 'last', path: 'input.md' },
          tool_arg_links: { path: [{ raw_target: 'input.md', token: 'available' }] },
        },
      },
    ]);
    // Assert the closed row has neither a payload nor a grant probe after the viewport commit.
    const summary = await view.findByText('read', { selector: 'summary span' });
    for (let frame = 0; frame < 2; frame++) {
      await act(() => new Promise(requestAnimationFrame));
    }
    expect(summary.closest('details')?.querySelector('.sf-payload')).toBeNull();
    expect(probe).not.toHaveBeenCalled();

    // Act by expanding the native tool and activating its granted file.
    fireEvent.click(summary);
    fireEvent.click(await view.findByRole('link', { name: 'input.md' }));
    // Assert a stable source identifies the original row and argument.
    expect(view.onFile).toHaveBeenCalledWith(
      expect.objectContaining({
        sourceRef: {
          kind: 'task',
          item: 'tool:1:call',
          cursor: 9,
          argKey: 'path',
          rawTarget: 'input.md',
        },
      }),
    );
    expect(probe).toHaveBeenCalledTimes(1);
    expect(view.queryByRole('link', { name: 'not-linked.md' })).toBeNull();
    expect(view.queryByText('Earlier activity')).toBeNull();
  } finally {
    vi.unstubAllGlobals();
  }
});

// An interrupted background command keeps its start stamp without appearing active or completed.
it('drops an interrupted call duration and pauses a covered timeline', () => {
  // Arrange an unmatched tool start on a controlled clock.
  vi.useFakeTimers();
  try {
    const start = new Date(2026, 0, 1, 1, 21);
    vi.setSystemTime(start);
    const call: Activity = {
      cursor: 1,
      kind: 'tool_call',
      created_at: start.toISOString(),
      chat: { attempt_id: 1, item_id: 'tool', tool: 'bash', tool_background: true },
    };
    const stopped: Activity = {
      ...call,
      cursor: 2,
      kind: 'turn_finished',
      outcome: 'stopped',
      stopped_by: 'parent',
      chat: { attempt_id: 1, item_id: '' },
    };
    // Act by observing the pending call before and after the stopped outcome arrives.
    const { container, update } = history([call]);
    act(() => vi.advanceTimersByTime(1000));
    expect(container.querySelector('.sf-op-duration')).toHaveTextContent('1s');
    update([call, stopped]);
    // Assert the unmatched call no longer shows elapsed time and the outcome has no actor tooltip.
    expect(container.querySelector('.sf-op-duration')).toBeNull();
    expect(screen.getByText('Stopped', { selector: 'span' })).not.toHaveAttribute('title');
    const orphan = screen.getByText('No result').closest('summary');
    if (!orphan) throw new Error('Missing unsettled tool row');
    expect(within(orphan).getByRole('img', { name: 'Tool' })).toBeVisible();
    expect(within(orphan).getByText('01:21')).toBeVisible();
    const next: Activity = {
      ...call,
      cursor: 3,
      created_at: new Date().toISOString(),
      chat: { attempt_id: 2, item_id: 'new', tool: 'read' },
    };
    update([call, stopped, next]);
    act(() => vi.advanceTimersByTime(2000));
    // Assert only the new call ticks.
    const durations = () =>
      [...container.querySelectorAll('.sf-op-duration')].map((e) => e.textContent);
    expect(durations()).toEqual(['2s']);
    // Act by hiding and reopening the timeline.
    update([call, stopped, next], false);
    act(() => vi.advanceTimersByTime(3000));
    expect(durations()).toEqual(['2s']);
    update([call, stopped, next]);
    // Assert it immediately resamples on return.
    expect(durations()).toEqual(['5s']);
  } finally {
    vi.useRealTimers();
  }
});

// A separate failure must not replace the answer or attach to a later attempt.
it('reconciles an interrupted answer live, after reload and across pages', () => {
  // Arrange an identified stream, an intervening diagnostic and a retry using the same native ID.
  const body = {
    cursor: 1,
    created_at: new Date().toISOString(),
    kind: 'text',
    chat: { attempt_id: 1, item_id: 'a', text: 'draft', delta: true },
  } satisfies Activity;
  const diagnostic: Activity = {
    ...body,
    cursor: 2,
    kind: 'diagnostic',
    chat: { attempt_id: 1, item_id: 'd', text: 'warning' },
  };
  const failure = {
    ...body,
    cursor: 3,
    kind: 'turn_finished',
    outcome: 'failed',
    chat: { attempt_id: 1, item_id: '', interrupted_answer_id: 'a', error: 'fault' },
  } satisfies Activity;
  const retry: Activity = { ...body, cursor: 4, chat: { ...body.chat, attempt_id: 2 } };
  const load = (timeline: Activity[]) =>
    taskState({
      ...detail,
      count_within: timeline.length,
      history_indices: timeline.map((_, i) => i),
      cursor: timeline.at(-1)?.cursor ?? 0,
      timeline,
    } as TaskSnapshot);
  // Act with only the newest page.
  const page = load([failure, retry]);
  // Assert the outcome and technical details survive independently.
  expect(page.history.rows.toArray()).toEqual([
    { ...failure, firstDisplayCursor: failure.cursor },
    { ...retry, firstDisplayCursor: retry.cursor },
  ]);
  // Act by loading older facts, replaying all facts or appending live.
  const replay = load([body, diagnostic, failure, retry]);
  const live = appendActivity(appendActivity(load([body, diagnostic]), failure), retry);
  if (!live) throw new Error('Missing live history');
  const older = replaceTimeline(page, page.timeline.unshift(body, diagnostic));
  // Assert only the original body is marked, without changing its anchor or raw facts.
  for (const state of [older, replay, live]) {
    expect(state.history.rows.toArray()).toEqual([
      { ...body, firstDisplayCursor: body.cursor, partial: true },
      { ...diagnostic, firstDisplayCursor: diagnostic.cursor },
      { ...failure, firstDisplayCursor: failure.cursor },
      { ...retry, firstDisplayCursor: retry.cursor },
    ]);
    expect(state.timeline.first()).toEqual(body);
  }
  // Act on an empty terminal snapshot sharing the native ID.
  const empty = load([body, { ...failure, chat: { ...failure.chat, item_id: 'a' } }]);
  // Assert it cannot erase the streamed text.
  expect(empty.history.rows.first()?.chat?.text).toBe('draft');
});

// All thoughts render as collapsible single-line previews matching peer activity columns.
it('keeps peer activity columns and shows collapsible thoughts and useful tool context', async () => {
  // Arrange mixed siblings in one viewport.
  const { container, findByTitle } = history();
  render(<style>{styles}</style>);
  // Act wait for virtual rows.
  const group = await screen.findByRole('button', { name: /2 thoughts/ });
  // Assert the group presents the same literal text as its last thought.
  expect(group).toHaveTextContent('*First* `second`');
  // Act expand the group to compare its preview with the individual rows.
  fireEvent.click(group);
  await findByTitle(/Short/);
  // Assert every thought and tool uses a consistent collapsible row with single-line ellipsis preview.
  const rows = container.querySelectorAll('article > .sf-step');
  expect(rows).toHaveLength(4);
  expect(rows[0]?.tagName).toBe('DETAILS');
  expect(rows[0]?.querySelector('summary .sf-step-preview')).toHaveTextContent('Short');
  expect(rows[0]?.querySelector('.sf-step-preview')).toHaveStyle({
    whiteSpace: 'nowrap',
    textOverflow: 'ellipsis',
  });
  expect(container.querySelector('details:not([open]) :is(pre, .sf-payload)')).toBeNull();
  expect(rows[1]?.querySelector('summary')).toHaveTextContent('*First* `second`');
  expect(rows[1]?.querySelector('.sf-step-preview')).toHaveStyle({
    whiteSpace: 'nowrap',
    textOverflow: 'ellipsis',
  });
  expect(rows[2]?.querySelector('summary')).toHaveTextContent('read · line one line two');
  expect(rows[0]?.querySelector('summary')).not.toHaveTextContent('10s');
  expect(rows[2]?.querySelector('summary')).toHaveTextContent('10s');
  expect(rows[2]?.querySelector('time')).toHaveTextContent(/^01:21$/);
  expect(rows[2]?.querySelector('time')).toHaveAttribute('title', 'Dec 21, 01:21:38');
  expect(rows[2]?.querySelector('summary > b[data-state="failed"]')).toBeNull();
  const failedToolIcon = rows[2]?.querySelector('svg[data-entity="tool"]');
  expect(failedToolIcon).toHaveAttribute('data-call-state', 'failed');
  expect(failedToolIcon).toHaveAttribute('aria-label', 'Tool: failed');
  expect(failedToolIcon?.querySelector('.sf-ic-badge-err')).not.toBeNull();
  expect(rows[3]?.querySelector('summary')).toHaveTextContent(/run · .*code.*execute/);
  const succeededToolIcon = rows[3]?.querySelector('svg[data-entity="tool"]');
  expect(succeededToolIcon).toHaveAttribute('data-call-state', 'succeeded');
  expect(succeededToolIcon?.querySelector('.sf-ic-badge')).toBeNull();
  // Act by opening all four rows after checking their collapsed summaries.
  for (const row of rows) {
    const summary = row.querySelector('summary');
    if (!summary) throw new Error('Missing activity summary');
    fireEvent.click(summary);
  }
  // Assert each body mounts with its original detail.
  await waitFor(() => {
    expect(rows[0]?.querySelector('pre')).toHaveTextContent('final phrase');
    expect(rows[1]?.querySelector('pre')?.textContent).toBe('*First*\n`second`');
    expect(rows[2]?.querySelector('.sf-payload[data-error="true"] pre')).toHaveTextContent(
      'operator cause',
    );
    expect(rows[3]?.querySelector('dl.sf-args-list dt')).toHaveTextContent('code');
  });
  expect(rows[3]?.querySelector('dl.sf-args-list dd')).toHaveTextContent(/^execute$/);

  // Act by folding the group and recreating the thought rows.
  fireEvent.click(group);
  await waitFor(() => expect(rows[0]).not.toBeInTheDocument());
  fireEvent.click(group);

  // Assert the originally opened thought remounts expanded.
  const thought = await findByTitle(/Short/);
  expect(thought.closest('details')?.querySelector('pre')).toHaveTextContent('final phrase');
});

// Workflow reads and foreign calls keep their own presentation in the managed timeline.
it('shows compact managed workflow reads and ordinary foreign tools', async () => {
  // Arrange structured read facts alongside a foreign workflow-name collision.
  const base = { created_at: '2026-01-01T00:00:00Z' };
  const { container, findByText } = history([
    {
      ...base,
      cursor: 1,
      kind: 'tool_call',
      workflow_call: { op: 'workflow_inspect', state: 'pending' },
    },
    {
      ...base,
      cursor: 2,
      kind: 'tool_result',
      workflow_call: {
        op: 'workflow_inspect',
        state: 'succeeded',
        workflow_id: 'coding',
        stage_id: 'implement',
        stage_summary: 'Apply the changes.',
        run_status: 'replaced',
        reason: 'Switched workflows.',
        successor_id: 'private-successor',
        run_id: 'private-run',
        revision: 23871,
      },
    },
    {
      ...base,
      cursor: 3,
      kind: 'tool_result',
      chat: {
        attempt_id: 1,
        item_id: 'foreign',
        tool: 'workflow_transition',
        tool_server: 'other',
        tool_args: { stage: 'review' },
      },
    },
  ]);
  // Assert the pending query shares the collapsed row with the completed calls.
  const group = await screen.findByRole('button', {
    name: /workflow_inspect \(2\).*workflow_transition/,
  });
  expect(within(group).getByRole('img', { name: 'Steps: running' })).toBeVisible();
  expect(within(group).getByTitle('workflow_inspect')).toBeVisible();

  // Act by expanding the group and opening the completed workflow.
  fireEvent.click(group);
  expect((await findByText('Workflow · Inspect')).closest('details')).toBeNull();
  const summary = await findByText('coding · Inspected · replaced');
  const disclosure = summary.closest('details');
  expect(disclosure).not.toHaveAttribute('open');
  expect(disclosure).not.toHaveTextContent('Apply the changes.');
  fireEvent.click(summary);
  // Assert opening the row reveals its details without exposing opaque fields.
  expect(disclosure).toHaveAttribute('open');
  await waitFor(() => expect(disclosure).toHaveTextContent('Apply the changes.'));
  expect(container.querySelector('summary:has([aria-label="Tool: succeeded"])')).toHaveTextContent(
    'other/workflow_transition',
  );
  expect(
    container.querySelector('svg[data-entity="workflow"][data-call-state="pending"]'),
  ).not.toBeNull();
  expect(
    container.querySelector('svg[data-entity="workflow"][data-call-state="succeeded"]'),
  ).not.toBeNull();
  expect(disclosure).toHaveTextContent(/replaced.*Switched workflows/);
  expect(container).not.toHaveTextContent(/private-run|private-successor|run_id|revision|23871/);
});

// Managed subagent rows show typed results and no duplicate raw payload.
it('renders structured setup, discovery, stop and failed start', async () => {
  // Arrange typed calls alongside raw wire text that must not render.
  const flags = {
    list_parsed: false,
    status_parsed: false,
    wait_parsed: false,
    wait_timeout: false,
  };
  const calls = [
    {
      ...flags,
      op: 'init',
      state: 'succeeded',
      init_subagents: [{ name: 'coder', description: 'Writes code' }],
    },
    {
      ...flags,
      op: 'subagent_list',
      state: 'succeeded',
      list_parsed: true,
      list_items: [{ name: 'reviewer', description: 'Checks changes' }],
    },
    { ...flags, op: 'subagent_status', state: 'succeeded', status_parsed: true, sessions: [] },
    {
      ...flags,
      op: 'subagent_stop',
      state: 'succeeded',
      stop_outcome: 'completed',
      target_role: 'coder',
    },
    {
      ...flags,
      op: 'subagent_start',
      state: 'failed',
      error_text: 'Cannot start',
      target_role: 'coder',
    },
  ] satisfies NonNullable<Activity['subagent']>[];
  const { container, findByText } = history(
    calls.map((call, cursor) => ({
      created_at: '2026-01-01T00:00:00Z',
      kind: 'tool_result',
      cursor: cursor + 1,
      chat: {
        attempt_id: 1,
        item_id: String(cursor),
        tool: call.op,
        text: '{"orchestrator_token":"private-value"}',
      },
      subagent: { raw_result: '{"wire":"duplicate"}', ...call },
    })),
  );

  // Act by opening each visible structured row.
  fireEvent.click(await screen.findByRole('button', { name: /init \(1\).*subagent_list/ }));
  await findByText('Subagents · 1 available');
  const summaries = Array.from(container.querySelectorAll('summary.sf-row'));
  for (const summary of summaries) fireEvent.click(summary);

  // Assert structured previews and details replace generic and duplicate JSON output.
  expect(summaries).toHaveLength(4);
  expect(container.querySelectorAll('.sf-step.sf-row')).toHaveLength(1);
  expect((await findByText('Subagents · No sessions')).closest('details')).toBeNull();
  expect(
    Array.from(container.querySelectorAll('summary.sf-row, .sf-step.sf-row')).map(
      (node) => node.textContent,
    ),
  ).toEqual([
    expect.stringContaining('Setup'),
    expect.stringContaining('Subagents · 1 available'),
    expect.stringContaining('Subagents · No sessions'),
    expect.stringContaining('Stop'),
    expect.stringContaining('Start'),
  ]);
  expect(container).toHaveTextContent('Checks changes');
  expect(
    container.querySelector('svg[data-entity="subagent"][data-call-state="failed"]'),
  ).toHaveAttribute('aria-label', 'Subagent: failed');
  expect(container.querySelector('summary > b[data-state="failed"]')).toBeNull();
  expect(container).toHaveTextContent(/OperationStart/);
  expect(container).not.toHaveTextContent(/StateFailed|StateSucceeded|StatePending/);
  expect(container).not.toHaveTextContent(/orchestrator_token|private-value|Raw result|duplicate/);
});

// Grandchild global IDs must not falsely resolve unknown local IDs in the root timeline.
it('resolves subagent roles only for direct children keyed by local ID', async () => {
  // Arrange a two-level tree where child local ID is sf-1 and grandchild global ID is sf-2.
  const sessions = [
    {
      id: 'sf-1',
      local_id: 'sf-1',
      orchestrator_id: detail.task.id,
      agent: 'coder',
      status: 'idle',
      description: 'Child coder',
      created_at: '2026-01-01T00:00:00Z',
    },
    {
      id: 'sf-2',
      local_id: 'sf-1',
      orchestrator_id: 'sf-1',
      agent: 'reviewer',
      status: 'idle',
      description: 'Grandchild reviewer',
      created_at: '2026-01-01T00:00:00Z',
    },
  ] as TaskSnapshot['sessions'];
  const rejectedStop: Activity = {
    created_at: '2026-01-01T00:00:00Z',
    kind: 'tool_result',
    cursor: 1,
    subagent: {
      op: 'subagent_stop',
      state: 'failed',
      target_session_id: 'sf-2',
      error_text: 'session sf-2 not found',
      list_parsed: false,
      status_parsed: false,
      wait_parsed: false,
      wait_timeout: false,
    },
  };

  // Act by rendering and expanding the rejected subagent_stop row.
  const { container, findByText } = history([rejectedStop], sessions);
  const summary = await findByText('Stop', { selector: 'summary span' });
  fireEvent.click(summary);

  // Assert the grandchild's role does not appear in either the summary or expanded body.
  expect(summary.closest('summary')).not.toHaveTextContent('reviewer');
  expect(container).not.toHaveTextContent('reviewer');
  await waitFor(() => expect(container).toHaveTextContent('session sf-2 not found'));
});

// Failed multi-target waits list requested targets and show the error inline.
it('renders requested targets and inline error text for failed multi-target wait', async () => {
  // Arrange one known direct child and one unresolved reference.
  const sessions = [
    {
      id: 'sf-1',
      local_id: 'sf-1',
      orchestrator_id: detail.task.id,
      agent: 'coder',
      status: 'idle',
      description: 'Child coder',
      created_at: '2026-01-01T00:00:00Z',
    },
  ] as TaskSnapshot['sessions'];
  const failedWait: Activity = {
    created_at: '2026-01-01T00:00:00Z',
    kind: 'tool_result',
    cursor: 1,
    subagent: {
      op: 'subagent_wait',
      state: 'failed',
      session_ids: ['sf-1', 'sf-99'],
      error_text: 'unknown session sf-99',
      list_parsed: false,
      status_parsed: false,
      wait_parsed: false,
      wait_timeout: false,
    },
  };

  // Act by opening the failed wait disclosure once.
  const { container, findByText } = history([failedWait], sessions);
  const heading = await findByText('Wait · coder, Subagent');
  const details = heading.closest('details');
  expect(details).not.toBeNull();
  expect(details?.querySelector('svg[data-entity="wait"]')).toHaveAttribute(
    'data-call-state',
    'failed',
  );
  expect(heading.closest('summary')).not.toHaveTextContent(/Waited|Waiting|Error/);
  fireEvent.click(heading);

  // Assert compact target labels and the original diagnostic without duplicated state.
  expect(details).toHaveAttribute('open');
  expect(details).toHaveTextContent('coder');
  expect(details).toHaveTextContent('Subagent');
  expect(details).not.toHaveTextContent(/Operation|State/);
  await waitFor(() =>
    expect(details?.querySelector('.sf-payload[data-error="true"] pre')).toHaveTextContent(
      'unknown session sf-99',
    ),
  );
  expect(details?.querySelector('details')).toBeNull();
  expect(container).not.toHaveTextContent('Technical details');
});

// Script completion does not settle its nested commands or change top-level membership.
it('keeps nested work active inside a completed script', async () => {
  // Arrange a script with one unfinished command and one failed command.
  const [first, second] = [
    { id: 'one', name: 'bash', command: 'task check', state: 'pending' as const },
    {
      id: 'two',
      name: 'bash',
      command: 'task lint',
      state: 'failed' as const,
      output: 'lint diagnostic',
    },
  ] as const;
  const created_at = '2026-12-17T08:00:00Z';
  const completed_at = '2026-12-17T08:00:01Z';
  const prior: Activity = {
    cursor: 1,
    created_at,
    kind: 'tool_result',
    chat: {
      attempt_id: 1,
      item_id: 'direct',
      tool: 'bash',
      tool_background: true,
      tool_subject: 'task check',
    },
  };
  const script = {
    cursor: 2,
    created_at,
    completed_at,
    kind: 'tool_result',
    chat: {
      attempt_id: 1,
      item_id: 'script',
      tool_id: 'script',
      tool: 'codemode',
      tool_payload_deferred: true,
      nested_tools: [first, second].map(({ id, name, state }) => ({ id, name, state })),
    },
  } satisfies Activity;
  const payload = {
    resolved_cursor: 2,
    kind: 'tool_result',
    completed_at,
    nested_tools: [first, second],
  };
  const fetch = vi.spyOn(api, 'fetchTaskActivityDetail').mockResolvedValue(payload);
  onTestFinished(() => fetch.mockRestore());
  const { update } = history([prior, script]);
  // Act and assert: one script contributes activity, but only the direct command is counted.
  const group = await screen.findByRole('button', { name: /codemode \(1\)/ });
  expect(group).toHaveTextContent('bash (1)');
  expect(within(group).getByRole('img', { name: 'Steps: running' })).toBeVisible();
  fireEvent.click(group);
  const parent = await screen.findByText('codemode');
  expect(screen.getByRole('img', { name: 'Tool: running' })).toBeVisible();
  fireEvent.click(parent);
  expect(await screen.findByText('lint diagnostic')).toBeVisible();
  expect(screen.getByRole('img', { name: 'bash: failed' })).toBeVisible();
  expect(screen.getByRole('img', { name: 'bash: running' })).toBeVisible();
  // Act and assert: the last result updates the open parent.
  fetch.mockResolvedValue({
    ...payload,
    nested_tools: [{ ...first, state: 'succeeded', output: 'checks passed' }, second],
  });
  update([
    prior,
    {
      ...script,
      chat: {
        ...script.chat,
        nested_tools: script.chat.nested_tools.map((tool) =>
          tool.id === first.id ? { ...tool, state: 'succeeded' } : tool,
        ),
      },
    },
  ]);
  expect(await screen.findByText('checks passed')).toBeVisible();
  expect(screen.getByText('lint diagnostic')).toBeVisible();
  expect(screen.queryByRole('img', { name: /running/ })).toBeNull();
  expect(group).toHaveAttribute('aria-expanded', 'true');

  // Act and assert: a script failure remains visible while child work keeps the timer live.
  fetch.mockResolvedValue({ ...payload, tool_failed: true, error: 'script failed' });
  update([
    prior,
    { ...script, chat: { ...script.chat, tool_failed: true, error: 'script failed' } },
  ]);
  const failure = await screen.findByRole('img', { name: 'Tool: failed' });
  expect(failure.closest('summary')?.querySelector('[data-pending="true"]')).toBeVisible();
});

// A live tool joins the History group without adding a row, but a failure stays visible.
it('shows a live step group through a successful settlement and breaks out a failure', async () => {
  // Arrange an external timeline with a thought and a completed tool at its tail.
  const historyRender = vi.spyOn(streamScroll, 'useStreamScroll');
  try {
    const started = '2026-12-17T08:00:00Z';
    const base: Activity[] = [
      {
        cursor: 1,
        created_at: started,
        kind: 'thinking',
        chat: { attempt_id: 1, item_id: 'thought', text: 'Check the source' },
      },
      {
        cursor: 2,
        created_at: started,
        kind: 'tool_result',
        chat: { attempt_id: 1, item_id: 'prior', tool: 'bash' },
      },
    ];
    const call = {
      cursor: 3,
      created_at: '2026-12-17T08:00:01Z',
      kind: 'tool_call',
      chat: { attempt_id: 1, item_id: 'read', tool: 'read', tool_subject: 'src/main.ts' },
    } satisfies Activity;
    const { container, update } = history(base);
    const group = await screen.findByRole('button', { name: /bash \(1\), 1 thought/ });
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-17T08:00:02Z'));
    const rows = () => container.querySelectorAll('[data-anchor]');
    expect(rows()).toHaveLength(1);

    // Act by adding the running call.
    update([...base, call]);
    // Assert the collapsed row is reused and its active preview and duration are visible.
    expect(within(group).getByRole('img', { name: 'Steps: running' })).toBeVisible();
    expect(group).toHaveTextContent('read · src/main.ts');
    expect(group).toHaveTextContent('2s');
    expect(rows()).toHaveLength(1);

    // Act and assert: the clock updates the timing leaf without re-rendering History.
    act(() => vi.advanceTimersByTime(20));
    const renders = historyRender.mock.calls.length;
    act(() => vi.advanceTimersByTime(1000));
    expect(group).toHaveTextContent('3s');
    expect(historyRender).toHaveBeenCalledTimes(renders);

    // Act by replacing the pending row with its successful result.
    const result = {
      ...call,
      kind: 'tool_result',
      completed_at: '2026-12-17T08:00:03Z',
    } satisfies Activity;
    update([...base, result]);
    // Assert the group stays collapsed and returns to settled timing and reasoning preview.
    expect(group).toHaveAttribute('aria-expanded', 'false');
    expect(group).toHaveTextContent('Check the source');
    expect(group).not.toHaveTextContent('src/main.ts');
    expect(screen.queryByRole('img', { name: 'Steps: running' })).toBeNull();
    expect(rows()).toHaveLength(1);
    act(() => vi.advanceTimersByTime(1000));
    expect(group).toHaveTextContent('3s');

    // Act by observing the failed outcome instead.
    update([...base, { ...result, chat: { ...result.chat, tool_failed: true, error: 'Denied' } }]);
    // Assert the failure is a top-level row rather than a group member.
    expect(rows()).toHaveLength(2);
    expect(screen.getByRole('img', { name: 'Tool: failed' })).toBeVisible();
  } finally {
    historyRender.mockRestore();
    vi.useRealTimers();
  }
});

// Background results update their original disclosure while neighboring foreground tools still fold.
it('shows individually timed background commands through out-of-order completion', async () => {
  // Arrange two background invocations followed by adjacent foreground results.
  vi.useFakeTimers();
  try {
    const start = new Date(2026, 11, 21, 1, 21);
    const stamp = (seconds: number) => new Date(+start + seconds * 1000).toISOString();
    vi.setSystemTime(start);
    const call = (cursor: number, tool: string, command: string) =>
      ({
        cursor,
        kind: 'tool_call',
        created_at: stamp(0),
        chat: {
          attempt_id: 1,
          item_id: String(cursor),
          tool_id: String(cursor),
          tool,
          tool_args: { command },
          tool_background: tool === 'bash',
        },
      }) satisfies Activity;
    const rows = [
      call(1, 'bash', 'make test'),
      call(2, 'bash', 'npm run lint'),
      ...[call(3, 'read', 'read config'), call(4, 'edit', 'edit config')].map((row) => ({
        ...row,
        kind: 'tool_result',
        completed_at: stamp(1),
      })),
    ];
    const complete = (
      cursor: number,
      toolId: string,
      seconds: number,
      error?: string,
    ): Activity => ({
      cursor,
      kind: 'tool_result',
      created_at: stamp(seconds),
      chat: {
        attempt_id: 1,
        item_id: String(cursor),
        tool_id: toolId,
        tool_failed: !!error,
        error,
      },
    });

    // Act by rendering the calls and letting their elapsed time tick.
    const view = history(rows);
    act(() => vi.advanceTimersByTime(2000));
    // Assert only foreground calls collapse and both background calls remain live.
    expect(screen.getByRole('button', { name: /read \(1\), edit \(1\)/ })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
    const [first, second] = screen
      .getAllByText('Background')
      .map((label) => label.closest('summary'));
    if (!first || !second) throw new Error('Missing background summaries');
    for (const row of [first, second]) {
      expect(within(row).getByRole('img', { name: 'Tool: running' })).toBeVisible();
      expect(within(row).getByText('2s')).toBeVisible();
    }

    // Act by failing the second command first.
    const failed = complete(5, '2', 2, 'Lint failed');
    view.update([...rows, failed]);
    // Assert only the second row changed.
    expect(within(first).getByText('Background')).toBeVisible();
    expect(within(second).getByRole('img', { name: 'Tool: failed' })).toBeVisible();
    expect(within(second).queryByText('Background')).toBeNull();

    // Act by completing the first command with no output and opening both disclosures.
    view.update([...rows, failed, complete(6, '1', 3)]);
    act(() => vi.advanceTimersByTime(5000));
    fireEvent.click(first);
    fireEvent.click(second);
    await act(() => vi.advanceTimersByTimeAsync(1));
    // Assert the original positions and arguments survive, with their own frozen results.
    expect(within(first).getByRole('img', { name: 'Tool: succeeded' })).toBeVisible();
    expect(within(first).getByText('3s')).toBeVisible();
    expect(within(second).getByText('2s')).toBeVisible();
    expect(screen.queryByText('Background')).toBeNull();
    expect(first.compareDocumentPosition(second) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    if (!first.parentElement || !second.parentElement) throw new Error('Missing tool details');
    const successBody = within(first.parentElement);
    const failureBody = within(second.parentElement);
    expect(successBody.getByText('command', { selector: 'dt code' })).toBeVisible();
    expect(successBody.getByText('make test')).toBeVisible();
    expect(successBody.getByText('Result')).toBeVisible();
    expect(successBody.getByText('(no output)')).toBeVisible();
    expect(failureBody.getByText('npm run lint')).toBeVisible();
    expect(failureBody.getByText('Error')).toBeVisible();
    expect(failureBody.getByText('Lint failed')).toBeVisible();
  } finally {
    vi.useRealTimers();
  }
});

// Single-line timeline rows protect primary workflow/call identities over secondary previews.
it('prioritizes workflow labels and plain context over free-text previews', async () => {
  // Arrange a workflow transition, workflow call, subagent call, and tool call with long previews.
  const base = {
    created_at: new Date(2026, 11, 21, 18, 52, 10).toISOString(),
    completed_at: new Date(2026, 11, 21, 18, 52, 15).toISOString(),
  };
  const longBasis = 'All cumulative checks and independent assessments passed across all modules.';
  const longDetail = 'Investigate every single flex container across the entire workbench.';
  const { container, findByText, findByTitle } = history([
    {
      ...base,
      cursor: 1,
      kind: 'workflow_transition',
      session_id: 'sf-1',
      workflow: {
        kind: 'transition',
        run_id: 'run-1',
        workflow_id: 'subagent-coding',
        revision: 2,
        created_at: base.created_at,
        from: { id: 'implement', summary: 'Implement changes' },
        to: { id: 'verify', summary: 'Verify implementation' },
        ground: 'user_changes_scope',
        basis: longBasis,
      },
    },
    {
      ...base,
      cursor: 2,
      kind: 'tool_result',
      workflow_call: {
        op: 'workflow_inspect',
        state: 'succeeded',
        workflow_id: 'coding',
        stage_id: 'verify',
        stage_summary: longDetail,
      },
    },
    {
      ...base,
      cursor: 3,
      kind: 'tool_result',
      subagent: {
        op: 'subagent_start',
        state: 'succeeded',
        target_role: 'coder',
        description: longDetail,
        list_parsed: false,
        status_parsed: false,
        wait_parsed: false,
        wait_timeout: false,
      },
    },
    {
      ...base,
      cursor: 4,
      kind: 'tool_result',
      chat: {
        attempt_id: 1,
        item_id: 'tool-1',
        tool: 'read',
        tool_subject: 'web/src/components/History.tsx',
        text: 'ok',
      },
    },
  ]);
  render(
    <>
      <style>{baseStyles}</style>
      <style>{styles}</style>
    </>,
  );

  // Act by waiting for all four rows to render.
  const wfAction = await findByTitle('subagent-coding · implement → verify');
  const wfCallTitle = await findByText('coding · Inspected · verify');
  const subagentTitle = await findByText('Start · coder');
  const toolSummary = (await findByText('read')).closest('span.sf-priority-primary');

  // Assert Tier 2 composite workflow label protects the transition stage over its workflow prefix.
  expect(wfAction).toHaveAttribute('title', 'subagent-coding · implement → verify');
  expect(wfAction).toHaveStyle({ flexGrow: '0', flexShrink: '1' });
  const wfPrefix = wfAction.querySelector('.sf-wf-label-prefix');
  const wfDetail = wfAction.querySelector('.sf-wf-label-detail');
  expect(wfPrefix).toHaveTextContent('subagent-coding');
  expect(wfDetail).toHaveTextContent('implement → verify');
  expect(wfPrefix).toHaveStyle({ flexShrink: '1000' });
  expect(wfDetail).toHaveStyle({ flexShrink: '1' });

  // Assert plain Tier 3 ground yields after the Tier 4 basis and there is no role pill.
  const wfSummary = wfAction.closest('summary');
  const rolePill = wfSummary?.querySelector(':scope > .sf-pill');
  const groundWrap = wfSummary?.querySelector('.sf-priority-context');
  const basisPreview = wfSummary?.querySelector('.sf-priority-preview');
  expect(rolePill).toBeNull();
  expect(groundWrap).toHaveTextContent('· User changes scope');
  expect(groundWrap?.querySelector('.sf-pill')).toBeNull();
  expect(groundWrap).toHaveAttribute('title', 'User changes scope');
  expect(groundWrap).toHaveStyle({ flexGrow: '1000', flexBasis: '0px' });
  expect(basisPreview).toHaveAttribute('title', longBasis);
  expect(basisPreview).toHaveStyle({ flexGrow: '1', flexBasis: '0px' });

  // Assert workflow call and subagent call rows protect Tier 2 titles over Tier 4 detail previews.
  expect(wfCallTitle).toHaveStyle({ flexGrow: '0', flexShrink: '1' });
  expect(wfCallTitle.parentElement?.querySelector('.sf-priority-preview')).toHaveStyle({
    flexGrow: '1',
    flexBasis: '0px',
  });
  expect(subagentTitle).toHaveStyle({ flexGrow: '0', flexShrink: '1' });
  expect(subagentTitle.parentElement?.querySelector('.sf-priority-preview')).toHaveStyle({
    flexGrow: '1',
    flexBasis: '0px',
  });

  // Assert tool row exposes the full truncated label in its hover tooltip.
  expect(toolSummary?.nextElementSibling).toHaveAttribute(
    'title',
    'web/src/components/History.tsx',
  );
  expect(container.querySelectorAll('article > .sf-step')).toHaveLength(4);
});

// Workflow detail and historical failure text have independently controlled disclosure bodies.
it('mounts workflow and failure details independently', async () => {
  // Arrange a workflow transition beside a failed historical prompt.
  const created_at = new Date(2026, 11, 21, 18, 52, 10).toISOString();
  const view = history([
    {
      cursor: 1,
      created_at,
      kind: 'workflow_transition',
      workflow: {
        kind: 'transition',
        run_id: 'workflow-run',
        workflow_id: 'coding',
        revision: 2,
        created_at,
        from: { id: 'implement', summary: 'Implement changes' },
        to: { id: 'verify', summary: 'Verify implementation' },
      },
    },
    {
      cursor: 2,
      created_at,
      kind: 'input_sent',
      chat: { attempt_id: 1, item_id: 'prompt', text: 'Original prompt', error: 'Delivery failed' },
    },
  ]);
  const workflow = await view.findByTitle('coding · implement → verify');
  const failure = await view.findByText('Technical details');
  expect(view.queryByText(/Verify implementation/)).not.toBeInTheDocument();
  expect(view.queryByText('Delivery failed')).not.toBeInTheDocument();

  // Act by opening just the workflow, then opening the failure and closing the workflow.
  fireEvent.click(workflow);
  await waitFor(() =>
    expect(workflow.closest('details')).toHaveTextContent('Verify implementation'),
  );
  expect(view.queryByText('Delivery failed')).not.toBeInTheDocument();
  fireEvent.click(failure);
  expect((await view.findByText('Delivery failed')).closest('details')).toHaveAttribute('open');
  fireEvent.click(workflow);

  // Assert only the selected failure details remain mounted.
  await waitFor(() =>
    expect(workflow.closest('details')).not.toHaveTextContent('Verify implementation'),
  );
  expect(view.getByText('Delivery failed').closest('details')).toHaveAttribute('open');
});

// Expanded tool rows preserve raw inputs and sole output without repeating their previews.
it('shows a unique multiline subject and a sole result without structured arguments', async () => {
  // Arrange two completed calls separated by a diagnostic.
  const created_at = new Date(2026, 11, 21, 1, 21, 38).toISOString();
  const { findByText } = history([
    {
      cursor: 1,
      created_at,
      kind: 'tool_result',
      chat: {
        attempt_id: 1,
        item_id: 'a',
        tool: 'read',
        tool_args: { path: 'example.go' },
        tool_subject: 'line 1\n  line 2',
      },
    },
    { cursor: 2, created_at, kind: 'diagnostic' },
    {
      cursor: 3,
      created_at,
      kind: 'tool_result',
      chat: { attempt_id: 1, item_id: 'b', tool: 'list', tool_args: {}, text: 'sole output' },
    },
  ]);
  // Act by expanding each tool.
  const read = (await findByText('read')).closest('summary');
  const list = (await findByText('list')).closest('summary');
  if (!read || !list) throw new Error('Missing tool summary');
  fireEvent.click(read);
  fireEvent.click(list);
  // Assert expanded names stay compact and original body text is unchanged.
  await waitFor(() => expect(read).not.toHaveTextContent('line 1'));
  expect(read.parentElement?.querySelector('.sf-payload pre')?.textContent).toBe(
    'line 1\n  line 2',
  );
  expect(list.parentElement?.querySelector('.sf-payload pre')?.textContent).toBe('sole output');
});

// Messages keep exception badges below content and expose timestamp and Copy via the shared context menu.
it('shows timing and Copy message in the row context menu while keeping exception badges below text', async () => {
  // Arrange a clipboard mock, a normal prompt, an undelivered prompt, a timed tool row, and a stopped partial answer.
  const writeText = vi
    .fn<(text: string) => Promise<void>>()
    .mockResolvedValueOnce(undefined)
    .mockRejectedValueOnce(new Error('clipboard blocked'));
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
  try {
    const rows: Activity[] = [
      {
        cursor: 1,
        created_at: new Date(2026, 11, 21, 15, 18, 10).toISOString(),
        kind: 'input_sent',
        chat: { attempt_id: 1, item_id: 'prompt-ok', text: 'Normal prompt body' },
      },
      {
        cursor: 2,
        created_at: new Date(2026, 11, 21, 15, 18, 45).toISOString(),
        kind: 'input_sent',
        chat: {
          attempt_id: 2,
          item_id: 'prompt-uncertain',
          text: 'Uncertain prompt body',
          delivery: 'uncertain',
          error: 'transport closed',
        },
      },
      {
        cursor: 3,
        created_at: new Date(2026, 11, 21, 15, 19, 0).toISOString(),
        completed_at: new Date(2026, 11, 21, 15, 19, 12).toISOString(),
        kind: 'tool_result',
        chat: { attempt_id: 2, item_id: 'tool-1', tool: 'execute', tool_args: {}, text: 'ok' },
      },
      {
        cursor: 4,
        created_at: new Date(2026, 11, 21, 15, 19, 30).toISOString(),
        kind: 'turn_finished',
        outcome: 'stopped',
        chat: { attempt_id: 2, item_id: 'ans-1', text: 'First line answer body' },
      },
    ];
    history(rows);

    const normalArticle = (await screen.findByText('Normal prompt body')).closest(
      'article.sf-message-prompt',
    ) as HTMLElement | null;
    const uncertainArticle = (await screen.findByText('Uncertain prompt body')).closest(
      'article.sf-message-prompt',
    ) as HTMLElement | null;
    const toolRow = (await screen.findByText('execute')).closest('summary') as HTMLElement | null;
    const answerArticle = (await screen.findByText('First line answer body')).closest(
      'article.sf-message-answer',
    ) as HTMLElement | null;
    if (!normalArticle || !uncertainArticle || !toolRow || !answerArticle)
      throw new Error('Missing timeline rows');

    // Assert normal prompt omits status row and renders no inline overlay wrapper or Copy button.
    expect(normalArticle.querySelector('.sf-message-status')).toBeNull();
    expect(normalArticle.querySelector('.sf-message-overlay')).toBeNull();
    expect(within(normalArticle).queryByRole('button', { name: 'Copy message' })).toBeNull();

    // Assert exception badges stay visible below the message content.
    const uncertainStatus = uncertainArticle.querySelector<HTMLElement>(
      '.sf-prompt-main > .sf-message-status',
    );
    const answerStatus = answerArticle.querySelector<HTMLElement>(
      '.sf-answer-main > .sf-message-status',
    );
    if (!uncertainStatus || !answerStatus) throw new Error('Missing exception status rows');
    await waitFor(() =>
      expect(within(uncertainStatus).getByText('Delivery uncertain')).toBeVisible(),
    );
    expect(within(answerStatus).getByText('Partial')).toBeVisible();
    expect(within(answerStatus).getByText('Stopped')).toBeVisible();

    // Act right-click the assistant answer to open its context menu and copy the message.
    const answerOpened = fireEvent.contextMenu(
      within(answerArticle).getByText('First line answer body'),
      {
        button: 2,
        clientX: 120,
        clientY: 200,
      },
    );
    expect(answerOpened).toBe(false);
    const answerMenu = await screen.findByRole('menu');
    expect(within(answerMenu).getByText('Dec 21, 15:19:30')).toBeInTheDocument();
    fireEvent.click(within(answerMenu).getByRole('menuitem', { name: /Copy message/ }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith('First line answer body'));

    // Act right-click the timed tool row and assert exact timestamp + duration without a Copy message action.
    const toolOpened = fireEvent.contextMenu(toolRow, { button: 2, clientX: 80, clientY: 160 });
    expect(toolOpened).toBe(false);
    const toolMenu = await screen.findByRole('menu');
    expect(within(toolMenu).getByText('Dec 21, 15:19:00 · 12s')).toBeInTheDocument();
    expect(within(toolMenu).queryByRole('menuitem', { name: /Copy message/ })).toBeNull();

    // Act right-click the prompt when clipboard rejects and assert manual copy fallback opens.
    fireEvent.contextMenu(within(normalArticle).getByText('Normal prompt body'), {
      button: 2,
      clientX: 90,
      clientY: 110,
    });
    fireEvent.click(await screen.findByRole('menuitem', { name: /Copy message/ }));
    expect(await screen.findByRole('textbox', { name: 'Text to copy' })).toHaveValue(
      'Normal prompt body',
    );
  } finally {
    vi.unstubAllGlobals();
  }
});

// Context menu preserves native browser menus on Shift+right-click, links, and active text selection, and opens on touch tap.
it('preserves native right-click guards on desktop and opens the same context menu on touch tap', async () => {
  // Arrange a touch toggle stub, a message with a granted link, a static diagnostic row, and an expandable tool row.
  let touch = false;
  const originalMatchMedia = window.matchMedia;
  window.matchMedia = vi.fn().mockImplementation((query: string) => ({
    matches: query === '(hover: none)' ? touch : false,
    media: query,
    onchange: null,
    addListener: vi.fn(),
    removeListener: vi.fn(),
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    dispatchEvent: vi.fn(),
  }));
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => Response.json({ available: ['tok-link'], expired: [] })),
  );
  try {
    const rows: Activity[] = [
      {
        cursor: 1,
        created_at: new Date(2026, 11, 21, 15, 20, 5).toISOString(),
        kind: 'input_sent',
        chat: {
          attempt_id: 1,
          item_id: 'p1',
          text: 'Inspect notes.md please',
          file_links: [{ raw_target: 'notes.md', token: 'tok-link' }],
        },
      },
      {
        cursor: 2,
        created_at: new Date(2026, 11, 21, 15, 20, 30).toISOString(),
        kind: 'diagnostic',
      },
      {
        cursor: 3,
        created_at: new Date(2026, 11, 21, 15, 20, 40).toISOString(),
        completed_at: new Date(2026, 11, 21, 15, 20, 45).toISOString(),
        kind: 'tool_result',
        chat: { attempt_id: 1, item_id: 't1', tool: 'read', tool_args: {}, text: 'file body' },
      },
    ];
    history(rows);

    const promptText = await screen.findByText(/Inspect/);
    const link = await screen.findByRole('link', { name: 'notes.md' });
    const diagnosticText = await screen.findByText('Diagnostic', { selector: 'span' });
    const toolText = await screen.findByText('read');

    // Assert desktop Shift+right-click, right-click on links, and right-click with text selected keep native menu.
    expect(fireEvent.contextMenu(promptText, { button: 2, shiftKey: true })).toBe(true);
    expect(fireEvent.contextMenu(link, { button: 2 })).toBe(true);
    const selectionSpy = vi
      .spyOn(window, 'getSelection')
      .mockReturnValue({ isCollapsed: false, toString: () => 'Inspect' } as Selection);
    expect(fireEvent.contextMenu(promptText, { button: 2 })).toBe(true);
    selectionSpy.mockRestore();

    // Assert desktop plain left-click does not open the context menu.
    fireEvent.click(promptText);
    expect(screen.queryByText('Dec 21, 15:20:05')).toBeNull();

    // Act switch to touch pointer and tap the static diagnostic row.
    touch = true;
    fireEvent.click(diagnosticText, { clientX: 100, clientY: 140 });
    const touchMenu = await screen.findByRole('menu');
    expect(within(touchMenu).getByText('Dec 21, 15:20:30')).toBeInTheDocument();

    // Act tap an expandable tool summary on touch and assert disclosure runs without opening a context menu for read.
    fireEvent.click(toolText, { clientX: 100, clientY: 180 });
    expect(screen.queryByText('Dec 21, 15:20:40 · 5s')).toBeNull();
  } finally {
    window.matchMedia = originalMatchMedia;
    vi.unstubAllGlobals();
  }
});

// Normal completed turn_finished rows without a body or error must not render a standalone row.
it('omits bodyless completed turn_finished rows while keeping non-baseline terminal outcomes and tool settlement', async () => {
  // Arrange completed and outcome-less bodyless turns after a tool call alongside stopped, failed, bodyful, and errored settlements.
  const rows: Activity[] = [
    {
      cursor: 1,
      kind: 'tool_call',
      created_at: '2026-01-01T00:00:00Z',
      chat: { attempt_id: 1, item_id: 'tool:1', tool: 'read' },
    },
    {
      cursor: 2,
      kind: 'turn_finished',
      created_at: '2026-01-01T00:00:05Z',
      outcome: 'completed',
      chat: { attempt_id: 1, item_id: 'response' },
    },
    {
      cursor: 3,
      kind: 'turn_finished',
      created_at: '2026-01-01T00:01:00Z',
      outcome: 'stopped',
      chat: { attempt_id: 2, item_id: 'response' },
    },
    {
      cursor: 4,
      kind: 'turn_finished',
      created_at: '2026-01-01T00:02:00Z',
      outcome: 'failed',
      chat: { attempt_id: 3, item_id: 'response' },
    },
    {
      cursor: 5,
      kind: 'turn_finished',
      created_at: '2026-01-01T00:03:00Z',
      outcome: 'completed',
      chat: { attempt_id: 4, item_id: 'text:1', text: 'Final answer' },
    },
    {
      cursor: 6,
      kind: 'turn_finished',
      created_at: '2026-01-01T00:04:00Z',
      outcome: 'completed',
      chat: { attempt_id: 5, item_id: 'response', error: 'post-turn diagnostic' },
    },
    {
      cursor: 7,
      kind: 'turn_finished',
      created_at: '2026-01-01T00:05:00Z',
      chat: { attempt_id: 6, item_id: 'response' },
    },
  ];
  // Act by rendering the history timeline.
  const { container } = history(rows);
  // Assert only the 5 visible rows render (omitting both baseline bodyless settlements), attempt 1 tool is settled, and non-baseline outcomes stay visible.
  expect(await screen.findByText('Final answer')).toBeInTheDocument();
  expect(container.querySelectorAll('article')).toHaveLength(5);
  expect(container.querySelector('span[data-state="completed"]')).toBeNull();
  expect(container.querySelector('.sf-op-duration')).toBeNull();
  expect(container.querySelector('span[data-state="stopped"]')).toBeInTheDocument();
  expect(container.querySelector('span[data-state="failed"]')).toBeInTheDocument();
  expect(screen.getByText(/post-turn diagnostic/)).toBeInTheDocument();
});

// Live chat progress flows inside the virtualized stream tail rather than pinning outside the scroller.
it('renders live progress inside the virtualized stream footer', async () => {
  // Arrange a history timeline with one message and an active progress indicator.
  const snapshot = taskState({
    ...detail,
    count_within: 1,
    history_indices: [0],
    cursor: 1,
    timeline: [
      {
        cursor: 1,
        kind: 'text',
        created_at: '2026-01-01T00:00:00Z',
        chat: { attempt_id: 1, item_id: 'text:1', text: 'Working answer' },
      },
    ],
  } as TaskSnapshot);
  // Act by rendering History with a live progress footer.
  const { container } = renderStream(
    <History
      snapshot={snapshot}
      positions={new Map()}
      hasMore={false}
      loadingOlder={false}
      loadOlder={vi.fn()}
      onSelect={vi.fn()}
      onFile={vi.fn()}
      progress={
        <div className="sf-chat-progress" role="status">
          <span>Working…</span>
        </div>
      }
    />,
  );
  // Assert the progress indicator sits inside the scrollable stream body.
  const label = await screen.findByText('Working…', { selector: '.sf-chat-progress > span' });
  expect(label.closest('.sf-timeline')).toBe(container.querySelector('.sf-timeline'));
});
