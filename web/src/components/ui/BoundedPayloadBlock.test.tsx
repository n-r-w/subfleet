import { fireEvent, render, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import { BoundedPayloadBlock } from './BoundedPayloadBlock';

// A multi-line preview can expand without changing its original payload.
it('offers a disclosure only when the payload exceeds the preview', () => {
  // Arrange a short block.
  const { rerender } = render(<BoundedPayloadBlock text="short" />);
  expect(screen.queryByRole('button', { name: /Show all/ })).toBeNull();
  // Act with a larger payload and open it.
  rerender(<BoundedPayloadBlock text={'long\n'.repeat(30)} />);
  fireEvent.click(screen.getByRole('button', { name: 'Show all (31 lines)' }));
  // Assert the disclosure can be reversed.
  expect(screen.getByRole('button', { name: 'Show less' })).toBeVisible();
});
