import { fireEvent, render, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import { ReadIssue } from './ReadIssue';

it('shows only the manual failure and returns to a quiet status on the next background failure', async () => {
  // Arrange
  const first = new Error('automatic failure');
  const manual = new Error('explicit failure');
  const query = { data: [], error: first, refetch: async () => ({ error: manual }) };
  const view = render(<ReadIssue query={query} />);
  // Act
  expect(screen.getByText('Data out of date')).toBeVisible();
  expect(screen.queryByText(first.message)).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
  view.rerender(<ReadIssue query={{ ...query, error: manual }} />);
  // Assert
  expect(await screen.findByRole('alert')).toHaveTextContent(manual.message);
  view.rerender(<ReadIssue query={query} />);
  expect(screen.queryByRole('alert')).toBeNull();
  view.rerender(<ReadIssue query={{ ...query, error: null }} />);
  expect(screen.queryByRole('status')).toBeNull();
});
