import { Text } from '@codemirror/state';
import { fireEvent, render, screen } from '@testing-library/react';
import { App as AntApp, ConfigProvider } from 'antd';
import { useMemo, useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import type { WebFileBlameResponse } from '../../api/types';
import { CodeSourceSurface } from '../codeeditor/CodeSourceSurface';
import { BlamePopover } from './BlamePopover';
import { type BlameLineEntry, createBlameGutterExtension, indexFileBlame } from './blameGutter';

const sampleBlame: WebFileBlameResponse = {
  content_hash: 'h1',
  line_count: 3,
  commits: [
    {
      oid: '1111111111111111111111111111111111111111',
      short_oid: '1111111',
      author: 'Ada Lovelace',
      authored_at: '2025-11-14T16:42:00Z',
      subject: 'Initial engine',
      previous_path: 'old/engine.ts',
    },
  ],
  blocks: [
    { start_line: 1, end_line: 2, commit_oid: '1111111111111111111111111111111111111111' },
    { start_line: 3, end_line: 3 },
  ],
};

/** Controlled harness pairing CodeSourceSurface with the native CM6 blame gutter and BlamePopover. */
function BlameHarness({ fallbackFocus }: { fallbackFocus: () => void }) {
  const [active, setActive] = useState<{ entry: BlameLineEntry; origin: HTMLElement } | null>(null);
  const index = useMemo(() => indexFileBlame(sampleBlame), []);
  const extensions = useMemo(
    () => [
      createBlameGutterExtension({
        index,
        activeBlock: active ? active.entry.blockIndex : null,
        onSelectLine: (entry, origin) => setActive({ entry, origin }),
      }),
    ],
    [index, active],
  );
  return (
    <ConfigProvider theme={{ token: { motion: false } }}>
      <AntApp>
        <CodeSourceSurface
          doc={Text.of(['line 1', 'line 2', 'line 3'])}
          externalSyncVersion={0}
          editable
          scrollNonce={0}
          className="sf-cm-has-blame"
          extensions={extensions}
        />
        {active && (
          <BlamePopover
            commit={active.entry.commit}
            line={active.entry.line}
            origin={active.origin}
            fallbackFocus={fallbackFocus}
            onClose={() => setActive(null)}
          />
        )}
      </AntApp>
    </ConfigProvider>
  );
}

describe('blameGutter', () => {
  // Renders grouped committed and uncommitted gutter cells and opens Commit Details on click or keyboard.
  it('renders native CM6 blame cells, groups contiguous lines, and opens BlamePopover', async () => {
    // Arrange a CodeSourceSurface wired with createBlameGutterExtension and BlamePopover.
    const fallbackFocus = vi.fn();
    const { container } = render(<BlameHarness fallbackFocus={fallbackFocus} />);

    // Assert: block start shows author + date once for lines 1-2, and line 3 shows Uncommitted.
    const cells = container.querySelectorAll('.sf-cm-blame-cell');
    expect(cells).toHaveLength(3);
    expect(cells[0]).toHaveClass('block-start');
    expect(cells[0]).toHaveTextContent(/Ada Lovelace/);
    expect(cells[1]).not.toHaveClass('block-start');
    expect(cells[2]).toHaveClass('is-uncommitted');
    expect(cells[2]).toHaveTextContent('Uncommitted');

    // Act: click line 1 blame button to open Commit details, then dismiss with Escape.
    const firstBtn = cells[0]?.querySelector<HTMLElement>('.sf-blame-btn');
    if (!firstBtn) throw new Error('Expected blame gutter button');
    // Gutter buttons live inside CM6's aria-hidden gutter and must stay out of sequential Tab order.
    for (const cell of cells) {
      const btn = cell.querySelector<HTMLButtonElement>('.sf-blame-btn');
      expect(btn).toHaveAttribute('tabindex', '-1');
    }
    fireEvent.click(firstBtn);
    expect(await screen.findByRole('dialog', { name: 'Commit details' })).toBeInTheDocument();
    expect(screen.getByText('Initial engine')).toBeInTheDocument();
    expect(screen.getByText('old/engine.ts')).toBeInTheDocument();

    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.queryByRole('dialog', { name: 'Commit details' })).toBeNull();
    // Because .cm-gutters is aria-hidden="true", safe fallbackFocus runs on Escape dismissal.
    expect(fallbackFocus).toHaveBeenCalledOnce();
  });
});
