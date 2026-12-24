import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { Action, TranscriptEntry, WebSessionSummary } from '../../api/types';
import styles from '../../styles.css?inline';
import { renderStream as render } from '../../test/virtual';
import { type TranscriptPosition, TranscriptView } from './TranscriptView';

// Verified waits show the matching status note and result sections across the five operator scenarios.
it.each([
  [
    'Incremental',
    [{ outcome: 'completed', response: 'First report' }, {}],
    undefined,
    false,
    false,
    false,
  ],
  [
    'Mixed',
    [{ inactive: true }, { outcome: 'completed', response: 'Second report' }],
    undefined,
    true,
    false,
    false,
  ],
  ['All inactive', [{ inactive: true }], 'Inactive', true, false, false],
  ['Timed out mixed', [{ inactive: true }, {}], 'Timed out', true, true, true],
  ['Operator stop', [{ outcome: 'stopped', stopped_by: 'user' }], undefined, false, false, false],
] as const)(
  'renders verified wait details for %s',
  async (_, targets, note, inactive, waiting, timedOut) => {
    // Arrange a verified action with role metadata from the monitor snapshot.
    const action: Action = {
      id: 'wait',
      owner: 'task',
      tool: 'subagent_wait',
      invoked: 1,
      returned: 2,
      invoked_at: '2026-12-17T08:00:00Z',
      timeout_seconds: 300,
      timed_out: timedOut,
      targets: targets.map((target, index) => ({
        local_id: String(index),
        session_id: `child-${index}`,
        ...target,
      })),
    };
    const sessions = ['investigator', 'coder'].map(
      (agent, index) => ({ id: `child-${index}`, agent }) as WebSessionSummary,
    );
    const onSelect = vi.fn();
    render(
      <TranscriptView
        sessionId="parent"
        sessions={sessions}
        entries={[]}
        history={[waitHistoryRow(action)]}
        onSelect={onSelect}
        subagentRoles={{}}
      />,
    );

    // Act by opening the compact disclosure.
    const summary = await screen.findByRole('button', { name: /investigator/ });
    expect(summary).toHaveAttribute('aria-expanded', 'false');
    expect(summary).not.toHaveTextContent(/Waited|Waiting/);
    fireEvent.click(summary);

    // Assert matching summary note and body sections.
    if (note) expect(within(summary).getByText(note)).toBeVisible();
    else expect(within(summary).queryByText(/result|Pending|Error/)).toBeNull();
    expect(summary).toHaveAttribute('aria-expanded', 'true');
    expect(screen.queryByText(/^(Any|All|Operation|State)$/)).toBeNull();
    await waitFor(() => expect(screen.getByText('5m')).toBeVisible());
    expect(Boolean(screen.queryByText('Inactive sessions'))).toBe(inactive);
    expect(Boolean(screen.queryByText('Waiting targets'))).toBe(waiting);
    for (const target of targets) {
      if ('response' in target) expect(screen.getByText(target.response)).toBeVisible();
      if ('stopped_by' in target) {
        expect(screen.getByText('Stopped')).toBeVisible();
        expect(screen.getByRole('img', { name: 'investigator: stopped' })).toBeVisible();
        expect(screen.queryByText('(empty response)')).toBeNull();
        expect(screen.queryByRole('button', { name: 'Copy' })).toBeNull();
      }
    }
    // Act by selecting the first target.
    fireEvent.click(screen.getAllByRole('button', { name: 'investigator' })[0] as HTMLElement);

    // Assert navigation opens the target session.
    expect(onSelect).toHaveBeenCalledWith('child-0');
  },
);

// A long response can be copied without first removing its height cap.
it('copies and toggles a long verified wait response', async () => {
  // Arrange a long report with a clipboard spy.
  const response = Array.from({ length: 11 }, (_, i) => `report line ${i + 1}`).join('\n');
  const writeText = vi.fn().mockResolvedValue(undefined);
  const original = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
  try {
    const action: Action = {
      id: 'wait',
      owner: 'task',
      tool: 'subagent_wait',
      invoked: 1,
      returned: 2,
      invoked_at: '2026-12-17T08:00:00Z',
      timeout_seconds: 300,
      targets: [{ local_id: 'a', outcome: 'completed', response }],
    };
    render(
      <TranscriptView
        sessionId="parent"
        entries={[]}
        history={[waitHistoryRow(action)]}
        onSelect={vi.fn()}
        subagentRoles={{}}
      />,
    );

    // Act by opening the wait and copying its result.
    fireEvent.click(await screen.findByRole('button', { name: /Subagent/ }));
    fireEvent.click(screen.getByRole('button', { name: 'Copy' }));

    // Assert the clipboard receives the original multiline response.
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(response));

    // Act by opening the full report.
    fireEvent.click(screen.getByRole('button', { name: 'Show all (11 lines)' }));

    // Assert the toggle reflects the expanded report.
    expect(screen.getByRole('button', { name: 'Show less' })).toHaveAttribute(
      'aria-expanded',
      'true',
    );
    // Act by restoring the preview.
    fireEvent.click(screen.getByRole('button', { name: 'Show less' }));

    // Assert the toggle reflects the capped preview.
    expect(screen.getByRole('button', { name: 'Show all (11 lines)' })).toHaveAttribute(
      'aria-expanded',
      'false',
    );
  } finally {
    if (original) Object.defineProperty(navigator, 'clipboard', original);
    else Reflect.deleteProperty(navigator, 'clipboard');
  }
});

// Verified waits participate in toolbar folding and restore their position state on return.
it('folds verified and native waits together and restores their saved overrides', async () => {
  // Arrange two verified waits alongside a native panel.
  const action: Action = {
    id: 'first',
    owner: 'task',
    tool: 'subagent_wait',
    invoked: 1,
    returned: 2,
    invoked_at: '2026-12-17T08:00:00Z',
    timeout_seconds: 300,
    targets: [{ local_id: 'a', inactive: true }],
  };
  const positions = new Map<string, TranscriptPosition>();
  const transcript = (
    <TranscriptView
      sessionId="parent"
      positions={positions}
      entries={[
        makeEntry(1, {
          kind: 'subagent',
          subagent: {
            op: 'subagent_wait',
            state: 'failed',
            error_text: 'Native diagnostic',
            list_parsed: false,
            status_parsed: false,
            wait_parsed: false,
            wait_timeout: false,
          },
        }),
      ]}
      history={[waitHistoryRow(action), waitHistoryRow({ ...action, id: 'second', invoked: 3 })]}
      subagentRoles={{}}
    />
  );
  const { unmount } = render(transcript);

  // Act by opening each wait independently.
  for (const wait of await screen.findAllByRole('button', { name: /Wait/ })) fireEvent.click(wait);

  // Assert all three waits open without Waited text.
  const waits = screen.getAllByRole('button', { name: /Wait/ });
  expect(waits).toHaveLength(3);
  for (const wait of waits) {
    expect(wait).toHaveAttribute('aria-expanded', 'true');
    expect(wait).not.toHaveTextContent(/Waited|Waiting/);
  }
  await waitFor(() => expect(screen.getByText('Native diagnostic')).toBeVisible());

  // Act by leaving and returning to the same transcript.
  unmount();
  render(transcript);

  // Assert the transcript restores the expanded waits.
  const restored = await screen.findAllByRole('button', { name: /Wait/ });
  expect(restored).toHaveLength(3);
  for (const wait of restored) expect(wait).toHaveAttribute('aria-expanded', 'true');

  // Act by folding the same disclosures independently.
  for (const wait of restored) fireEvent.click(wait);

  // Assert all waits are collapsed, including the verified action rows.
  for (const wait of restored) expect(wait).toHaveAttribute('aria-expanded', 'false');
  expect(screen.getAllByRole('button', { name: /Subagent/ })).toHaveLength(2);
});

