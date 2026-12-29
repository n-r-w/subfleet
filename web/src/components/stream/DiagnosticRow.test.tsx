import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { expect, it } from 'vitest';
import { DiagnosticRow } from './DiagnosticRow';

// Diagnostics mount their full payload only while the native disclosure is open.
it('mounts and removes diagnostic details as the row is toggled', async () => {
  // Arrange a diagnostic with a distinct error body.
  const { container } = render(<DiagnosticRow text="Notice" error="Original error" />);
  expect(container.querySelector('details:not([open]) .sf-payload')).toBeNull();
  const summary = screen.getByRole('img', { name: 'Diagnostic' }).closest('summary') as HTMLElement;

  // Act by opening and closing the same summary.
  fireEvent.click(summary);
  expect(await screen.findByText('Original error')).toBeVisible();
  fireEvent.click(summary);

  // Assert the closed payload is removed, not merely hidden.
  await waitFor(() => expect(screen.queryByText('Original error')).not.toBeInTheDocument());
});
