import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { useRef, useState } from 'react';
import { type VirtuosoHandle, VirtuosoMockContext } from 'react-virtuoso';
import { expect, it, vi } from 'vitest';
import type { Activity, TaskSnapshot } from '../../api/types';
import type { OpenFile } from '../../state/sourceFiles';
import { appendActivity, replaceTimeline, taskState } from '../../state/taskHistory';
import baseStyles from '../../styles.css?inline';
import { detail } from '../../test/shell';
import styles from '../../workbench.css?inline';
import { History } from './History';

function Timeline({
  setFollowing,
  rows,
  sessions,
  visible,
  onFile,
}: {
  setFollowing: (value: boolean) => void;
  rows?: Activity[];
  sessions?: TaskSnapshot['sessions'];
  visible?: boolean;
  onFile: OpenFile;
}) {
  const timeline: Activity[] =
    rows ??
    [
      { text: `**Short** ${'x'.repeat(160)} final phrase` },
      { text: '*First*\n`second`' },
      {
        tool: 'read',
        tool_failed: true,
        tool_args: {},
        text: 'line one\nline two',
        error: 'operator cause',
      },
      { tool: 'run', tool_args: { code: 'execute' }, text: 'done' },
    ].map((chat, cursor) => ({
      created_at: new Date(2026, 11, 21, 1, 21, 38).toISOString(),
      completed_at: cursor % 2 === 0 ? new Date(2026, 11, 21, 1, 21, 48).toISOString() : undefined,
      cursor,
      kind: 'tool' in chat ? 'tool_result' : 'thinking',
      chat: { attempt_id: 1, item_id: String(cursor), ...chat },
    }));
  const snapshot = taskState({
    ...detail,
    sessions: sessions ?? detail.sessions,
    timeline,
  } as TaskSnapshot);
  const [positions] = useState(() => new Map());
  const list = useRef<VirtuosoHandle>(null);
  const [following, update] = useState(true);
  return (
    <History
      snapshot={snapshot}
      visible={visible}
      pendingMessage={{ text: 'Pending message', images: [] }}
      onFile={onFile}
      onSelect={vi.fn()}
      positions={positions}
      list={list}
      following={following}
      setFollowing={(value) => {
        update(value);
        setFollowing(value);
      }}
      hasMore={false}
      loadingOlder={false}
      loadOlder={vi.fn()}
    />
  );
}
function history(rows?: Activity[], sessions?: TaskSnapshot['sessions']) {
  const setFollowing = vi.fn();
  const onFile = vi.fn();
  const client = new QueryClient();
  const timeline = (activity = rows, visible = true) => (
    <QueryClientProvider client={client}>
      <VirtuosoMockContext.Provider value={{ viewportHeight: 600, itemHeight: 50 }}>
        <Timeline
          setFollowing={setFollowing}
          rows={activity}
          sessions={sessions}
          visible={visible}
          onFile={onFile}
        />
      </VirtuosoMockContext.Provider>
    </QueryClientProvider>
  );
  const view = render(timeline());
  return {
    ...view,
    setFollowing,
    onFile,
    update: (activity: Activity[], visible = true) => view.rerender(timeline(activity, visible)),
  };
}

// Managed allowlisted arguments open the exact task source independent of display sorting.
it('opens a tool argument grant from the timeline instead of inferring tool output paths', async () => {
  // Arrange an allowed path argument and an ungranted textual result.
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => Response.json(['available'])),
  );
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
    // Act by expanding the native tool and activating its granted file.
    fireEvent.click(await view.findByText('read', { selector: 'summary span' }));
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
    expect(view.queryByRole('link', { name: 'not-linked.md' })).toBeNull();
    expect(view.queryByText('Earlier activity')).toBeNull();
  } finally {
    vi.unstubAllGlobals();
  }
});

