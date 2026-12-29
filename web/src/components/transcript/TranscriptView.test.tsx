import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { Action, TranscriptEntry, WebSessionSummary } from '../../api/types';
import styles from '../../styles.css?inline';
import { renderStream as render } from '../../test/virtual';
import {
  COPY_CALL_REFERENCE,
  COPY_REFERENCE,
  COPY_RESULT_REFERENCE,
} from '../memory/referenceLabels';
import * as streamScroll from '../stream/useStreamScroll';
import { type TranscriptPosition, TranscriptView } from './TranscriptView';
import { makeEntry, mockScrollMetrics } from './transcriptTestUtils';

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
    if (note) {
      const noteEl = within(summary).getByText(note);
      expect(noteEl).toBeVisible();
      if (timedOut) expect(noteEl).toHaveAttribute('data-state', 'timed_out');
    } else expect(within(summary).queryByText(/result|Pending|Error/)).toBeNull();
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
  const transcriptRender = vi.spyOn(streamScroll, 'useStreamScroll');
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
    act(() => vi.advanceTimersByTime(20));
    const renders = transcriptRender.mock.calls.length;
    act(() => vi.advanceTimersByTime(2000));
    // Assert just the timing leaf ticks and both timestamps expose hover precision.
    expect(transcriptRender).toHaveBeenCalledTimes(renders);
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
    transcriptRender.mockRestore();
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

