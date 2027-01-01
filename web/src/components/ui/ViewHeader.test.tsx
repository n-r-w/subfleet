import { render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ViewHeader } from './ViewHeader';

// Available navigation actions follow the tools in reading order.
it.each([
  [true, false, ['Changes']],
  [false, true, ['Close']],
  [true, true, ['Changes', 'Close']],
] as const)('groups lifecycle=%s and close=%s after tools', (changes, close, labels) => {
  // Arrange
  const lifecycle = changes && <button type="button">Changes</button>;
  // Act
  render(
    <ViewHeader
      tools={<button type="button">Tools</button>}
      lifecycle={lifecycle}
      onClose={close ? vi.fn() : undefined}
    />,
  );
  // Assert
  const buttons = screen.getAllByRole('button');
  const actions = ['Tools', ...labels];
  expect(buttons).toHaveLength(actions.length);
  actions.forEach((label, index) => {
    expect(buttons[index]).toHaveAccessibleName(label);
    expect(buttons[index]).toBeEnabled();
  });
});
