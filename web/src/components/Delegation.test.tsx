import { fireEvent, render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import type { Action } from '../api/types';
import { PRIOR_DAY_ISO } from '../test/shell';
import { Delegation } from './Delegation';

// Completed waits distinguish cancellation from timeout and diagnostic failure.
it.each([
  [{ canceled: true, timed_out: true }, 'Canceled', 'canceled', false],
  [{ timed_out: true }, 'Timed out', 'Waiting', false],
  [{ canceled: true, timed_out: true, diagnostic: 'Unknown session' }, 'Error', 'failed', true],
] as const)('renders the wait outcome as %s (%s)', (outcome, label, state, diagnostic) => {
  // Arrange a wait for two unfinished subagents.
  const action: Action = {
    id: 'wait',
    owner: 'task',
    tool: 'subagent_wait',
    invoked: 1,
    returned: 2,
    invoked_at: PRIOR_DAY_ISO,
    timeout_seconds: 1800,
    targets: [{ local_id: 'a' }, { local_id: 'b' }],
    ...outcome,
  };
  render(<Delegation action={action} onSelect={vi.fn()} />);

  // Act by expanding the wait.
  const result = screen.getByText(label);
  fireEvent.click(result.closest('summary') as HTMLElement);

  // Assert the outcome tone, results, and optional diagnostic.
  expect(result).toHaveAttribute('data-state', state);
  expect(
    screen.getByText(
      outcome.timed_out && label === 'Timed out' ? 'Timeout 30m' : 'Timeout 30m · 0 of 2 results',
    ),
  ).toBeVisible();
  expect(screen.queryAllByText('Technical details')).toHaveLength(diagnostic ? 1 : 0);
});

// The Workbench summarizes mixed results without exposing response bodies.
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
  render(<Delegation action={action} onSelect={vi.fn()} />);

  // Act by expanding its disclosure.
  const title = screen.getByText('Waited');
  expect(title.parentElement).toHaveTextContent('· Subagent, Subagent');
  fireEvent.click(title);

  // Assert the compact expanded body shows status only.
  expect(screen.getByText('1 result · 1 inactive')).toBeVisible();
  expect(screen.getByText('Inactive')).toHaveAttribute('data-state', 'inactive');
  expect(screen.getByText('Timeout 5m')).toBeVisible();
  expect(screen.queryByText('Monitor-only report')).toBeNull();
  expect(screen.queryByText(/\b(Any|All)\b/)).toBeNull();
  expect(screen.queryByRole('button', { name: 'Copy' })).toBeNull();
});
