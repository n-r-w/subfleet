import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { Activity, TaskSnapshot } from '../../api/types';
import { appendActivity, replaceTimeline, taskState } from '../../state/taskHistory';
import baseStyles from '../../styles.css?inline';
import { detail } from '../../test/fixtures';
import styles from '../../workbench.css?inline';
import { history } from './historyTestUtils';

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
  expect(rows[0]?.querySelector('pre')).toHaveTextContent('final phrase');
  expect(rows[1]?.querySelector('summary')).toHaveTextContent('*First* `second`');
  expect(rows[1]?.querySelector('.sf-step-preview')).toHaveStyle({
    whiteSpace: 'nowrap',
    textOverflow: 'ellipsis',
  });
  expect(rows[1]?.querySelector('pre')?.textContent).toBe('*First*\n`second`');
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

// Background results update their original disclosure while neighboring foreground tools still fold.
it('shows individually timed background commands through out-of-order completion', () => {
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

// Assistant answers render floating timing/copy overlay separate from bottom-left exception badges.
it('separates floating timing/copy overlay from conditional bottom-left status badges', async () => {
  // Arrange a clipboard mock, a normal prompt, an undelivered prompt, and a stopped partial answer.
  const writeText = vi.fn().mockResolvedValue(undefined);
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
        created_at: new Date(2026, 11, 21, 15, 19, 30).toISOString(),
        kind: 'turn_finished',
        outcome: 'stopped',
        chat: { attempt_id: 2, item_id: 'ans-1', text: 'First line answer body' },
      },
    ];
    history(rows);

    // Act locate all three message articles and the answer Copy button.
    const normalArticle = (await screen.findByText('Normal prompt body')).closest(
      'article.sf-message-prompt',
    ) as HTMLElement | null;
    const uncertainArticle = (await screen.findByText('Uncertain prompt body')).closest(
      'article.sf-message-prompt',
    ) as HTMLElement | null;
    const answerArticle = (await screen.findByText('First line answer body')).closest(
      'article.sf-message-answer',
    ) as HTMLElement | null;
    if (!normalArticle || !uncertainArticle || !answerArticle)
      throw new Error('Missing message articles');

    // Assert normal prompt omits any status row and places timing/copy inside the floating overlay.
    expect(normalArticle.querySelector('.sf-message-status')).toBeNull();
    const normalOverlay = normalArticle.querySelector<HTMLElement>(
      '.sf-message-overlay > .sf-message-meta',
    );
    if (!normalOverlay) throw new Error('Missing normal prompt overlay');
    expect(within(normalOverlay).getByText('15:18')).toHaveAttribute('title', 'Dec 21, 15:18:10');

    // Assert undelivered prompt places its status pill in the bottom status strip outside the floating overlay.
    const uncertainStatus = uncertainArticle.querySelector<HTMLElement>(
      '.sf-prompt-main > .sf-message-status',
    );
    const uncertainOverlay = uncertainArticle.querySelector<HTMLElement>(
      '.sf-message-overlay > .sf-message-meta',
    );
    if (!uncertainStatus || !uncertainOverlay)
      throw new Error('Missing uncertain prompt status or overlay');
    await waitFor(() =>
      expect(within(uncertainStatus).getByText('Delivery uncertain')).toBeVisible(),
    );
    expect(within(uncertainOverlay).queryByText('Delivery uncertain')).toBeNull();

    // Assert stopped partial answer separates badges from the floating timing/copy pill and copies cleanly.
    const answerStatus = answerArticle.querySelector<HTMLElement>(
      '.sf-answer-main > .sf-message-status',
    );
    const answerOverlay = answerArticle.querySelector<HTMLElement>(
      '.sf-message-overlay > .sf-message-meta',
    );
    if (!answerStatus || !answerOverlay) throw new Error('Missing answer status or overlay');
    expect(within(answerStatus).getByText('Partial')).toBeVisible();
    expect(within(answerStatus).getByText('Stopped')).toBeVisible();
    expect(within(answerOverlay).queryByText('Partial')).toBeNull();
    expect(within(answerOverlay).queryByText('Stopped')).toBeNull();
    expect(within(answerOverlay).getByText('15:19')).toHaveAttribute('title', 'Dec 21, 15:19:30');

    const copy = await within(answerOverlay).findByRole('button', { name: 'Copy message' });
    expect(copy).toHaveAttribute('title', 'Copy message · Dec 21, 15:19:30');

    // Act click Copy and assert confirmation preserves the timestamp tooltip.
    fireEvent.click(copy);
    const copied = await within(answerOverlay).findByRole('button', { name: 'Copied' });
    expect(writeText).toHaveBeenCalledWith('First line answer body');
    expect(copied).toHaveAttribute('title', 'Copied · Dec 21, 15:19:30');
  } finally {
    vi.unstubAllGlobals();
  }
});

