import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp } from 'antd';
import { MemoryRouter } from 'react-router';
import { afterEach, expect, it, vi } from 'vitest';
import type { WorkspaceTarget } from '../../api/types';
import { useFileBrowser } from '../../state/useFileBrowser';
import { useReview } from '../../state/useReview';
import { BrowserFilePreview } from './BrowserFilePreview';
import { CenterInspectionStage } from './CenterInspectionStage';

/** Exercises real browser stack state, file inspection and route-owned preview placement. */
function Host({ mode }: { mode: 'inline' | 'stage' }) {
  const target: WorkspaceTarget =
    mode === 'inline'
      ? { kind: 'project', projectKey: 'p', worktreeId: 'w' }
      : { kind: 'task', taskId: 't' };
  const files = useFileBrowser(target);
  const review = useReview('t');
  const props = {
    target,
    stack: files.previewStack,
    positions: files.previewPositions,
    onBack: files.back,
    onClose: files.close,
    onOpenNested: files.openNested,
  };
  return (
    <main>
      <button type="button" onClick={() => files.open('project', 'parent.md', 'parent.md')}>
        Open parent file
      </button>
      {mode === 'inline' ? (
        <BrowserFilePreview {...props} />
      ) : (
        <CenterInspectionStage review={review} browser={props} />
      )}
    </main>
  );
}

afterEach(() => vi.unstubAllGlobals());

// Nested Markdown navigation behaves identically in a project center preview and a chat center stage.
it.each(['inline', 'stage'] as const)(
  'opens, goes back and closes a %s Files preview',
  async (mode) => {
    // Arrange inspections for the selected file and its nested Markdown link.
    const fetch = vi.fn(async (...[url]: [string, RequestInit?]) => {
      if (url.includes('/file-availability?'))
        return Response.json({ available: ['child'], expired: [] });
      const parent = url.endsWith('/open');
      const name = parent ? 'parent.md' : 'child.md';
      return Response.json({
        token: parent ? 'parent' : 'child',
        path: `/repo/${name}`,
        name,
        preview_kind: 'markdown',
        size: 20,
        text: parent ? '[Read child](child.md)' : '# Nested content',
        file_links: parent ? [{ raw_target: 'child.md', token: 'child' }] : [],
      });
    });
    vi.stubGlobal('fetch', fetch);
    render(
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <AntApp>
            <Host mode={mode} />
          </AntApp>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    // Act by opening the file and following its nested link.
    fireEvent.click(screen.getByRole('button', { name: 'Open parent file' }));
    const child = await screen.findByRole('link', { name: 'Read child' });
    // Assert a root file has Back but no redundant Close.
    expect(screen.getByRole('button', { name: 'Back' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Close' })).not.toBeInTheDocument();
    fireEvent.click(child);

    // Assert the correct containing surface and file content.
    expect(await screen.findByRole('heading', { name: 'Nested content' })).toBeVisible();
    expect(await screen.findByRole('main')).toContainElement(
      screen.getByRole('heading', { name: 'Nested content' }),
    );
    expect(screen.getByRole('button', { name: 'Close' })).toBeVisible();
    const request = fetch.mock.calls[0]?.[1];
    expect(JSON.parse(String(request?.body))).toEqual(
      mode === 'inline'
        ? { project_key: 'p', worktree_id: 'w', scope: 'project', path: 'parent.md' }
        : { task_id: 't', scope: 'project', path: 'parent.md' },
    );

    // Act by navigating back, then closing the stack.
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    expect(await screen.findByRole('link', { name: 'Read child' })).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));

    // Assert that Back at depth one returns to the underlying view.
    await waitFor(() =>
      expect(screen.queryByRole('link', { name: 'Read child' })).not.toBeInTheDocument(),
    );
    expect(screen.getByRole('button', { name: 'Open parent file' })).toBeVisible();
  },
);
