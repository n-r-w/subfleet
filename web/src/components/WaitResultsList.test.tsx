import { act, fireEvent, render, screen } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { WaitResultsList } from './WaitResultsList';

// A stopped result shows the neutral outcome without adding a warning pill or a response.
it('shows a stopped target with an icon and plain outcome label', () => {
  // Arrange a stopped wait result without a response.
  const results = [{ key: 'a', role: 'Coder', outcome: 'stopped' }];

  // Act by rendering the results.
  render(<WaitResultsList results={results} />);

  // Assert the state is present on the icon and the label is not a tag.
  expect(screen.getByRole('img', { name: 'Coder: stopped' })).toBeVisible();
  const outcome = screen.getByText('Stopped');
  expect(outcome).toBeVisible();
  expect(outcome.closest('.ant-tag')).toBeNull();
  expect(screen.queryByText('(empty response)')).toBeNull();
});

// Wrapped prose gets a toggle only while the collapsed preview overflows.
it.each([1, 11])('tracks overflow on resize with %i source lines', (lines) => {
  // Arrange measurable content that currently fits, even with many source lines.
  const response = Array.from({ length: lines }, () => 'A report with wrapping prose.').join('\n');
  const showAll = lines === 1 ? 'Show all' : `Show all (${lines} lines)`;
  let contentHeight = 120;
  let notifyResize: ResizeObserverCallback | undefined;
  let observer: ResizeObserver;
  vi.stubGlobal(
    'ResizeObserver',
    class implements ResizeObserver {
      observe = vi.fn();
      disconnect = vi.fn();
      unobserve = vi.fn();

      constructor(callback: ResizeObserverCallback) {
        notifyResize = callback;
        observer = this;
      }
    },
  );
  const scrollHeight = vi.spyOn(HTMLElement.prototype, 'scrollHeight', 'get');
  const clientHeight = vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get');
  scrollHeight.mockImplementation(() => contentHeight);
  clientHeight.mockImplementation(() => Math.min(contentHeight, 219));
  try {
    render(
      <WaitResultsList results={[{ key: 'a', role: 'Coder', outcome: 'completed', response }]} />,
    );

    // Assert real layout metrics take precedence over source line count.
    expect(screen.queryByRole('button', { name: showAll })).toBeNull();

    // Act by narrowing the preview so the prose wraps beyond the height cap.
    contentHeight = 390;
    act(() => notifyResize?.([], observer));

    // Assert the toggle appears with the appropriate label.
    expect(screen.getByRole('button', { name: showAll })).toHaveAttribute('aria-expanded', 'false');

    // Act by expanding the response, then collapsing it again.
    fireEvent.click(screen.getByRole('button', { name: showAll }));
    expect(screen.getByRole('button', { name: 'Show less' })).toHaveAttribute(
      'aria-expanded',
      'true',
    );
    fireEvent.click(screen.getByRole('button', { name: 'Show less' }));

    // Assert the collapsed overflow can be expanded again.
    expect(screen.getByRole('button', { name: showAll })).toHaveAttribute('aria-expanded', 'false');

    // Act by widening the preview until the prose fits again.
    contentHeight = 120;
    act(() => notifyResize?.([], observer));

    // Assert the toggle disappears once nothing is clipped.
    expect(screen.queryByRole('button', { name: showAll })).toBeNull();
  } finally {
    scrollHeight.mockRestore();
    clientHeight.mockRestore();
    vi.unstubAllGlobals();
  }
});