// Builds an action-only history row, without a corresponding native transcript entry.
function waitHistoryRow(action: Action) {
  return {
    cursor: action.invoked,
    slot: 0,
    action,
    seq: 1,
    prompt_number: 1,
    created_at: action.invoked_at,
    kind: 'call_invoked',
  };
}

function makeEntry(index: number, overrides: Partial<TranscriptEntry> = {}): TranscriptEntry {
  return {
    index,
    kind: 'prompt',
    hidden: false,
    turn_number: 1,
    created_at: '2026-12-17T08:00:00Z',
    status: 'info',
    text: `Prompt body ${index}`,
    ...overrides,
  };
}

function mockScrollMetrics(
  el: HTMLElement,
  metrics: { scrollHeight: number; clientHeight: number; scrollTop: number },
): void {
  Object.defineProperty(el, 'scrollHeight', {
    configurable: true,
    value: metrics.scrollHeight,
  });
  Object.defineProperty(el, 'clientHeight', {
    configurable: true,
    value: metrics.clientHeight,
  });
  let currentScrollTop = metrics.scrollTop;
  Object.defineProperty(el, 'scrollTop', {
    configurable: true,
    get: () => currentScrollTop,
    set: (next: number) => {
      currentScrollTop = next;
    },
  });
}

// Workflow reads expose the stage and diagnostic, not structured internal metadata.
it('renders compact workflow reads and foreign names in the transcript', async () => {
  // Arrange neighboring successful, empty, failed and foreign tool rows.
  const entries = [
    makeEntry(0, {
      kind: 'workflow',
      workflow_call: {
        op: 'workflow_inspect',
        state: 'succeeded',
        workflow_id: 'coding',
        stage_id: 'implement',
        stage_summary: 'Apply the changes.',
        run_status: 'replaced',
        reason: 'Switched workflows.',
        successor_id: 'opaque-successor',
        run_id: 'opaque-run',
        revision: 47,
      },
    }),
    makeEntry(1, {
      kind: 'workflow',
      workflow_call: {
        op: 'workflow_find',
        state: 'succeeded',
        runs: [],
      },
    }),
    makeEntry(2, {
      kind: 'workflow',
      status: 'failure',
      workflow_call: {
        op: 'workflow_inspect',
        state: 'failed',
        error_text: 'Cannot read this run.',
      },
    }),
    makeEntry(3, {
      kind: 'tool',
      text: '',
      tool_name: 'workflow_transition',
      tool_server: 'other',
      status: 'failure',
      tool_state: 'failed',
    }),
    makeEntry(4, {
      kind: 'workflow',
      workflow_call: { op: 'workflow_inspect', state: 'succeeded', raw_result: 'Unparsed\nreply' },
    }),
  ];
  // Act on the disclosure controls.
  const { container } = render(
    <>
      <style>{styles}</style>
      <TranscriptView sessionId="sf-1" entries={entries} subagentRoles={{}} />
    </>,
  );
  fireEvent.click(
    await screen.findByRole('button', { name: /workflow_inspect \(1\).*workflow_find/ }),
  );
  const inspected = screen.getByText('coding · Inspected · replaced');
  expect(inspected).toHaveStyle({ flexGrow: '0', flexShrink: '1' });
  expect(inspected.parentElement?.querySelector('.sf-workflow-call-preview')).toHaveStyle({
    flexGrow: '1',
    flexBasis: '0px',
  });
  expect(screen.getByText('Workflows · None active').closest('.sf-entry-panel')).toHaveClass(
    'sf-entry-static',
  );
  const failedTool = screen.getByText('other/workflow_transition');
  expect(failedTool).toBeVisible();
  expect(
    failedTool.closest('.sf-entry-header')?.querySelector('svg[data-entity="tool"]'),
  ).toHaveAttribute('data-call-state', 'failed');
  expect(container).not.toHaveTextContent(/\(failed\)|\(succeeded\)|\(pending\)/);
  expect(container).not.toHaveTextContent(/opaque-run|run_id|revision|47/);
  fireEvent.click(inspected);
  const failedWorkflowIcon = container.querySelector(
    'svg[data-entity="workflow"][data-call-state="failed"]',
  );
  const failureHeader = failedWorkflowIcon?.closest('.sf-entry-toggle');
  if (!failureHeader) throw new Error('Missing failed workflow header');
  fireEvent.click(failureHeader);
  // Assert expanded details and failure icon state without text badge or card border.
  expect(screen.getByText('replaced')).toBeInTheDocument();
  expect(
    screen.getByText('Switched workflows.', { selector: '.sf-structured-body div' }),
  ).toBeInTheDocument();
  fireEvent.click(screen.getAllByText('Workflow · Inspect').at(-1) as HTMLElement);
  expect(screen.getByText('Unparsed reply')).toBeVisible();
  const workflowError = screen.getByText('Cannot read this run.', {
    selector: '.sf-payload[data-error="true"] pre',
  });
  expect(workflowError).toBeVisible();
  expect(failedWorkflowIcon?.closest('.sf-entry-panel')).toHaveClass('sf-status-failure');
  expect(screen.queryByText('Failed')).toBeNull();
  expect(container).not.toHaveTextContent(/opaque-run|opaque-successor|run_id|revision|47/);
});

// Turn failure and session inactivity end the clock for an unmatched native start.
it('omits unknown execution duration on a failed or inactive turn', () => {
  // Arrange one unmatched call and its failed turn followed by a new call.
  vi.useFakeTimers();
  try {
    const start = new Date('2026-01-01T00:00:00Z').toISOString();
    vi.setSystemTime(new Date(start));
    const first = makeEntry(1, { kind: 'tool', tool_state: 'pending', created_at: start });
    const failed = makeEntry(2, { kind: 'turn_failed', status: 'failure', created_at: start });
    const next = makeEntry(3, { ...first, index: 3, turn_number: 2 });
    const view = (sessionActive: boolean, entries = [first, failed, next]) => (
      <TranscriptView
        sessionId="sf-turn"
        entries={entries}
        sessionActive={sessionActive}
        activeTurn={entries.includes(next) ? 2 : undefined}
        subagentRoles={{}}
      />
    );
    // Act by viewing the failure while the session summary still reports it as active.
    const { container, rerender } = render(view(true, [first, failed]));
    expect(container.querySelector('.sf-op-duration')).toBeNull();
    // Act by viewing the second live turn.
    rerender(view(true));
    act(() => vi.advanceTimersByTime(2000));
    // Assert the old call remains untimed while the new one ticks.
    expect([...container.querySelectorAll('.sf-op-duration')].map((e) => e.textContent)).toEqual([
      '2s',
    ]);
    // Act by ending the session without a tool result.
    rerender(view(false));
    act(() => vi.advanceTimersByTime(3000));
    // Assert neither call claims a known duration.
    expect(container.querySelector('.sf-op-duration')).toBeNull();
  } finally {
    vi.useRealTimers();
  }
});

