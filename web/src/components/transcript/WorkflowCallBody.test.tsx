import { render, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import { WorkflowCallBody } from './WorkflowCallBody';

// Search renders the visible workflow fields, never opaque identifiers or protocol output.
it('renders found runs and workflow definitions from typed fields', () => {
  // Arrange a directory-scoped result containing internal metadata and fallback text.
  const { container, rerender } = render(
    <WorkflowCallBody
      call={{
        op: 'workflow_find',
        state: 'succeeded',
        cwd: '/repo',
        raw_result: 'ignored fallback',
        runs: [
          {
            run_id: 'opaque',
            workflow_id: 'coding',
            stage_id: 'plan',
            cwd: '/repo',
            description: 'Plan work',
          },
        ],
      }}
    />,
  );
  // Assert the result shares the directory label and omits the fallback and identifiers.
  expect(screen.getByText('/repo')).toBeVisible();
  expect(screen.getByText('plan')).toBeVisible();
  expect(screen.getByText('Plan work')).toBeVisible();
  expect(container).not.toHaveTextContent(/opaque|run_id|revision|ignored fallback/);
  // Act with a catalog response instead of a run search.
  rerender(
    <WorkflowCallBody
      call={{
        op: 'workflow_list',
        state: 'succeeded',
        workflows: [{ id: 'coding', description: 'Change software' }],
      }}
    />,
  );
  // Assert the definition is presented as a list item.
  expect(screen.getByRole('listitem')).toHaveTextContent('coding — Change software');
});

// Read failures preserve their exact original error message, not unrelated fallback data.
it('keeps multiline errors verbatim and shows fallback only on unparsed success', () => {
  // Arrange and render an error with meaningful formatting.
  const error = 'Cannot open workflow.\n  Try another directory.';
  const { container, rerender } = render(
    <WorkflowCallBody
      call={{ op: 'workflow_inspect', state: 'failed', error_text: error, raw_result: 'unparsed' }}
    />,
  );
  // Assert the monospace failure block retains the source text.
  expect(container.querySelector('.sf-payload[data-error="true"] pre')?.textContent).toBe(error);
  expect(container).not.toHaveTextContent('unparsed');
  // Act with a successful response that could not be decoded.
  rerender(
    <WorkflowCallBody
      call={{ op: 'workflow_inspect', state: 'succeeded', raw_result: 'unparsed' }}
    />,
  );
  // Assert the fallback is visible, without failure styling.
  expect(screen.getByText('unparsed')).toBeVisible();
  expect(screen.queryByText(/Cannot open workflow/)).toBeNull();
});
