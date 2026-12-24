import { render, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import type { WorkflowEvent } from '../../api/types';
import { WorkflowEventBody, WorkflowEventHeading } from './WorkflowEventBody';

// A transition conveys the ground as ordinary context and keeps the full basis available.
it('separates transition identity, plain ground, and reason', () => {
  // Arrange a grounded transition with full stage descriptions.
  const event: WorkflowEvent = {
    run_id: 'test-run',
    revision: 1,
    workflow_id: 'coding',
    kind: 'transition',
    created_at: '2026-01-01T00:00:00Z',
    from: { id: 'prepare', summary: 'Inspect the inputs' },
    to: { id: 'implement', summary: 'Make the change' },
    ground: 'user_changes_scope',
    basis: 'Work from the updated assignment',
  };
  // Act by rendering the shared header and body.
  const { container } = render(
    <>
      <WorkflowEventHeading event={event} />
      <WorkflowEventBody event={event} />
    </>,
  );
  // Assert the state, plain ground, basis, and complete descriptions remain distinct.
  expect(screen.getByTitle('coding · prepare → implement')).toBeVisible();
  expect(screen.getByTitle('User changes scope')).toHaveTextContent('· User changes scope');
  expect(screen.getByTitle('Work from the updated assignment')).toHaveTextContent(
    '· Work from the updated assignment',
  );
  expect(container.querySelector('.sf-pill')).toBeNull();
  expect(container).toHaveTextContent('Make the change');
});
