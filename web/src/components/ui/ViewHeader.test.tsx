import { render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { ViewHeader } from './ViewHeader';

// The trailing controls share one divider from tools in every occupied configuration.
it.each([
  [true, false, ['Changes']],
  [false, true, ['Close']],
  [true, true, ['Changes', 'Close']],
] as const)('groups lifecycle=%s and close=%s after tools', (changes, close, labels) => {
  // Arrange
  const lifecycle = changes && <button type="button">Changes</button>;
  // Act
  const { container } = render(
    <ViewHeader
      tools={<span>Tools</span>}
      lifecycle={lifecycle}
      onClose={close ? vi.fn() : undefined}
    />,
  );
  // Assert
  expect(container.querySelectorAll('.sf-view-header-divider')).toHaveLength(1);
  const buttons = screen.getAllByRole('button');
  expect(buttons).toHaveLength(labels.length);
  labels.forEach((label, index) => {
    expect(buttons[index]).toHaveAccessibleName(label);
    expect(buttons[index]?.parentElement).toBe(buttons[0]?.parentElement);
  });
});
