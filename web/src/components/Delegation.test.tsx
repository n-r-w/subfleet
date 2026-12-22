import { fireEvent, render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { Action, WebSessionSummary } from '../api/types';
import { PRIOR_DAY_ISO } from '../test/shell';
import { Delegation } from './Delegation';

// Completed waits distinguish cancellation, timeout, and diagnostic icon failure.
it.each([
  [{ canceled: true, timed_out: true }, 'Canceled', 'canceled', 'succeeded', false],
  [{ timed_out: true }, 'Timed out', 'Waiting', 'succeeded', false],
  [
    { canceled: true, timed_out: true, diagnostic: 'Unknown session' },
    undefined,
    undefined,
    'failed',
    true,
  ],
] as const)(
  'renders the wait outcome as %s (%s)',
  (outcome, label, state, callState, diagnostic) => {
    // Arrange a wait for two unfinished subagents.
    const action: Action = {
      id: 'wait',
      owner: 'task',
      tool: 'subagent_wait',
      invoked: 1,
      returned: 2,
      invoked_at: PRIOR_DAY_ISO,
      returned_at: new Date(Date.parse(PRIOR_DAY_ISO) + 10000).toISOString(),
      timeout_seconds: 5400,
      targets: [{ local_id: 'a' }, { local_id: 'b' }],
      ...outcome,
    };
    const { container } = render(<Delegation action={action} onSelect={vi.fn()} />);

    // Act by expanding the wait.
    const icon = container.querySelector('svg[data-entity="wait"]');
    expect(icon).toHaveAttribute('data-call-state', callState);
    fireEvent.click(icon?.closest('summary') as HTMLElement);

    // Assert the icon state, trailing note, results, and optional diagnostic.
    if (label) {
      const result = screen.getByText(label);
      expect(result).toHaveAttribute('data-state', state);
    } else {
      expect(screen.queryByText('Error')).toBeNull();
    }
    expect(
      screen.getByText(
        outcome.timed_out && label === 'Timed out'
          ? 'Timeout 1h:30m'
          : 'Timeout 1h:30m · 0 of 2 results',
      ),
    ).toBeVisible();
    expect(screen.queryAllByText('Technical details')).toHaveLength(diagnostic ? 1 : 0);
    expect(screen.getByText('10s')).toBeVisible();
  },
);

// The Workbench summarizes mixed results without exposing response bodies or redundant Waited text.
it('keeps expanded wait rows compact when a target returned a response', () => {
  // Arrange a mixed result and its inactive sibling.
  const action: Action = {
    id: 'wait',
    owner: 'task',
    tool: 'subagent_wait',
    invoked: 1,
    returned: 2,
    invoked_at: PRIOR_DAY_ISO,
    timeout_seconds: 300,
    targets: [
      { local_id: 'a', inactive: true },
      { local_id: 'b', outcome: 'completed', response: 'Monitor-only report' },
    ],
  };
  const { container } = render(<Delegation action={action} onSelect={vi.fn()} />);

  // Act by expanding its disclosure.
  const heading = screen.getByText('Subagent ×2');
  expect(container.querySelector('svg[data-entity="wait"]')).toHaveAttribute(
    'data-call-state',
    'succeeded',
  );
  expect(heading.closest('summary')).not.toHaveTextContent(/Waited|Waiting/);
  fireEvent.click(heading);

  // Assert the compact expanded body groups results and inactive targets without response text.
  expect(screen.getByText('Timeout 5m · 1 result · 1 inactive')).toBeVisible();
  expect(screen.getByText('Inactive')).toBeVisible();
  expect(container.querySelector('.sf-wait-chip[data-state="inactive"]')).toHaveTextContent(
    'Subagent #1',
  );
  expect(screen.queryByText('Monitor-only report')).toBeNull();
  expect(screen.queryByText(/\b(Any|All)\b/)).toBeNull();
  expect(screen.queryByRole('button', { name: 'Copy' })).toBeNull();
});

// An active subagent keeps its in-progress badge after launch returns, without showing RPC duration.
it('tracks live subagent status on one delegation row without Started or Failed pills', () => {
  // Arrange a launched subagent session currently running.
  const action: Action = {
    id: 'start-1',
    owner: 'task',
    tool: 'subagent_start',
    target_id: 'sf-1',
    invoked: 1,
    returned: 2,
    invoked_at: PRIOR_DAY_ISO,
    returned_at: new Date(Date.parse(PRIOR_DAY_ISO) + 1000).toISOString(),
    timeout_seconds: 0,
    targets: [],
  };
  const runningSession = {
    id: 'sf-1',
    local_id: 'sf-1',
    orchestrator_id: 'task',
    agent: 'analyst',
    status: 'running',
    description: 'Check icons',
    created_at: PRIOR_DAY_ISO,
  } as WebSessionSummary;
  const { container, rerender } = render(
    <Delegation
      action={action}
      sessions={[runningSession]}
      onSelect={vi.fn()}
      activeTurn
      now={Date.parse(PRIOR_DAY_ISO) + 10000}
    />,
  );

  // Assert the pending icon represents the turn, not an unfinished RPC.
  expect(container.querySelector('svg[data-entity="subagent"]')).toHaveAttribute(
    'data-call-state',
    'pending',
  );
  expect(screen.queryByText(/Started|Pending/)).toBeNull();
  expect(screen.queryByText(/^(1|10)s$/)).toBeNull();

  // Act settle the turn as failed.
  rerender(
    <Delegation
      action={action}
      sessions={[{ ...runningSession, status: 'error' }]}
      onSelect={vi.fn()}
      result={{ outcome: 'failed' }}
      activeTurn={false}
    />,
  );
  // Assert failed subagent shows failed icon badge and no Failed text.
  expect(container.querySelector('svg[data-entity="subagent"]')).toHaveAttribute(
    'data-call-state',
    'failed',
  );
  expect(screen.queryByText('Failed')).toBeNull();

  // Act settle the turn as stopped by user.
  rerender(
    <Delegation
      action={action}
      sessions={[{ ...runningSession, status: 'idle' }]}
      onSelect={vi.fn()}
      result={{ outcome: 'stopped', stopped_by: 'user' }}
      activeTurn={false}
    />,
  );
  // Assert stopped subagent keeps a clean icon and shows Stopped right note.
  expect(container.querySelector('svg[data-entity="subagent"]')).toHaveAttribute(
    'data-call-state',
    'succeeded',
  );
  expect(screen.getByText('Stopped')).toHaveAttribute('data-state', 'stopped');
});