// Steering keeps an earlier call live, but never supplies an execution end time.
it.each(['result', 'stop'] as const)(
  'keeps an earlier tool ticking through steering until %s',
  (end) => {
    // Arrange an accepted prompt and a pending tool on the first turn.
    vi.useFakeTimers();
    try {
      const start = new Date('2026-01-01T00:00:00Z');
      vi.setSystemTime(start);
      const accepted = makeEntry(1, {
        kind: 'prompt',
        event_kind: 'turn_accepted',
        text: 'Start the work',
      });
      const tool = makeEntry(2, {
        kind: 'tool',
        tool_state: 'pending',
        created_at: start.toISOString(),
      });
      const steer = makeEntry(3, {
        kind: 'prompt',
        event_kind: 'turn_steered',
        turn_number: 2,
        text: 'Adjust the work',
      });
      const view = (entries: TranscriptEntry[], sessionActive = true) => (
        <TranscriptView
          sessionId="sf-steered"
          entries={entries}
          sessionActive={sessionActive}
          activeTurn={sessionActive ? 1 : undefined}
          subagentRoles={{}}
        />
      );
      const { rerender } = render(view([accepted, tool]));
      act(() => vi.advanceTimersByTime(1000));
      expect(screen.getByText('1s')).toBeVisible();

      // Act by adding a delivered steer and advancing the clock.
      rerender(view([accepted, tool, steer]));
      act(() => vi.advanceTimersByTime(2000));
      // Assert the earlier tool keeps ticking after the new prompt.
      expect(screen.getByText('3s')).toBeVisible();

      if (end === 'result') {
        // Act by applying a late result to the original tool.
        const completed = {
          ...tool,
          tool_state: 'succeeded' as const,
          completed_at: new Date(start.getTime() + 2000).toISOString(),
        };
        rerender(view([accepted, completed, steer]));
        act(() => vi.advanceTimersByTime(5000));
        // Assert the recorded interval replaces the live duration and stays fixed.
        expect(screen.getByText('2s')).toBeVisible();
        expect(screen.queryByText('3s')).toBeNull();
      } else {
        // Act by ending the steered run without an observed tool result.
        rerender(view([accepted, tool, steer], false));
        act(() => vi.advanceTimersByTime(5000));
        // Assert the unmatched tool has no displayed duration.
        expect(screen.queryByText(/^\d+s$/)).toBeNull();
      }
    } finally {
      vi.useRealTimers();
    }
  },
);

// A pending native call ticks until its completion stamp arrives; adjacent outcomes remain instantaneous.
it('ticks pending transcript entries and freezes at the recorded completion', () => {
  // Arrange a pending native tool and adjacent standalone outcome.
  vi.useFakeTimers();
  try {
    const start = new Date(2026, 11, 21, 1, 21, 38);
    vi.setSystemTime(start);
    const tool = makeEntry(1, {
      kind: 'tool',
      tool_state: 'pending',
      created_at: start.toISOString(),
    });
    const history = [
      {
        cursor: 9,
        slot: 0,
        seq: 9,
        prompt_number: 0,
        kind: 'turn_finished',
        created_at: start.toISOString(),
        outcome: 'stopped' as const,
      },
    ];
    // Act by rendering the pending tool and advancing its clock.
    const { rerender } = render(
      <TranscriptView
        sessionId="sf-timing"
        sessionActive
        activeTurn={1}
        entries={[tool]}
        history={history}
        subagentRoles={{}}
      />,
    );
    act(() => vi.advanceTimersByTime(2000));
    // Assert the duration ticks and both timestamps expose hover precision.
    expect(screen.getByText('2s')).toBeVisible();
    expect(screen.getAllByTitle('Dec 21, 01:21:38')).toHaveLength(2);
    expect(screen.getByTitle('Stopped').parentElement).not.toHaveTextContent('2s');
    // Act by settling the call at the recorded finish time and advancing the clock again.
    const completed = {
      ...tool,
      tool_state: 'succeeded' as const,
      completed_at: new Date(start.getTime() + 1000).toISOString(),
    };
    rerender(
      <TranscriptView
        sessionId="sf-timing"
        sessionActive
        activeTurn={1}
        entries={[completed]}
        history={history}
        subagentRoles={{}}
      />,
    );
    act(() => vi.advanceTimersByTime(5000));
    // Assert the settled duration reflects the actual finish rather than elapsed wall time.
    expect(screen.getByText('1s')).toBeVisible();
    expect(screen.queryByText('2s')).toBeNull();
  } finally {
    vi.useRealTimers();
  }
});

// Subagent Detail uses explicit child settlements but leaves the unmatched native wait as a generic tool.
it('renders a direct-child settlement before lifecycle filters and does not parse a generic wait', async () => {
  // Arrange the production wire shapes of a settlement and an unmatched wait result.
  const child = {
    session_id: 'direct',
    agent: 'extractor',
    description: 'Scan sources',
    prompt_number: 1,
    outcome: 'completed' as const,
    response: 'Found the source',
  };
  const entry = makeEntry(2, {
    kind: 'tool',
    tool_name: 'subagent_wait',
    tool_state: 'succeeded',
    result: '{"results":[]}',
  });
  const onSelect = vi.fn();
  render(
    <TranscriptView
      sessionId="parent"
      onSelect={onSelect}
      entries={[entry]}
      subagentRoles={{}}
      history={[
        {
          cursor: 1,
          slot: 0,
          seq: 0,
          prompt_number: 0,
          kind: 'turn_finished',
          created_at: entry.created_at,
          child_settlement: child,
        },
      ]}
    />,
  );
  // Act by opening the child and independently expanding both payloads.
  fireEvent.click(await screen.findByRole('button', { name: 'extractor · Scan sources' }));
  fireEvent.click(screen.getByRole('button', { name: 'Finished details' }));
  fireEvent.click(screen.getByRole('button', { name: /subagent_wait/ }));
  // Assert that the parent timeline shows the settlement and the tool's original result, not a parsed wait.
  expect(onSelect).toHaveBeenCalledWith('direct');
  expect(screen.getByText('Finished ·')).toBeVisible();
  expect(screen.getByText('Found the source')).toBeVisible();
  expect(screen.getByText('{"results":[]}')).toBeVisible();
  expect(screen.queryByRole('img', { name: /Wait:/ })).toBeNull();
});