// Interrupted attempts stop showing live duration without suppressing a later call.
it('drops an interrupted call duration and pauses a covered timeline', () => {
  // Arrange an unmatched tool start on a controlled clock.
  vi.useFakeTimers();
  try {
    const start = new Date('2026-01-01T00:00:00Z');
    vi.setSystemTime(start);
    const call: Activity = {
      cursor: 1,
      kind: 'tool_call',
      created_at: start.toISOString(),
      chat: { attempt_id: 1, item_id: 'tool', tool: 'read' },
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
    taskState({ ...detail, cursor: timeline.at(-1)?.cursor ?? 0, timeline } as TaskSnapshot);
  // Act with only the newest page.
  const page = load([failure, retry]);
  // Assert the outcome and technical details survive independently.
  expect(page.history.rows.toArray()).toEqual([failure, retry]);
  // Act by loading older facts, replaying all facts or appending live.
  const replay = load([body, diagnostic, failure, retry]);
  const live = appendActivity(appendActivity(load([body, diagnostic]), failure), retry);
  if (!live) throw new Error('Missing live history');
  const older = replaceTimeline(page, page.timeline.unshift(body, diagnostic));
  // Assert only the original body is marked, without changing its anchor or raw facts.
  for (const state of [older, replay, live]) {
    expect(state.history.rows.toArray()).toEqual([
      { ...body, partial: true },
      diagnostic,
      failure,
      retry,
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
  fireEvent.click(await screen.findByRole('button', { name: /2 thoughts/ }));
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
  expect(rows[0]?.querySelector('pre')).toHaveTextContent('final phrase');
  expect(rows[1]?.querySelector('summary')).toHaveTextContent('First second');
  expect(rows[1]?.querySelector('.sf-step-preview')).toHaveStyle({
    whiteSpace: 'nowrap',
    textOverflow: 'ellipsis',
  });
  expect(rows[1]?.querySelector('pre em')).toHaveTextContent('First');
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
  expect(rows[2]?.querySelector('.sf-payload[data-error="true"] pre')).toHaveTextContent(
    'operator cause',
  );
  expect(rows[3]?.querySelector('summary')).toHaveTextContent(/run · .*code.*execute/);
  const succeededToolIcon = rows[3]?.querySelector('svg[data-entity="tool"]');
  expect(succeededToolIcon).toHaveAttribute('data-call-state', 'succeeded');
  expect(succeededToolIcon?.querySelector('.sf-ic-badge')).toBeNull();
  expect(rows[3]?.querySelector('dl.sf-args-list dt')).toHaveTextContent('code');
  expect(rows[3]?.querySelector('dl.sf-args-list dd')).toHaveTextContent(/^execute$/);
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
  fireEvent.click(summary);
  // Assert opening the row reveals its details without exposing opaque fields.
  expect(disclosure).toHaveAttribute('open');
  expect(disclosure).toHaveTextContent('Apply the changes.');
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
  expect(container).toHaveTextContent('session sf-2 not found');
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
  expect(details?.querySelector('.sf-payload[data-error="true"] pre')).toHaveTextContent(
    'unknown session sf-99',
  );
  expect(details?.querySelector('details')).toBeNull();
  expect(container).not.toHaveTextContent('Technical details');
});

// A live tool joins the History group without adding a row, but a failure stays visible.
it('shows a live step group through a successful settlement and breaks out a failure', async () => {
  // Arrange an external timeline with a thought and a completed tool at its tail.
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
    act(() => vi.advanceTimersByTime(1000));
    expect(group).toHaveTextContent('3s');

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
    vi.useRealTimers();
  }
});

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
    const { container, findByTitle, setFollowing } = history();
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
    // Act grow the pending footer alone, without scrolling or resizing the viewport.
    const footer = container.querySelector('.sf-message-prompt')?.parentElement;
    if (!footer) throw new Error('Missing footer');
    Object.defineProperty(footer, 'offsetParent', { value: el });
    vi.spyOn(footer, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 500, 80));
    height = 980;
    fireEvent.scroll(el);
    callbacks.get(footer)?.();
    // Assert the latest content remains visible.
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
    expect(setFollowing).not.toHaveBeenCalledWith(false);
    // Act scroll away and resize again.
    el.scrollTop = 100;
    fireEvent.scroll(el);
    viewportHeight = 600;
    height = 1100;
    callbacks.get(el)?.();
    // Assert the passage is preserved.
    expect(setFollowing).toHaveBeenLastCalledWith(false);
    expect(el.scrollTop).toBe(100);
    // Act return to the bottom.
    el.scrollTop = 500;
    fireEvent.scroll(el);
    // Assert following is restored.
    expect(setFollowing).toHaveBeenLastCalledWith(true);
  } finally {
    vi.unstubAllGlobals();
  }
});

