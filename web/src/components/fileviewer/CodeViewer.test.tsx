import { fireEvent, render, screen, within } from '@testing-library/react';
import { App } from 'antd';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { WebFileBlameResponse } from '../../api/types';
import { CodeViewer, type LineRange } from './CodeViewer';
import { MAX_VISIBLE_LINES } from './highlight';

// Mounts selection state as the actual viewer does.
function Source({ count = 4, blame }: { count?: number; blame?: WebFileBlameResponse }) {
  const [range, setRange] = useState<LineRange>();
  return (
    <>
      <CodeViewer
        text={Array.from({ length: count }, (_, i) => `Text ${i + 1}`).join('\n')}
        scrollNonce={0}
        selectedRange={range}
        blame={blame}
        onSelectRange={setRange}
      />
      <button type="button">Outside</button>
    </>
  );
}

// Finds the accessible gutter control for an original file line.
const line = (number: number) => screen.getByRole('button', { name: `Line ${number}` });

/** Attribution runs across the first page boundary and ends in a working-tree edit. */
const attribution: WebFileBlameResponse = {
  content_hash: 'hash',
  line_count: MAX_VISIBLE_LINES + 2,
  commits: [
    {
      oid: '3'.repeat(64),
      short_oid: '3333333',
      author: 'Ada',
      subject: 'Rename helper',
      authored_at: '2025-11-14T16:42:00Z',
      previous_path: 'old  name\twith space.ts',
    },
  ],
  blocks: [
    { start_line: 1, end_line: MAX_VISIBLE_LINES + 1, commit_oid: '3'.repeat(64) },
    { start_line: MAX_VISIBLE_LINES + 2, end_line: MAX_VISIBLE_LINES + 2 },
  ],
};

/** Attribution is clickable on later pages and Escape only dismisses the popover. */
it('repeats page attribution and restores focus after explaining a working-tree edit', async () => {
  // Arrange attribution spanning two pages.
  render(<Source count={attribution.line_count} blame={attribution} />);
  expect(screen.getByText('Ada')).toBeVisible();
  // Act by paging and inspecting the last line.
  fireEvent.click(screen.getByRole('button', { name: 'Next' }));
  expect(screen.getByText('Ada')).toBeVisible();
  const trigger = screen.getByRole('button', {
    name: `Git blame for line ${attribution.line_count}`,
  });
  fireEvent.click(trigger);
  // Assert the uncommitted disclosure identifies the selected line.
  const dialog = await screen.findByRole('dialog', { name: /uncommitted/i });
  expect(dialog).toHaveTextContent(new RegExp(`\\b${attribution.line_count}\\b`));
  const shellEscape = vi.fn();
  window.addEventListener('keydown', shellEscape);
  try {
    // Act by dismissing the disclosure with Escape.
    fireEvent.keyDown(dialog, { key: 'Escape' });
    // Assert focus returns and Escape stays inside the viewer.
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(trigger).toHaveFocus();
    expect(shellEscape).not.toHaveBeenCalled();
  } finally {
    window.removeEventListener('keydown', shellEscape);
  }
  // Act by selecting the source line.
  fireEvent.click(line(attribution.line_count));
  // Assert the gutter can still select the line.
  expect(line(attribution.line_count)).toHaveAttribute('aria-pressed', 'true');
  // Act by opening the context menu on the selection.
  fireEvent.contextMenu(line(attribution.line_count));
  // Assert line contents remain available to copy.
  expect(await screen.findByRole('menuitem', { name: 'Copy contents' })).toBeInTheDocument();
});

afterEach(() => vi.unstubAllGlobals());

/** A committed disclosure copies the full object ID and dismisses on outside interaction. */
it('copies the full commit SHA from a line inside a block', async () => {
  // Arrange committed lines and a writable clipboard.
  const writeText = vi.fn(async (_value: string) => {});
  vi.stubGlobal('navigator', Object.create(navigator, { clipboard: { value: { writeText } } }));
  render(
    <App>
      <Source
        blame={{
          ...attribution,
          line_count: 4,
          blocks: [{ start_line: 1, end_line: 4, commit_oid: '3'.repeat(64) }],
        }}
      />
    </App>,
  );
  // Act by opening a non-header cell of the commit block.
  fireEvent.click(screen.getByRole('button', { name: 'Git blame for line 2' }));
  const details = within(await screen.findByRole('dialog', { name: 'Commit details' }));
  // Assert the subject, exact previous path, and short SHA's full identity.
  expect(details.getByText('Rename helper')).toBeInTheDocument();
  const path = details.getByText('old  name\twith space.ts', { normalizer: (text) => text });
  expect(path).toBeInTheDocument();
  expect(details.getByText('3333333')).toHaveAttribute('title', '3'.repeat(64));
  // Act by copying the SHA.
  fireEvent.click(details.getByRole('button', { name: 'Copy SHA' }));
  // Assert the clipboard receives the full OID.
  expect(await details.findByRole('button', { name: 'Copied' })).toBeInTheDocument();
  expect(writeText).toHaveBeenCalledWith('3'.repeat(64));
  // Act by clicking outside the attribution panel.
  fireEvent.pointerDown(screen.getByRole('button', { name: 'Outside' }));
  // Assert the disclosure closes.
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
});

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