// A group grows around an earlier selection and restores its individual rows after moving between views.
it('keeps new members expanded across a cropped and remounted transcript', async () => {
  // Arrange two intermediate steps and stream-scoped persisted membership.
  const members = new Set<string>();
  const thought = (n: number) => makeEntry(n, { kind: 'thinking', text: `Reasoning ${n}` });
  const view = (entries: TranscriptEntry[]) => (
    <TranscriptView
      sessionId="scope"
      entries={entries}
      subagentRoles={{}}
      expandedMembers={members}
    />
  );
  const mounted = render(view([thought(2), thought(3)]));
  // Act by expanding, joining both edges, then remounting with only new appended members.
  fireEvent.click(await screen.findByRole('button', { name: /2 thoughts/ }));
  mounted.rerender(view([thought(1), thought(2), thought(3), thought(4), thought(5)]));
  mounted.unmount();
  render(view([thought(4), thought(5)]));
  // Assert the new members preserve the group and remain separate virtual items.
  expect(await screen.findByRole('button', { name: /2 thoughts/ })).toHaveAttribute(
    'aria-expanded',
    'true',
  );
  expect(screen.getByRole('button', { name: /Reasoning 4/ })).toBeVisible();
  expect(screen.getByRole('button', { name: /Reasoning 5/ })).toBeVisible();
});

// A collapsed group's reading position survives a prepend that changes its first member.
it('restores a saved collapsed group when earlier members coalesce with it', async () => {
  // Arrange a measured transcript and a positioned collapsed header.
  const positions = new Map<string, TranscriptPosition>();
  const thought = (n: number) => makeEntry(n, { kind: 'thinking', text: `Reasoning ${n}` });
  const client = new QueryClient();
  const pane = (entries: TranscriptEntry[]) => (
    <QueryClientProvider client={client}>
      <TranscriptView
        sessionId="scope"
        entries={entries}
        positions={positions}
        subagentRoles={{}}
        pages={{ before: false, after: true, busy: false }}
      />
    </QueryClientProvider>
  );
  const mounted = render(pane([thought(100), thought(101)]));
  const scroll = screen.getByTestId('transcript-scroll-container');
  const group = (await screen.findByRole('button', { name: /2 thoughts/ })).closest(
    '[data-member]',
  );
  if (!group) throw new Error('Missing collapsed row');
  vi.spyOn(group, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 0, 300, 30));
  vi.spyOn(scroll, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 5, 300, 600));
  fireEvent.scroll(scroll);

  // Act by leaving the view and returning with a larger cut and a coalescing member.
  mounted.unmount();
  const earlier = Array.from({ length: 40 }, (_, i) =>
    makeEntry(i + 1, { kind: 'answer', text: `Earlier message ${i + 1}` }),
  );
  render(pane([...earlier, thought(99), thought(100), thought(101)]));

  // Assert the group, not the top of the prepended page, is restored.
  expect(await screen.findByRole('button', { name: /3 thoughts/ })).toHaveAttribute(
    'aria-expanded',
    'false',
  );
  expect(screen.queryByText('Earlier message 1')).toBeNull();
  expect(positions.get('scope')).toMatchObject({ anchor: '100', offset: 5 });
});

// Starting and successfully settling an adjacent tool preserves the collapsed tail row.
it('groups live calls immediately and pins failures and inactive calls outside the group', async () => {
  // Arrange an existing collapsed group and a tool about to start on its turn.
  try {
    const thought = makeEntry(1, { kind: 'thinking', text: 'Independent reasoning' });
    const prior = makeEntry(2, { kind: 'tool', tool_name: 'bash', tool_state: 'succeeded' });
    const tool = makeEntry(3, {
      kind: 'tool',
      tool_name: 'read',
      tool_state: 'pending',
      subject: 'src/main.ts',
      created_at: '2026-12-17T08:00:01Z',
    });
    const view = (entry?: TranscriptEntry, sessionActive = true) => (
      <TranscriptView
        sessionId="active"
        entries={entry ? [thought, prior, entry] : [thought, prior]}
        sessionActive={sessionActive}
        activeTurn={1}
        subagentRoles={{}}
      />
    );
    const { rerender } = render(view());
    const viewport = screen.getByTestId('transcript-scroll-container');
    const group = await screen.findByRole('button', { name: /bash \(1\), 1 thought/ });
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-12-17T08:00:02Z'));
    const rows = () => viewport.querySelectorAll('[data-member]');
    expect(rows()).toHaveLength(1);

    // Act by starting the read, then let its elapsed time tick.
    rerender(view(tool));
    // Assert the running summary takes the existing row, not a second row.
    expect(within(group).getByRole('img', { name: 'Steps: running' })).toBeVisible();
    expect(group).toHaveTextContent('read · src/main.ts');
    expect(group).toHaveTextContent('2s');
    expect(rows()).toHaveLength(1);
    act(() => vi.advanceTimersByTime(1000));
    expect(group).toHaveTextContent('3s');

    // Act by settling successfully.
    rerender(view({ ...tool, tool_state: 'succeeded', completed_at: '2026-12-17T08:00:03Z' }));
    // Assert the same collapsed row returns to thought preview and stops ticking.
    expect(group).toHaveAttribute('aria-expanded', 'false');
    expect(group).toHaveTextContent('Independent reasoning');
    expect(group).not.toHaveTextContent('src/main.ts');
    expect(screen.queryByRole('img', { name: 'Steps: running' })).toBeNull();
    expect(rows()).toHaveLength(1);
    act(() => vi.advanceTimersByTime(1000));
    expect(group).toHaveTextContent('3s');

    // Act by observing the failure outcome instead.
    rerender(view({ ...tool, tool_state: 'failed', result: 'Failed to read' }));
    // Assert failure stays visible as its own row.
    expect(rows()).toHaveLength(2);
    expect(screen.getByRole('img', { name: 'Tool: failed' })).toBeVisible();

    // Act by opening an inactive turn with an unfinished call.
    rerender(view(tool, false));
    // Assert the orphan remains outside with no running indicator.
    expect(rows()).toHaveLength(2);
    expect(group).not.toHaveTextContent('read (1)');
    expect(screen.queryByRole('img', { name: /: running$/ })).toBeNull();
  } finally {
    vi.useRealTimers();
  }
});

// An unsaved attached cut initially shows its last row without a later update.
it('opens an unvisited attached transcript at the live end', async () => {
  // Arrange a compact overflowing cut with a unique row at each edge.
  const entries = Array.from({ length: 50 }, (_, index) =>
    makeEntry(index + 1, { kind: 'answer', text: `Message ${index + 1}` }),
  );
  // Act by opening the session without a saved position.
  render(<TranscriptView sessionId="fresh" entries={entries} subagentRoles={{}} />);
  const viewport = screen.getByTestId('transcript-scroll-container');

  // Assert the measured virtual window renders the last row, not the head.
  await waitFor(() => expect(viewport.querySelector('[data-cursor="50"]')).not.toBeNull());
  expect(viewport.querySelector('[data-cursor="1"]')).toBeNull();
});