// Only downward input resumes follow within 20px of bottom after silent growth.
it.each([false, true])(
  'handles silent timeline growth with downward wheel input = %s',
  async (wheel) => {
    // Arrange a history timeline paused 10px above bottom (scrollHeight 1200, clientHeight 600, max 600, top 590).
    const { container, findByTitle, setFollowing } = history();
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

    // Act pause follow with a small upward drag of 10px.
    fireEvent.mouseDown(el, { button: 0 });
    el.scrollTop = 590;
    fireEvent.scroll(el);
    fireEvent.mouseUp(window);
    expect(setFollowing).toHaveBeenLastCalledWith(false);
    setFollowing.mockClear();

    // Act after silent growth, either returning toward the tail or compensating without user input.
    height = 1240;
    if (wheel) fireEvent.wheel(el, { deltaY: 40 });
    el.scrollTop = 630;
    fireEvent.scroll(el);
    // Assert only the genuine gesture resumes follow.
    expect(setFollowing.mock.calls.some(([value]) => value === true)).toBe(wheel);
  },
);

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

// A gentle upward wheel tick within 20px of bottom cancels live follow and any pending followTail RAF.
it('cancels follow on a gentle upward wheel tick within the bottom threshold', async () => {
  // Arrange a history timeline following at the bottom.
  const rows: Activity[] = [
    {
      cursor: 1,
      created_at: '2026-12-21T01:21:38Z',
      kind: 'text',
      chat: { attempt_id: 1, item_id: 'a', text: 'Answer' },
    },
  ];
  const { container, setFollowing, update } = history(rows);
  const el = container.querySelector<HTMLElement>('.sf-timeline');
  if (!el) throw new Error('Missing timeline');
  let height = 1000;
  Object.defineProperties(el, {
    clientHeight: { get: () => 400 },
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

  // Act by appending a new row and growing scrollHeight.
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

  // Assert follow was paused, scroll stayed put, and both floating navigation controls appeared.
  expect(setFollowing).toHaveBeenLastCalledWith(false);
  expect(el.scrollTop).toBe(590);
  expect(screen.getByRole('button', { name: 'Jump to top' })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Jump to latest' })).toBeVisible();
});

// Streaming growth on an existing row while follow is paused within 20px of bottom still reveals Jump to top and Jump to latest.
it('reveals floating scroll controls when an existing row grows downward while paused near bottom', async () => {
  // Arrange a single-page history timeline paused within 20px of the bottom so both controls stay hidden.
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
  fireEvent.wheel(el, { deltaY: -10 });
  el.scrollTop = 590;
  fireEvent.scroll(el);
  await act(async () => {
    await new Promise(requestAnimationFrame);
  });
  expect(screen.queryByRole('button', { name: 'Jump to top' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Jump to latest' })).toBeNull();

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
  const { container, setFollowing, update } = history(rows);
  const el = container.querySelector<HTMLElement>('.sf-timeline');
  if (!el) throw new Error('Missing timeline');
  let height = 2000;
  Object.defineProperties(el, {
    clientHeight: { get: () => 400 },
    scrollHeight: { get: () => height },
  });
  el.scrollTop = 1600;
  fireEvent.scroll(el);
  el.scrollTop = 1000;
  fireEvent.scroll(el);
  expect(setFollowing).toHaveBeenLastCalledWith(false);
  setFollowing.mockClear();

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
  expect(setFollowing).not.toHaveBeenCalledWith(true);
  expect(el.scrollTop).toBe(700);

  // Act by scrolling downward to the bottom.
  el.scrollTop = 1100;
  fireEvent.scroll(el);

  // Assert follow resumes on genuine downward arrival at the bottom.
  expect(setFollowing).toHaveBeenLastCalledWith(true);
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
  const { container, setFollowing } = history(rows);
  const el = container.querySelector<HTMLElement>('.sf-timeline');
  if (!el) throw new Error('Missing timeline');
  let height = 2000;
  Object.defineProperties(el, {
    clientHeight: { get: () => 400 },
    scrollHeight: { get: () => height },
  });
  el.scrollTop = 1600;
  fireEvent.scroll(el);

  // Act by shrinking scrollHeight while scrolling upward further than the shrink.
  height = 1800;
  el.scrollTop = 1200;
  fireEvent.scroll(el);

  // Assert follow is paused immediately.
  expect(setFollowing).toHaveBeenLastCalledWith(false);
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
  const { container, setFollowing } = history(rows);
  const el = container.querySelector<HTMLElement>('.sf-timeline');
  if (!el) throw new Error('Missing timeline');
  let height = 1000;
  Object.defineProperties(el, {
    clientHeight: { get: () => 400 },
    scrollHeight: { get: () => height },
  });
  el.scrollTop = 600;
  fireEvent.scroll(el);
  el.scrollTop = 100;
  fireEvent.scroll(el);
  expect(setFollowing).toHaveBeenLastCalledWith(false);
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
  expect(setFollowing).toHaveBeenLastCalledWith(true);
  expect(el.scrollTop).toBe(1000);
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Jump to latest' })).toBeNull());

  // Act by scrolling away, clicking Jump to latest again, and immediately interrupting with an upward wheel gesture.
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
  expect(setFollowing).toHaveBeenLastCalledWith(false);
  expect(el.scrollTop).toBe(80);
});

// Assistant answers render inline metadata with full timestamp access on Copy and no separate footer row.
it('renders assistant answer metadata inline with timestamp tooltip on Copy and no trailing footer row', async () => {
  // Arrange a clipboard mock and a stopped partial assistant answer.
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
  try {
    const rows: Activity[] = [
      {
        cursor: 1,
        created_at: new Date(2026, 11, 21, 15, 19, 30).toISOString(),
        kind: 'turn_finished',
        outcome: 'stopped',
        chat: { attempt_id: 1, item_id: 'ans-1', text: 'First line answer body' },
      },
    ];
    history(rows);

    // Act wait for the answer article and locate its Copy action.
    const answerText = await screen.findByText('First line answer body');
    const article = answerText.closest('article.sf-message-answer');
    if (!article) throw new Error('Missing answer article');
    const scope = within(article as HTMLElement);
    const copy = await scope.findByRole('button', { name: 'Copy message' });

    // Assert metadata sits inline without a separate footer row and preserves full timestamp precision on Copy.
    expect(article.querySelector('.sf-message-foot')).toBeNull();
    expect(scope.getByText('Partial')).toBeVisible();
    expect(scope.getByText('Stopped')).toBeVisible();
    expect(scope.getByText('15:19')).toHaveAttribute('title', 'Dec 21, 15:19:30');
    expect(copy).toHaveAttribute('title', 'Copy message · Dec 21, 15:19:30');

    // Act click Copy and assert confirmation preserves the timestamp tooltip.
    fireEvent.click(copy);
    const copied = await scope.findByRole('button', { name: 'Copied' });
    expect(writeText).toHaveBeenCalledWith('First line answer body');
    expect(copied).toHaveAttribute('title', 'Copied · Dec 21, 15:19:30');
  } finally {
    vi.unstubAllGlobals();
  }
});
