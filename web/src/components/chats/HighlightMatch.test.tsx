import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { HighlightMatch } from './HighlightMatch';

describe('HighlightMatch', () => {
  // Blank or non-matching queries render plain text without <mark> elements.
  it('renders plain text when query is blank or absent', () => {
    // Arrange and Act: render text with blank and non-matching queries.
    const { container, rerender } = render(<HighlightMatch text="auth-service" query="   " />);
    // Assert no highlight marks are produced.
    expect(container.textContent).toBe('auth-service');
    expect(container.querySelectorAll('mark')).toHaveLength(0);

    // Act: switch to a query that does not occur in text.
    rerender(<HighlightMatch text="auth-service" query="billing" />);
    // Assert plain text remains unhighlighted.
    expect(container.textContent).toBe('auth-service');
    expect(container.querySelectorAll('mark')).toHaveLength(0);
  });

  // Case-insensitive matches wrap each occurrence in <mark class="sf-match-mark"> while preserving original casing.
  it('highlights multiple case-insensitive occurrences safely without HTML injection', () => {
    // Arrange text containing repeated mixed-case matches and HTML-like characters.
    const text = '<Auth> flow for auth-service (AUTH)';

    // Act: highlight trimmed query across the entire string.
    const { container } = render(<HighlightMatch text={text} query="  auth  " />);

    // Assert every occurrence is wrapped with original casing intact and HTML characters stay escaped.
    const marks = Array.from(container.querySelectorAll('mark.sf-match-mark'));
    expect(marks.map((node) => node.textContent)).toEqual(['Auth', 'auth', 'AUTH']);
    expect(container.textContent).toBe(text);
    expect(container.querySelector('auth')).toBeNull();
  });
});