// A long transcript renders a viewport-sized subset and separates forward paging from jumping to latest.
it('virtualizes both cuts and routes head, adjacent, and live-tail navigation independently', async () => {
  // Arrange distant pages of collapsed thinking rows in a measured viewport.
  const older = vi.fn();
  const newer = vi.fn();
  const top = vi.fn(async () => true);
  const latest = vi.fn(async () => true);
  const entries = Array.from({ length: 200 }, (_, index) =>
    makeEntry(index + 1, { kind: 'thinking', text: `Passage ${index + 1}` }),
  );
  const pane = (atHead: boolean) => (
    <TranscriptView
      sessionId="s"
      entries={entries}
      subagentRoles={{}}
      pages={{ before: !atHead, after: atHead, busy: false, older, newer, top, latest }}
    />
  );
  const { rerender } = render(pane(false));
  const viewport = () => screen.getByTestId('transcript-scroll-container');
  expect(viewport().querySelectorAll('article')).toHaveLength(0);
  fireEvent.click(await screen.findByRole('button', { name: /200 thoughts/ }));
  expect(viewport().querySelectorAll('article').length).toBeLessThan(entries.length);
  expect(viewport().querySelectorAll('article').length).toBeGreaterThan(0);
  expect(screen.queryByRole('button', { name: /expand all|collapse all/ })).toBeNull();

  // Act by jumping from the middle to the true head, then requesting an adjacent newer page.
  mockScrollMetrics(viewport(), { scrollHeight: 1000, clientHeight: 400, scrollTop: 200 });
  fireEvent.scroll(viewport());
  fireEvent.click(await screen.findByRole('button', { name: 'Jump to top' }));
  await waitFor(() => expect(top).toHaveBeenCalledOnce());
  rerender(pane(true));
  mockScrollMetrics(viewport(), { scrollHeight: 1000, clientHeight: 400, scrollTop: 0 });
  fireEvent.scroll(viewport());
  viewport().scrollTop = 600;
  fireEvent.scroll(viewport());
  expect(newer).not.toHaveBeenCalled();
  // Act by intentionally continuing from the edge.
  fireEvent.keyDown(viewport(), { key: 'PageDown' });
  await waitFor(() => expect(newer).toHaveBeenCalledOnce());
  expect(latest).not.toHaveBeenCalled();

  // Assert the floating tail action is separate and does not drain the skipped pages.
  fireEvent.click(await screen.findByRole('button', { name: 'Jump to latest' }));
  await waitFor(() => expect(latest).toHaveBeenCalledOnce());
  expect(older).not.toHaveBeenCalled();
});

