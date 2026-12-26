import { fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import { CodeViewer, type LineRange } from './CodeViewer';

// Mounts selection state as the actual viewer does.
function Source({ count = 4 }: { count?: number }) {
  const [range, setRange] = useState<LineRange>();
  return (
    <>
      <CodeViewer
        text={Array.from({ length: count }, (_, i) => `Text ${i + 1}`).join('\n')}
        scrollNonce={0}
        selectedRange={range}
        onSelectRange={setRange}
      />
      <button type="button">Outside</button>
    </>
  );
}

// Finds the accessible gutter control for an original file line.
const line = (number: number) => screen.getByRole('button', { name: `Line ${number}` });

describe('selecting source lines', () => {
  // Plain selections toggle, and successive extensions preserve their initial anchor.
  it('selects, extends, and clears using the gutter', () => {
    // Arrange unselected source.
    render(<Source />);
    // Act and assert: select one line, then extend it in both directions.
    fireEvent.click(line(2));
    expect(line(2)).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(line(4), { shiftKey: true });
    expect(line(3)).toHaveAttribute('aria-pressed', 'true');
    fireEvent.click(line(1), { shiftKey: true });
    expect(line(1)).toHaveAttribute('aria-pressed', 'true');
    expect(line(3)).toHaveAttribute('aria-pressed', 'false');
    // Act and assert: clicking the same single line again clears it.
    fireEvent.click(line(2));
    fireEvent.click(line(2));
    expect(line(2)).toHaveAttribute('aria-pressed', 'false');
  });

  // A native selection becomes a retained line range rather than volatile browser selection.
  it('keeps selected source lines when focus leaves the table', () => {
    // Arrange a native range spanning two source rows.
    render(<Source />);
    const start = screen.getByText('Text 2');
    const end = screen.getByText('Text 3');
    const range = document.createRange();
    range.setStart(start.firstChild as Text, 1);
    range.setEnd(end.firstChild as Text, 2);
    const selection = window.getSelection();
    selection?.removeAllRanges();
    selection?.addRange(range);
    // Act by releasing the selection and then clearing the native selection on blur.
    fireEvent.mouseUp(end);
    selection?.removeAllRanges();
    screen.getByRole('button', { name: 'Outside' }).focus();
    // Assert the viewer still exposes both selected file lines.
    expect(line(2)).toHaveAttribute('aria-pressed', 'true');
    expect(line(3)).toHaveAttribute('aria-pressed', 'true');
  });

  // The gutter exposes original lines even after moving past the first page.
  it('uses original file line numbers after paging', () => {
    // Arrange a file longer than the first page.
    render(<Source count={2004} />);
    // Act by moving to and selecting a later source line.
    fireEvent.click(screen.getByRole('button', { name: 'Next' }));
    fireEvent.click(line(2002));
    // Assert the selected gutter control belongs to the later file line.
    expect(line(2002)).toHaveAttribute('aria-pressed', 'true');
    expect(line(2001)).toHaveAttribute('aria-pressed', 'false');
  });
});
