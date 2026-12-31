import { act, fireEvent, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { FindBar } from './FindBar';

describe('FindBar', () => {
  // Renders uniform controls, disables steppers when empty, derives 0 / 0 zero state, and handles Enter/Shift+Enter/Escape.
  it('renders status, disables steppers at zero matches, and steps on Enter and Shift+Enter', () => {
    // Arrange a local 1-char FindBar with zero matches for a non-empty query.
    const fieldRef = createRef<HTMLInputElement>();
    const onStep = vi.fn();
    const onClose = vi.fn();
    const onQueryChange = vi.fn();
    const { rerender } = render(
      <FindBar
        fieldRef={fieldRef}
        ariaLabel="Find in file"
        inputLabel="Find in file"
        placeholder="Find in file…"
        query="xyz"
        activeIndex={-1}
        total={0}
        onQueryChange={onQueryChange}
        onStep={onStep}
        onClose={onClose}
      />,
    );

    // Assert zero-match status styling and disabled steppers.
    const status = screen.getByRole('status');
    expect(status).toHaveTextContent('0 / 0');
    expect(status).toHaveClass('is-zero');
    expect(screen.getByRole('button', { name: 'Previous match' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Next match' })).toBeDisabled();

    // Act by updating to active matches and stepping via Enter, Shift+Enter, and Close button.
    rerender(
      <FindBar
        fieldRef={fieldRef}
        ariaLabel="Find in file"
        inputLabel="Find in file"
        placeholder="Find in file…"
        query="abc"
        activeIndex={1}
        total={4}
        onQueryChange={onQueryChange}
        onStep={onStep}
        onClose={onClose}
      />,
    );
    const input = screen.getByRole('textbox', { name: 'Find in file' });
    expect(screen.getByRole('status')).toHaveTextContent('2 / 4');
    expect(screen.getByRole('status')).not.toHaveClass('is-zero');

    fireEvent.keyDown(input, { key: 'Enter' });
    fireEvent.keyDown(input, { key: 'Enter', shiftKey: true });
    fireEvent.click(screen.getByRole('button', { name: 'Close find' }));

    // Assert step deltas and close call fired cleanly.
    expect(onStep).toHaveBeenNthCalledWith(1, 1);
    expect(onStep).toHaveBeenNthCalledWith(2, -1);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  // Shows minimum-length guidance, delayed flicker-free loading spinner, and inline error alert.
  it('derives min-length guidance, delayed loading spinner, and error alert', async () => {
    // Arrange a conversation-configured FindBar with minChars=3 under fake timers.
    vi.useFakeTimers();
    try {
      const fieldRef = createRef<HTMLInputElement>();
      const { rerender } = render(
        <FindBar
          fieldRef={fieldRef}
          ariaLabel="Find in conversation"
          inputLabel="Find in full history"
          placeholder="Find (min 3 chars)…"
          query="ab"
          minChars={3}
          activeIndex={-1}
          total={0}
          onQueryChange={vi.fn()}
          onStep={vi.fn()}
          onClose={vi.fn()}
        />,
      );

      // Assert min-length status and accessible guidance.
      expect(screen.getByRole('status')).toHaveTextContent('min 3');
      expect(screen.getByRole('status')).toHaveAttribute(
        'aria-label',
        'Enter at least 3 characters to search',
      );

      // Act by entering an active fetching state and advancing past the indicator delay.
      rerender(
        <FindBar
          fieldRef={fieldRef}
          ariaLabel="Find in conversation"
          inputLabel="Find in full history"
          placeholder="Find (min 3 chars)…"
          query="needle"
          minChars={3}
          activeIndex={-1}
          total={0}
          fetching
          onQueryChange={vi.fn()}
          onStep={vi.fn()}
          onClose={vi.fn()}
        />,
      );
      expect(screen.queryByTestId('find-spinner')).toBeNull();
      await act(async () => {
        await vi.advanceTimersByTimeAsync(220);
      });
      expect(screen.getByTestId('find-spinner')).toBeInTheDocument();

      // Act by surfacing an error alert.
      rerender(
        <FindBar
          fieldRef={fieldRef}
          ariaLabel="Find in conversation"
          inputLabel="Find in full history"
          placeholder="Find (min 3 chars)…"
          query="needle"
          minChars={3}
          activeIndex={-1}
          total={0}
          error={
            <span className="sf-find-error" role="alert">
              Search failed
            </span>
          }
          onQueryChange={vi.fn()}
          onStep={vi.fn()}
          onClose={vi.fn()}
        />,
      );
      expect(screen.getByRole('alert')).toHaveTextContent('Search failed');
      expect(screen.queryByTestId('find-spinner')).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });
});