describe('TranscriptView folding and auto-follow', () => {
  // Expanded live groups retain their child disclosures as calls settle and new answers arrive.
  it('shows messages in full, folds activity and preserves manual toggles across live patches', async () => {
    // Arrange prompt, answer, thinking, and tool entries.
    const promptEntry = makeEntry(0, { kind: 'prompt', text: 'UNIQUE_PROMPT_FULL_BODY' });
    const thinkingEntry = makeEntry(1, { kind: 'thinking', text: 'UNIQUE_THINKING_FULL_BODY' });
    const toolEntry = makeEntry(2, {
      kind: 'tool',
      tool_name: 'run_command',
      tool_state: 'pending',
      detail: 'go test ./...',
      result: 'UNIQUE_TOOL_RESULT_BODY',
    });
    const answerEntry = makeEntry(3, {
      kind: 'answer',
      text: 'Answer heading\n\nUNIQUE_ANSWER_SECOND_LINE',
    });
    const initialEntries: TranscriptEntry[] = [promptEntry, thinkingEntry, toolEntry, answerEntry];

    const { rerender } = render(
      <TranscriptView
        sessionId="sf-1"
        sessionActive
        activeTurn={1}
        entries={initialEntries}
        subagentRoles={{}}
      />,
    );

    // Assert the prompt and answer show their bodies once without expanding activity.
    await waitFor(() => expect(screen.getByText('UNIQUE_PROMPT_FULL_BODY')).toBeVisible());
    expect(screen.getByText('UNIQUE_ANSWER_SECOND_LINE')).toBeVisible();
    const answerHeader = screen.getByText('Answer').closest('.sf-entry-toggle');
    fireEvent.click(screen.getByText('Answer'));
    expect(answerHeader).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByText('UNIQUE_TOOL_RESULT_BODY')).not.toBeInTheDocument();

    // Act by opening the live step group, then its tool disclosure.
    fireEvent.click(screen.getByRole('button', { name: /run_command \(1\), 1 thought/ }));
    const toolIcon = screen.getByRole('img', { name: 'Tool: running' });
    expect(toolIcon).toBeVisible();
    expect(toolIcon).toHaveAttribute('data-call-state', 'pending');
    const toolHeader = toolIcon.closest('.sf-entry-toggle');
    expect(toolHeader).not.toBeNull();
    if (!toolHeader) {
      throw new Error('expected tool collapse header');
    }
    fireEvent.click(toolHeader);
    expect(screen.getByText('UNIQUE_TOOL_RESULT_BODY')).toBeInTheDocument();

    // Act apply live patch updating entry 2 and appending entry 4.
    const updatedEntries: TranscriptEntry[] = [
      promptEntry,
      thinkingEntry,
      {
        ...toolEntry,
        tool_state: 'succeeded',
        result: 'UPDATED_TOOL_RESULT_BODY',
      },
      answerEntry,
      makeEntry(4, { kind: 'answer', text: 'New streamed answer\n\nUNIQUE_STREAMED_BODY' }),
    ];
    rerender(<TranscriptView sessionId="sf-1" entries={updatedEntries} subagentRoles={{}} />);

    // Assert its group and its child tool both retain their manual disclosures after settling.
    expect(screen.getByRole('button', { name: /run_command \(1\), 1 thought/ })).toHaveAttribute(
      'aria-expanded',
      'true',
    );
    expect(screen.getByText('UPDATED_TOOL_RESULT_BODY')).toBeInTheDocument();
    expect(answerHeader).toHaveAttribute('aria-expanded', 'false');
    expect(screen.getByText('UNIQUE_STREAMED_BODY')).toBeVisible();

    // Act by reopening the older answer without changing the streamed row.
    fireEvent.click(screen.getAllByRole('button', { name: /Answer/ })[0] as HTMLElement);
    // Assert the answer body is restored and no toolbar is necessary.
    expect(screen.getByText('UNIQUE_ANSWER_SECOND_LINE')).toBeInTheDocument();
    expect(screen.getByText('UNIQUE_STREAMED_BODY')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /expand all|collapse all/i }),
    ).not.toBeInTheDocument();
  });

  // Verifies auto-follow scrolls on arrival at bottom, pauses on user scroll-up, and resumes on Jump to live tail.
  it('auto-follows at bottom, pauses on user scroll-up, and resumes via Jump to live tail', () => {
    const entries = [makeEntry(0, { text: 'first' }), makeEntry(1, { text: 'second' })];
    const { rerender } = render(
      <TranscriptView sessionId="sf-1" entries={entries} subagentRoles={{}} />,
    );

    const scroller = screen.getByTestId('transcript-scroll-container');
    mockScrollMetrics(scroller, { scrollHeight: 1000, clientHeight: 400, scrollTop: 600 });

    // Act append new entry while at bottom -> auto-scrolls to new scrollHeight.
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1200 });
    rerender(
      <TranscriptView
        sessionId="sf-1"
        entries={[...entries, makeEntry(2, { text: 'third' })]}
        subagentRoles={{}}
      />,
    );
    expect(scroller.scrollTop).toBe(1200);
    expect(screen.queryByRole('button', { name: /latest/i })).not.toBeInTheDocument();

    // Act user scrolls up well above the 20px bottom threshold.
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
    expect(scroller.scrollTop).toBe(1500);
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
      expect(viewport.scrollTop).toBe(700);
      expect(screen.queryByRole('button', { name: /latest/i })).toBeNull();

      // Act by leaving the tail and shrinking again.
      fireEvent.wheel(viewport, { deltaY: -100 });
      viewport.scrollTop = 600;
      fireEvent.scroll(viewport);
      height = 400;
      act(() => callbacks.get(viewport)?.());
      // Assert the paused reader stays put.
      expect(viewport.scrollTop).toBe(600);
      expect(screen.getByRole('button', { name: /latest/i })).toBeVisible();
    } finally {
      vi.unstubAllGlobals();
    }
  });

  // Verifies SubagentCallBody hides raw_result on init while displaying structured subagent/workflow lists.
  it('omits raw_result for init subagent calls while rendering structured lists', async () => {
    const initEntry = makeEntry(0, {
      kind: 'subagent',
      status: 'success',
      subagent: {
        op: 'init',
        state: 'succeeded',
        raw_result: 'SECRET_RAW_TOKEN_PAYLOAD',
        list_parsed: false,
        wait_parsed: false,
        wait_timeout: false,
        status_parsed: false,
        init_subagents: [{ name: 'coder', description: 'Writes code' }],
        available_workflows: [{ id: 'subagent-coding', description: 'Coding workflow' }],
      },
    });

    render(<TranscriptView sessionId="sf-init" entries={[initEntry]} subagentRoles={{}} />);

    await waitFor(() => expect(document.querySelector('.sf-entry-toggle')).toBeVisible());
    const header = document.querySelector('.sf-entry-toggle');
    if (!header) {
      throw new Error('expected collapse header');
    }
    fireEvent.click(header);

    expect(screen.getByText('coder')).toBeInTheDocument();
    expect(screen.getByText('subagent-coding')).toBeInTheDocument();
    expect(screen.queryByText('SECRET_RAW_TOKEN_PAYLOAD')).not.toBeInTheDocument();
  });

  // Verifies Finding #7: auto-follow re-scrolls to scrollHeight on in-place subagent_wait updates and earlier entry detail growth.
  it('re-scrolls to bottom on in-place subagent_wait result growth and earlier entry updates while auto-follow is active', () => {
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

    // Assert scrollTop tracked the grown scrollHeight.
    expect(scroller.scrollTop).toBe(1150);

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
    expect(scroller.scrollTop).toBe(1400);
  });

  it('CopyButton resets its timer on repeat clicks and offers manual copy on clipboard rejection', async () => {
    const originalClipboard = navigator.clipboard;
    try {
      // Arrange clipboard mock that resolves first and then rejects.
      const writeText = vi
        .fn<(text: string) => Promise<void>>()
        .mockResolvedValueOnce(undefined)
        .mockResolvedValueOnce(undefined)
        .mockRejectedValueOnce(new Error('permission denied'));
      Object.defineProperty(navigator, 'clipboard', {
        configurable: true,
        value: { writeText },
      });

      const entry = makeEntry(1, {
        kind: 'prompt',
        text: 'Payload text',
        created_at: new Date(2026, 11, 21, 1, 21, 38).toISOString(),
      });
      const { unmount } = render(
        <TranscriptView sessionId="sf-copy" entries={[entry]} subagentRoles={{}} />,
      );

      // Copy directly from a collapsed message without changing its reading state.
      fireEvent.click(await screen.findByRole('button', { name: /^Prompt/ }));
      const copyButton = screen.getByRole('button', { name: 'Copy message' });
      const timeBox = copyButton.closest('.sf-entry-time');
      expect(timeBox).not.toBeNull();
      const timeEl = timeBox?.querySelector('time');
      expect(timeEl).not.toBeNull();
      expect(
        copyButton.compareDocumentPosition(timeEl as Node) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
      expect(copyButton).toBeVisible();
      expect(timeEl).toBeVisible();
      expect(timeEl).toHaveTextContent(/^01:21$/);
      expect(timeEl).toHaveAttribute('title', 'Dec 21, 01:21:38');
      expect(copyButton).toHaveAttribute('title', 'Copy message · Dec 21, 01:21:38');

      // Act click Copy, advance 1000ms, then click again so the reset timer must extend.
      vi.useFakeTimers();
      await act(async () => {
        fireEvent.click(copyButton);
        await Promise.resolve();
      });
      expect(screen.getByRole('button', { name: 'Copied' })).toBeTruthy();

      act(() => {
        vi.advanceTimersByTime(1000);
      });
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Copied' }));
        await Promise.resolve();
      });

      // Assert still Copied after another 1000ms (2000ms since first click, 1000ms since second).
      act(() => {
        vi.advanceTimersByTime(1000);
      });
      expect(screen.getByRole('button', { name: 'Copied' })).toBeTruthy();

      // Assert resets to Copy once 1500ms elapse after the second click.
      act(() => {
        vi.advanceTimersByTime(500);
      });
      expect(screen.getByRole('button', { name: 'Copy message' })).toBeTruthy();

      // Act trigger a rejected clipboard write.
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Copy message' }));
        await Promise.resolve();
      });
      // Assert the original text is available for manual copying without a false success.
      expect(writeText).toHaveBeenCalledTimes(3);
      expect(writeText).toHaveBeenCalledWith('Payload text');
      expect(screen.getByRole('button', { name: /^Prompt/ })).toHaveAttribute(
        'aria-expanded',
        'false',
      );
      expect(screen.getByRole('textbox', { name: 'Text to copy' })).toHaveValue('Payload text');
      expect(screen.queryByRole('button', { name: 'Copied' })).toBeNull();

      unmount();
    } finally {
      Object.defineProperty(navigator, 'clipboard', {
        configurable: true,
        value: originalClipboard,
      });
      vi.useRealTimers();
    }
  });

  // Thinking stays inline in triggers, while expansion preserves the original line breaks.
  it('formats thinking without nesting links in disclosure controls', async () => {
    // Arrange mixed Markdown and literal filename characters.
    const text = '**First**\r\n*next* `a_b` [docs](https://example.org)';
    const entry = makeEntry(1, { kind: 'thinking', text });
    // Act render the collapsed thought.
    const { container } = render(
      <TranscriptView entries={[entry]} sessionId="s" subagentRoles={{}} />,
    );
    // Assert the trigger contains only inline formatting.
    await waitFor(() => expect(container.querySelector('.sf-entry-preview')).toBeVisible());
    const preview = container.querySelector('.sf-entry-preview');
    if (!preview) throw new Error('Missing preview');
    expect(preview.textContent).toBe('First next a_b docs');
    expect(preview.querySelector('strong')).toHaveTextContent('First');
    expect(preview.querySelector('em')).toHaveTextContent('next');
    expect(preview.querySelector('code')).toHaveTextContent('a_b');
    expect(preview.querySelector('a, p, img')).toBeNull();
    // Act expand the thought.
    fireEvent.click(preview);
    // Assert line boundaries survive in the body.
    const body = container.querySelector('pre');
    if (!body) throw new Error('Missing body');
    expect(body.textContent).toContain('First\nnext');
    expect(body.querySelector('strong')).toHaveTextContent('First');
    // Act copy the expanded thought.
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    try {
      await act(async () => {
        fireEvent.click(screen.getByRole('button', { name: 'Copy' }));
      });
      // Assert display formatting has not changed the original Markdown or line endings.
      expect(writeText).toHaveBeenCalledWith(text);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  // Verifies empty lifecycle entries render as non-expandable static rows, internal event_kind pills are hidden except for unknown_event, and Jump to top works.
  it('renders empty lifecycle rows statically, hides redundant event_kind pills, and supports Jump to top', async () => {
    // Arrange a mix of empty lifecycle rows, an expandable thinking row with raw event_kind, and an unknown_event row.
    const startedEntry = makeEntry(0, {
      kind: 'session_started',
      event_kind: 'session_started',
      text: undefined,
    });
    const thinkingEntry = makeEntry(1, {
      kind: 'thinking',
      event_kind: 'output',
      text: 'Checking internal layout carefully.',
    });
    const suspendedEntry = makeEntry(2, {
      kind: 'session_suspended',
      event_kind: 'session_suspended',
      text: 'Session suspended',
    });
    const unknownEntry = makeEntry(3, {
      kind: 'unknown_event',
      event_kind: 'future_event_v9',
      text: 'opaque payload',
    });

    render(
      <TranscriptView
        sessionId="sf-ux"
        entries={[
          startedEntry,
          thinkingEntry,
          suspendedEntry,
          unknownEntry,
          makeEntry(4, { kind: 'thinking', event_kind: 'output', text: undefined }),
          makeEntry(5, { kind: 'thinking', event_kind: 'output', text: '  ', detail: '\n' }),
        ]}
        subagentRoles={{}}
      />,
    );

    // Assert empty lifecycle entries have readable previews, carry the static class, and have no expand arrow.
    await waitFor(() => expect(screen.getByText('· Session started')).toBeVisible());
    expect(screen.queryByText('Session suspended')).toBeNull();
    expect(document.querySelector('[data-entry="4"], [data-entry="5"]')).toBeNull();
    const staticPanels = document.querySelectorAll('.sf-entry-static');
    expect(staticPanels).toHaveLength(2);
    for (const panel of staticPanels) {
      expect(within(panel as HTMLElement).queryByRole('button', { expanded: false })).toBeNull();
      if (panel.textContent?.includes('Session started'))
        expect(panel.querySelector('.sf-chevron')).toBeNull();
    }

    // Act open the expandable diagnostic row.
    fireEvent.click(screen.getByTitle('opaque payload'));

    // Assert thinking row is expandable with an inline chevron and without a redundant internal "output" pill.
    const thinkingPreview = screen.getByText('Checking internal layout carefully.', {
      selector: '.sf-entry-preview',
    });
    expect(thinkingPreview.closest('.sf-entry-static')).toBeNull();
    expect(
      thinkingPreview.closest('.sf-entry-header-left')?.querySelector('.sf-chevron'),
    ).not.toBeNull();
    const diagnostic = screen.getByTitle('opaque payload').closest('details');
    if (!diagnostic) throw new Error('Missing diagnostic');
    expect(within(diagnostic).getByRole('button', { name: 'Copy' })).toHaveTextContent(/^$/);
    expect(screen.queryByText('output')).not.toBeInTheDocument();
    expect(screen.queryByText('future_event_v9')).not.toBeInTheDocument();
    expect(screen.queryByText('(no additional details)')).not.toBeInTheDocument();

    // Assert Top appears when scrolled away from top and scrolls back to top while pausing auto-follow.
    const scroller = screen.getByTestId('transcript-scroll-container');
    mockScrollMetrics(scroller, { scrollHeight: 1200, clientHeight: 400, scrollTop: 500 });
    fireEvent.scroll(scroller);

    const jumpTopButton = screen.getByRole('button', { name: /top/i });
    fireEvent.click(jumpTopButton);
    expect(scroller.scrollTop).toBe(0);
    expect(screen.getByRole('button', { name: /latest/i })).toBeInTheDocument();
  });

  // A gentle upward wheel tick within 20px of bottom cancels live follow immediately.
  it('cancels auto-follow on a gentle upward wheel tick within the bottom threshold', () => {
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

    // Assert the viewport stays at 590 instead of snapping back to 1200.
    expect(scroller.scrollTop).toBe(590);
  });

  // Shrinking scrollHeight that clamps scrollTop to newMax while paused must not re-enable follow.
  it('does not re-enable auto-follow when scrollHeight shrinks to clamp scrollTop, and resumes when scrolling down', () => {
    // Arrange a transcript scrolled away from bottom so auto-follow is paused.
    const first = makeEntry(0, { kind: 'prompt', text: 'First' });
    const second = makeEntry(1, { kind: 'answer', text: 'Answer' });
    const { rerender } = render(
      <TranscriptView sessionId="sf-shrink" entries={[first, second]} subagentRoles={{}} />,
    );
    const scroller = screen.getByTestId('transcript-scroll-container');
    mockScrollMetrics(scroller, { scrollHeight: 2000, clientHeight: 400, scrollTop: 1600 });
    fireEvent.scroll(scroller);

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

    // Assert follow remained paused and scrollTop did not snap to 1500.
    expect(scroller.scrollTop).toBe(700);

    // Act by genuinely scrolling downward to the bottom and then appending another entry.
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
    expect(scroller.scrollTop).toBe(1700);
  });

  // Scrolling upward away from bottom still pauses follow even when scrollHeight shrinks simultaneously.
  it('pauses auto-follow when scrolling upward away from bottom while scrollHeight shrinks', () => {
    // Arrange a transcript following at the bottom.
    const first = makeEntry(0, { kind: 'prompt', text: 'First' });
    const second = makeEntry(1, { kind: 'answer', text: 'Answer' });
    const { rerender } = render(
      <TranscriptView sessionId="sf-dual" entries={[first, second]} subagentRoles={{}} />,
    );
    const scroller = screen.getByTestId('transcript-scroll-container');
    mockScrollMetrics(scroller, { scrollHeight: 2000, clientHeight: 400, scrollTop: 1600 });
    fireEvent.scroll(scroller);

    // Act by shrinking scrollHeight while scrolling upward further than the shrink (awayFromBottom === true).
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1800 });
    scroller.scrollTop = 1200;
    fireEvent.scroll(scroller);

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
      expect(scroller.scrollTop).toBe(wheel ? 1300 : 635);
    } finally {
      rectSpy.mockRestore();
    }
  });

  // Settled group duration and end time reflect the latest completion across overlapping members.
  it('uses the latest completion across out-of-order overlapping calls in a step group', async () => {
    // Arrange an active long command followed by a shorter read that finishes first.
    const longStart = new Date(2026, 11, 21, 12, 0, 0).toISOString();
    const shortStart = new Date(2026, 11, 21, 12, 0, 1).toISOString();
    const shortEnd = new Date(2026, 11, 21, 12, 0, 2).toISOString();
    const longEnd = new Date(2026, 11, 21, 12, 1, 0).toISOString();
    const longCmd = makeEntry(1, {
      kind: 'tool',
      tool_name: 'execute',
      tool_state: 'pending',
      turn_number: 1,
      created_at: longStart,
    });
    const quickRead = makeEntry(2, {
      kind: 'tool',
      tool_name: 'read',
      tool_state: 'succeeded',
      turn_number: 1,
      created_at: shortStart,
      completed_at: shortEnd,
    });
    const { rerender } = render(
      <TranscriptView
        sessionId="sf-overlap"
        sessionActive
        activeTurn={1}
        entries={[longCmd, quickRead]}
        subagentRoles={{}}
      />,
    );

    // Act by settling the earlier-started long command one minute later.
    rerender(
      <TranscriptView
        sessionId="sf-overlap"
        sessionActive
        activeTurn={1}
        entries={[{ ...longCmd, tool_state: 'succeeded', completed_at: longEnd }, quickRead]}
        subagentRoles={{}}
      />,
    );

    // Assert the collapsed group reflects the full 1m span and 12:01 completion time, not 2s / 12:00.
    const group = await screen.findByRole('button', { name: /execute \(1\), read \(1\)/ });
    expect(group.querySelector('.sf-op-duration')).toHaveTextContent('1m');
    expect(group.querySelector('time')).toHaveAttribute('datetime', longEnd);
    expect(group.querySelector('time')).toHaveTextContent('12:01');
  });

  // A small upward scrollbar drag pauses follow so subsequent appends preserve reading position.
  it('pauses auto-follow on a small upward scrollbar drag', () => {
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
    expect(scroller.scrollTop).toBeGreaterThanOrEqual(1000);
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
    expect(scroller.scrollTop).toBeGreaterThanOrEqual(1200);

    // Act by scrolling up, clicking Jump to latest, and immediately interrupting with an upward wheel tick.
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

  // Prompt and Answer rows use quiet borderless kind labels while keeping collapsible headers and settlement tags.
  it('renders quiet borderless Prompt and Answer labels that stay collapsible while keeping settlement warning tags', async () => {
    // Arrange a prompt and a settled answer entry with a warning settlement badge.
    const promptEntry = makeEntry(0, {
      kind: 'prompt',
      text: 'Inspect CSP policy for HTML preview.',
    });
    const answerEntry = makeEntry(1, {
      kind: 'answer',
      status: 'assistant',
      text: 'Configured inside files.go response headers.',
      settlement: 'interrupted',
    });

    // Act render the transcript with both conversation entries expanded by default.
    render(
      <TranscriptView
        sessionId="sf-quiet-labels"
        entries={[promptEntry, answerEntry]}
        subagentRoles={{}}
      />,
    );

    // Assert Prompt and Answer use quiet borderless text labels while the settlement stays a warning tag pill.
    const promptLabel = await screen.findByText('Prompt', { selector: '.sf-entry-tag' });
    const answerLabel = await screen.findByText('Answer', { selector: '.sf-entry-tag' });
    const settlementTag = screen.getByText('interrupted', { selector: '.sf-entry-tag' });
    expect(promptLabel).not.toHaveClass('ant-tag');
    expect(answerLabel).not.toHaveClass('ant-tag');
    expect(settlementTag).toHaveClass('ant-tag');

    // Act collapse both Prompt and Answer headers via their disclosure toggles.
    const promptToggle = await screen.findByRole('button', { name: /^Prompt/ });
    const answerToggle = await screen.findByRole('button', { name: /^Answer/ });
    expect(promptToggle).toHaveAttribute('aria-expanded', 'true');
    expect(answerToggle).toHaveAttribute('aria-expanded', 'true');
    fireEvent.click(promptToggle);
    fireEvent.click(answerToggle);

    // Assert both headers collapse cleanly and expose their single-line preview text.
    expect(promptToggle).toHaveAttribute('aria-expanded', 'false');
    expect(answerToggle).toHaveAttribute('aria-expanded', 'false');
    expect(within(promptToggle).getByText('Inspect CSP policy for HTML preview.')).toBeVisible();
    expect(
      within(answerToggle).getByText(/Configured inside files\.go response headers\./),
    ).toBeVisible();
  });

  // Turn and session failures use failure-card wrappers while failed calls and failed answers do not.
  it('applies failure cards only to turn and session failures while keeping error details expandable', async () => {
    // Arrange turn_failed, lifecycle_failure, a history-only failed row, a failed tool, and a failed answer.
    const entries: TranscriptEntry[] = [
      makeEntry(1, {
        kind: 'turn_failed',
        status: 'failure',
        text: 'Turn execution aborted',
      }),
      makeEntry(2, {
        kind: 'lifecycle_failure',
        status: 'failure',
        text: 'Backend process crashed',
      }),
      makeEntry(4, {
        kind: 'tool',
        status: 'failure',
        tool_name: 'execute',
        tool_state: 'failed',
        result: 'exit status 1',
      }),
      makeEntry(5, {
        kind: 'answer',
        status: 'failure',
        text: 'Partial failed answer',
      }),
    ];
    const history: NonNullable<React.ComponentProps<typeof TranscriptView>['history']> = [
      {
        cursor: 3,
        seq: 3,
        prompt_number: 2,
        created_at: '2026-12-17T08:02:00Z',
        kind: 'turn_finished',
        outcome: 'failed',
        slot: 0,
      },
    ];

    // Act render the mixed failure rows in the transcript.
    render(
      <TranscriptView
        sessionId="sf-failure-cards"
        entries={entries}
        history={history}
        subagentRoles={{}}
      />,
    );

    // Assert only turn/session failures get failure-card framing while tool and answer failures stay outside cards.
    const turnFailed = await screen.findByTitle('Turn execution aborted');
    const lifecycleFailed = await screen.findByTitle('Backend process crashed');
    const historyFailed = await screen.findByTitle('failed');
    const toolFailed = await screen.findByText('execute');
    const answerFailed = await screen.findByText('Partial failed answer');

    expect(turnFailed.closest('.sf-entry-panel')).toHaveClass('sf-entry-failure-card');
    expect(lifecycleFailed.closest('.sf-entry-panel')).toHaveClass('sf-entry-failure-card');
    expect(historyFailed.closest('.sf-entry-panel')).toHaveClass('sf-entry-failure-card');
    expect(toolFailed.closest('.sf-entry-panel')).not.toHaveClass('sf-entry-failure-card');
    expect(answerFailed.closest('.sf-entry-panel')).not.toHaveClass('sf-entry-failure-card');

    // Act expand the lifecycle failure diagnostic row and assert its full error message is readable.
    const lifecycleDetails = lifecycleFailed.closest('details');
    if (!lifecycleDetails) throw new Error('Missing lifecycle failure disclosure');
    fireEvent.click(lifecycleDetails.querySelector('summary') as HTMLElement);
    expect(lifecycleDetails).toHaveAttribute('open');
    await waitFor(() =>
      expect(
        within(lifecycleDetails).getByText('Backend process crashed', { selector: 'pre' }),
      ).toBeVisible(),
    );
  });
});
