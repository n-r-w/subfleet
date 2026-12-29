import { fireEvent, render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { Action, WebSessionSummary } from '../../api/types';
import { PRIOR_DAY_ISO } from '../../test/fixtures';
import { ChildSettlement, Delegation } from './Delegation';

// Completed waits distinguish cancellation, timeout, and diagnostic icon failure.
it.each([
  [{ canceled: true, timed_out: true }, 'Canceled', 'canceled', 'succeeded', false],
  [{ timed_out: true }, 'Timed out', 'timed_out', 'succeeded', false],
  [
    { canceled: true, timed_out: true, diagnostic: 'Unknown session' },
    undefined,
    undefined,
    'failed',
    true,
  ],
] as const)(
  'renders the wait outcome as %s (%s)',
  async (outcome, label, state, callState, diagnostic) => {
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
    if (label) expect(screen.getByText(label)).toHaveAttribute('data-state', state);
    expect(await screen.findByText('1h:30m')).toBeVisible();
    expect(screen.queryAllByText('Unknown session')).toHaveLength(diagnostic ? 1 : 0);
    expect(screen.getByText('10s')).toBeVisible();
  },
);

// A verified wait exposes its returned response on both streams.
it('exposes an expandable wait response without repeating the launch description', async () => {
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
  const heading = screen.getByText('Wait · Subagent ×2');
  expect(container.querySelector('svg[data-entity="wait"]')).toHaveAttribute(
    'data-call-state',
    'succeeded',
  );
  expect(heading.closest('summary')).not.toHaveTextContent(/Waited|Waiting/);
  expect(screen.queryByText('Monitor-only report')).not.toBeInTheDocument();
  fireEvent.click(heading);

  // Assert the body groups results and inactive targets and preserves the response.
  expect(await screen.findByText('Inactive sessions')).toBeVisible();
  expect(screen.getByText('Monitor-only report')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Copy' })).toBeVisible();
});

// A returned invocation is complete even if its child is still running.
it.each([
  ['subagent_start', 'Start'],
  ['subagent_send', 'Send'],
  ['subagent_stop', 'Stop'],
] as const)('uses the %s verb and ties pending to invocation return', (tool, verb) => {
  // Arrange a pending invocation and a known target.
  const action: Action = {
    id: 'action',
    owner: 'task',
    tool,
    target_id: 'sf-1',
    invoked: 1,
    invoked_at: PRIOR_DAY_ISO,
    timeout_seconds: 0,
    targets: [],
  };
  const sessions = [
    { id: 'sf-1', agent: 'coder', status: 'running', description: 'Track A' } as WebSessionSummary,
  ];
  const onSelect = vi.fn();
  const { rerender } = render(
    <Delegation action={action} sessions={sessions} onSelect={onSelect} />,
  );
  // Act by opening the target and observing the returned invocation.
  fireEvent.click(screen.getByRole('button', { name: 'coder · Track A' }));
  expect(screen.getByRole('img', { name: 'Agent: running' })).toBeVisible();
  rerender(
    <Delegation action={{ ...action, returned: 2 }} sessions={sessions} onSelect={onSelect} />,
  );
  // Assert the returned action has its own lifecycle.
  expect(onSelect).toHaveBeenCalledWith('sf-1');
  expect(screen.getByText(`${verb} ·`)).toBeVisible();
  expect(screen.getByRole('img', { name: 'Agent: succeeded' })).toBeVisible();
});

// A separately recorded settlement preserves navigation, details, and the recorded outcome.
it.each(['failed', 'stopped'] as const)(
  'renders a %s child settlement with independent controls',
  (outcome) => {
    // Arrange a child settlement with original response and error.
    const onSelect = vi.fn();
    render(
      <ChildSettlement
        settlement={{
          session_id: 'child',
          agent: 'coder',
          description: 'Track B',
          prompt_number: 1,
          outcome,
          stopped_by: outcome === 'stopped' ? 'parent' : undefined,
          response: 'partial response',
          error: 'original error',
        }}
        timestamp={PRIOR_DAY_ISO}
        onSelect={onSelect}
      />,
    );
    // Act on each independent control.
    fireEvent.click(screen.getByRole('button', { name: 'coder · Track B' }));
    fireEvent.click(screen.getByRole('button', { name: 'Finished details' }));
    // Assert navigation, outcome, and lossless details.
    expect(onSelect).toHaveBeenCalledWith('child');
    expect(screen.getByRole('img', { name: `Agent: ${outcome}` })).toBeVisible();
    if (outcome === 'stopped') {
      const label = screen.getByText('Stopped');
      expect(label).toBeVisible();
      expect(label).not.toHaveAttribute('title');
    }
    expect(screen.getByText('partial response')).toBeVisible();
    expect(screen.getByText('original error')).toBeVisible();
  },
);