// Touch devices toggle the floating message overlay on tap while ignoring interactive elements and desktop clicks.
it('toggles message overlay on tap for touch devices without pinning on hover-capable desktops', async () => {
  // Arrange a touch matchMedia stub and two messages with an expandable Technical details control.
  let touch = true;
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
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
  try {
    const rows: Activity[] = [
      {
        cursor: 1,
        created_at: new Date(2026, 11, 21, 15, 20, 0).toISOString(),
        kind: 'input_sent',
        chat: {
          attempt_id: 1,
          item_id: 'p1',
          text: 'First touch prompt',
          delivery: 'refused',
          error: 'refused by agent',
        },
      },
      {
        cursor: 2,
        created_at: new Date(2026, 11, 21, 15, 21, 0).toISOString(),
        kind: 'text',
        chat: { attempt_id: 1, item_id: 'a1', text: 'Second touch answer' },
      },
    ];
    history(rows);

    const first = (await screen.findByText('First touch prompt')).closest(
      'article.sf-message-prompt',
    ) as HTMLElement | null;
    const second = (await screen.findByText('Second touch answer')).closest(
      'article.sf-message-answer',
    ) as HTMLElement | null;
    if (!first || !second) throw new Error('Missing touch messages');

    // Act tap first message body on touch.
    fireEvent.click(within(first).getByText('First touch prompt'));
    // Assert first message opens its overlay.
    expect(first).toHaveAttribute('data-meta-open', 'true');
    expect(second).not.toHaveAttribute('data-meta-open');

    // Act click Copy inside the open overlay.
    fireEvent.click(await within(first).findByRole('button', { name: 'Copy message' }));
    // Assert Copy completes and keeps the overlay open instead of toggling it closed.
    await within(first).findByRole('button', { name: 'Copied' });
    expect(first).toHaveAttribute('data-meta-open', 'true');

    // Act tap Technical details summary inside the message.
    fireEvent.click(within(first).getByText('Technical details'));
    // Assert interacting with summary does not toggle the overlay state.
    expect(first).toHaveAttribute('data-meta-open', 'true');

    // Act tap while text is selected on the message.
    const getSelectionSpy = vi
      .spyOn(window, 'getSelection')
      .mockReturnValue({ toString: () => 'First touch' } as Selection);
    fireEvent.click(within(first).getByText('First touch prompt'));
    getSelectionSpy.mockRestore();
    // Assert active text selection does not toggle the overlay closed.
    expect(first).toHaveAttribute('data-meta-open', 'true');

    // Act tap the second message.
    fireEvent.click(within(second).getByText('Second touch answer'));
    // Assert only the second message remains open.
    expect(first).not.toHaveAttribute('data-meta-open');
    expect(second).toHaveAttribute('data-meta-open', 'true');

    // Act tap outside any message via document pointerdown.
    fireEvent.pointerDown(document.body);
    // Assert outside tap dismisses the open overlay.
    expect(second).not.toHaveAttribute('data-meta-open');

    // Act tap second message again, then press Escape.
    fireEvent.click(within(second).getByText('Second touch answer'));
    expect(second).toHaveAttribute('data-meta-open', 'true');
    fireEvent.keyDown(document, { key: 'Escape' });
    // Assert Escape dismisses the open overlay.
    expect(second).not.toHaveAttribute('data-meta-open');

    // Act switch to a hover-capable desktop pointer and click a message.
    touch = false;
    fireEvent.click(within(first).getByText('First touch prompt'));
    // Assert desktop click does not pin the overlay open.
    expect(first).not.toHaveAttribute('data-meta-open');
  } finally {
    window.matchMedia = originalMatchMedia;
    vi.unstubAllGlobals();
  }
});