describe('TranscriptView folding and auto-follow', () => {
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

  // A parsed workflow result is available as a separate action even without a raw result string.
  it.each(['read', 'effect'])(
    'reserves both actions for a workflow %s during a running turn',
    async (mode) => {
      // Arrange a structured result and an unsettled turn.
      vi.stubGlobal(
        'fetch',
        vi.fn(async () => Response.json([])),
      );
      try {
        const entry = makeEntry(
          12,
          mode === 'effect'
            ? {
                kind: 'workflow',
                workflow: {
                  kind: 'exit',
                  workflow_id: 'coding',
                  run_id: 'r1',
                  revision: 2,
                  created_at: '2026-01-01T00:00:00Z',
                  reason: 'Finished',
                },
              }
            : {
                kind: 'workflow',
                workflow_call: {
                  op: 'workflow_inspect',
                  state: 'succeeded',
                  workflow_id: 'coding',
                  stage_id: 'test',
                  stage_summary: 'Check results.',
                  run_status: 'replaced',
                },
              },
        );
        render(
          <TranscriptView
            sessionId="sf-2"
            memoryRef="mref_child"
            entries={[entry]}
            subagentRoles={{}}
            sessionActive
            activeTurn={1}
          />,
        );
        // Act on the completed call before the turn ends.
        fireEvent.contextMenu(await screen.findByText(/coding/));
        // Assert both actions are disabled, regardless of how the result is rendered.
        const menu = await screen.findByRole('menu');
        for (const name of [COPY_CALL_REFERENCE, COPY_RESULT_REFERENCE])
          expect(within(menu).getByRole('menuitem', { name })).toHaveAttribute(
            'aria-disabled',
            'true',
          );
      } finally {
        vi.unstubAllGlobals();
      }
    },
  );

  // A delegated message uses both its activity cursor and its slot.
  it('copies the reference of a specific subagent entry', async () => {
    // Arrange a session prompt in a shared activity position.
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    const fetchRefs = vi
      .fn()
      .mockResolvedValue(Response.json([{ block_kind: 'user', memory_ref: 'mref_prompt' }]));
    vi.stubGlobal('fetch', fetchRefs);
    try {
      const entry = makeEntry(42, { kind: 'prompt', text: 'Context prompt', slot: 1 });
      render(
        <TranscriptView
          sessionId="sf-2"
          memoryRef="mref_child"
          entries={[entry]}
          subagentRoles={{}}
        />,
      );
      // Act on the prompt menu.
      fireEvent.contextMenu(await screen.findByText('Context prompt'));
      const action = await screen.findByRole('menuitem', { name: COPY_REFERENCE });
      await waitFor(() => expect(action).not.toHaveAttribute('aria-disabled', 'true'));
      fireEvent.click(action);
      // Assert the copied token came from that slot.
      const params = new URL(String(fetchRefs.mock.calls[0]?.[0]), location.origin).searchParams;
      expect(params.get('memory_ref')).toBe('mref_child');
      expect(params.get('anchor_cursor')).toBe('42');
      expect(params.get('anchor_slot')).toBe('1');
      await waitFor(() => expect(writeText).toHaveBeenCalledWith('mref_prompt'));
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('opens the shared context menu on collapsed transcript messages to show timing and copy with manual fallback', async () => {
    const originalClipboard = navigator.clipboard;
    try {
      // Arrange clipboard mock that resolves first and then rejects.
      const writeText = vi
        .fn<(text: string) => Promise<void>>()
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

      // Act collapse the message and right-click its header to open the context menu without expanding it.
      const toggle = await screen.findByRole('button', { name: /^Prompt/ });
      fireEvent.click(toggle);
      expect(toggle).toHaveAttribute('aria-expanded', 'false');
      expect(screen.queryByRole('button', { name: 'Copy message' })).toBeNull();

      expect(fireEvent.contextMenu(toggle, { button: 2, clientX: 90, clientY: 60 })).toBe(false);
      const menu = await screen.findByRole('menu');
      expect(within(menu).getByText('Dec 21, 01:21:38')).toBeInTheDocument();
      fireEvent.click(within(menu).getByRole('menuitem', { name: /Copy message/ }));
      await waitFor(() => expect(writeText).toHaveBeenCalledWith('Payload text'));
      expect(toggle).toHaveAttribute('aria-expanded', 'false');

      // Act trigger a rejected clipboard write via context menu and assert manual copy fallback opens.
      fireEvent.contextMenu(toggle, { button: 2, clientX: 90, clientY: 60 });
      fireEvent.click(await screen.findByRole('menuitem', { name: /Copy message/ }));
      expect(await screen.findByRole('textbox', { name: 'Text to copy' })).toHaveValue(
        'Payload text',
      );
      expect(toggle).toHaveAttribute('aria-expanded', 'false');

      unmount();
    } finally {
      Object.defineProperty(navigator, 'clipboard', {
        configurable: true,
        value: originalClipboard,
      });
    }
  });

  // Thinking stays inline in triggers, while expansion preserves the original line breaks.
  it('shows literal thinking text with file links only in the expanded body', async () => {
    // Arrange literal Markdown characters and a synthetic file grant supplied to the renderer.
    const text = '**First**\n*next* `a_b` [docs](https://example.org) src/main.go';
    const entry = makeEntry(1, {
      kind: 'thinking',
      text,
      file_links: [{ raw_target: 'src/main.go', token: 'source' }],
    });
    // Act render the collapsed thought.
    const { container } = render(
      <TranscriptView entries={[entry]} sessionId="s" subagentRoles={{}} />,
    );
    // Assert the trigger shows the supplied text on one line.
    await waitFor(() => expect(container.querySelector('.sf-entry-preview')).toBeVisible());
    const preview = container.querySelector('.sf-entry-preview');
    if (!preview) throw new Error('Missing preview');
    expect(preview.textContent).toBe(text.replace('\n', ' '));
    expect(preview.querySelector('a, p, img')).toBeNull();
    // Act expand the thought.
    fireEvent.click(preview);
    // Assert line boundaries survive in the body.
    const body = container.querySelector('pre');
    if (!body) throw new Error('Missing body');
    expect(body.textContent).toBe(text);
    expect(screen.getByRole('link', { name: 'src/main.go' })).toHaveAttribute(
      'href',
      '/files/source',
    );
    // Act copy the expanded thought via its row context menu.
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    try {
      fireEvent.contextMenu(body, { button: 2, clientX: 90, clientY: 80 });
      fireEvent.click(await screen.findByRole('menuitem', { name: /Copy/ }));
      // Assert copying preserves the original plain text and line endings.
      await waitFor(() => expect(writeText).toHaveBeenCalledWith(text));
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
    expect(await within(diagnostic).findByRole('button', { name: 'Copy' })).toHaveTextContent(/^$/);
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

  // Subagent transcript reuses the shared touch tap-to-open context menu for static rows.
  it('opens the shared context menu on tap for static transcript rows on touch devices', async () => {
    // Arrange a touch matchMedia stub and a static session-started row alongside an expandable prompt.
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
    try {
      const createdAt = new Date(2026, 11, 21, 1, 20, 0).toISOString();
      render(
        <TranscriptView
          sessionId="sf-touch"
          entries={[
            makeEntry(0, {
              kind: 'session_started',
              status: 'info',
              text: '',
              created_at: createdAt,
            }),
            makeEntry(1, {
              kind: 'prompt',
              status: 'info',
              text: 'Review the diff',
              created_at: new Date(2026, 11, 21, 1, 21, 0).toISOString(),
            }),
          ]}
          subagentRoles={{}}
        />,
      );

      const diagnostic = await screen.findByText('Diagnostic', { selector: 'span' });

      // Act tap the static row on touch.
      fireEvent.click(diagnostic, { clientX: 80, clientY: 90 });
      // Assert the shared context menu displays the full timestamp.
      const touchMenu = await screen.findByRole('menu');
      expect(within(touchMenu).getByText('Dec 21, 01:20:00')).toBeInTheDocument();

      // Act switch to desktop pointer and left-click; assert no new menu opens after Escape.
      fireEvent.keyDown(document, { key: 'Escape' });
      touch = false;
      fireEvent.click(diagnostic, { clientX: 80, clientY: 90 });
      await waitFor(() => expect(screen.queryByText('Dec 21, 01:20:00')).toBeNull());
    } finally {
      window.matchMedia = originalMatchMedia;
    }
  });
});
