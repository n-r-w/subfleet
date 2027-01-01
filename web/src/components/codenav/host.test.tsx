import { Text } from '@codemirror/state';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { App as AntApp, ConfigProvider } from 'antd';
import { type Ref, useImperativeHandle, useState } from 'react';
import { createMemoryRouter, RouterProvider } from 'react-router';
import { afterEach, expect, it, vi } from 'vitest';
import { App } from '../../App';
import { DirtyGuardProvider } from '../../state/DirtyGuardContext';
import { NavigationHistoryProvider } from '../../state/NavigationHistoryContext';
import { useReview } from '../../state/useReview';
import { browse, detail, page, StubEventSource, task } from '../../test/shell';
import { CenterInspectionStage } from '../fileviewer/CenterInspectionStage';
import { file } from '../fileviewer/FileViewer.testHelpers';
import { FindShortcutProvider } from '../find/FindShortcutContext';
import type { CodeLocation, CodeNavigation, CodePosition } from './types';

/** Selection before the jump. */
const origin = { line: 0, character: 6, end_line: 0, end_character: 7 };
/** Granted source outside the checkout. */
const destination: CodeLocation = {
  ...origin,
  character: 2,
  end_character: 3,
  token: 'external',
  path: '/lib/x.ts',
  display_path: 'x.ts',
  same_file: false,
  read_only: true,
};

/** Draft with a declaration at column two and a use at column six. */
const draft = '  x=> x';

/** Exercise host actions separately from pointer hit testing. */
function Surface({
  handleRef,
  savedPosition,
  navigation,
  navigationReveal,
  editable,
  onDocChange,
}: {
  handleRef: Ref<unknown>;
  savedPosition?: { originRange?: CodePosition };
  navigation?: CodeNavigation;
  navigationReveal?: CodePosition;
  editable: boolean;
  onDocChange?: (doc: Text) => void;
}) {
  const [restored, setRestored] = useState<CodePosition>();
  useImperativeHandle(
    handleRef,
    () => ({
      snapshot: () => ({ scrollLeft: 0, scrollTop: 0 }),
      capturePosition: () => ({ editorScrollLeft: 0, uncollapsedBlocks: [] }),
      getChunkMetrics: () => [],
      restorePosition: (_blocks: unknown, position?: { originRange?: CodePosition }) =>
        setRestored(position?.originRange),
      getView: () => null,
    }),
    [],
  );
  const revision = navigation?.revision;
  return (
    <>
      <output data-testid="revision">
        {revision && ('content' in revision ? revision.content.toString() : revision.expected_hash)}
      </output>
      <output data-testid="source">{JSON.stringify(navigation?.source)}</output>
      <output data-testid="position">
        {navigationReveal?.character ??
          savedPosition?.originRange?.character ??
          restored?.character}
      </output>
      {editable && (
        <button type="button" onClick={() => onDocChange?.(Text.of([draft]))}>
          Edit
        </button>
      )}
      <button
        type="button"
        onClick={() =>
          navigation?.onJump(
            {
              ...destination,
              token: file.token,
              path: file.path,
              read_only: false,
              same_file: true,
            },
            origin,
          )
        }
      >
        Local
      </button>
      <button type="button" onClick={() => navigation?.onJump(destination, origin)}>
        External
      </button>
      <button
        type="button"
        onClick={() =>
          navigation?.onJump(
            { ...destination, token: 'peer', path: '/repo/x.ts', read_only: false },
            origin,
          )
        }
      >
        Peer
      </button>
    </>
  );
}
vi.mock('../codeeditor/CodeSourceSurface', () => ({ CodeSourceSurface: Surface }));
vi.mock('../codeeditor/CodeDiffSurface', () => ({ CodeDiffSurface: Surface }));

afterEach(() => {
  vi.unstubAllGlobals();
  window.history.replaceState({}, '', '/');
});

/** Back restores the working comparison after inspecting a granted source. */
it.each(['embedded', 'standalone'])(
  'returns to the %s working diff from a read-only target',
  async (mode) => {
    // Arrange
    if (mode === 'standalone') vi.stubGlobal('innerWidth', 390);
    vi.stubGlobal('EventSource', StubEventSource);
    const change = {
      path: 'file.ts',
      preview: 'text',
      index: { status: '' },
      worktree: { status: 'M' },
    };
    vi.stubGlobal('fetch', async (input: string) => {
      const path = new URL(input, 'http://localhost').pathname;
      if (path.endsWith('/changes'))
        return Response.json({ root: '/repo', branch: 'main', files: [change], workspaces: [] });
      if (path.endsWith('/diff'))
        return Response.json({
          file: change,
          sections: [
            {
              section: 'unstaged',
              kind: 'text',
              editable: true,
              old_content: '',
              new_content: file.text,
              content_hash: 'working',
            },
          ],
        });
      if (path.endsWith('/files/external'))
        return Response.json({ ...file, ...destination, name: 'x.ts' });
      if (path.endsWith('/outcomes'))
        return Response.json({ outcomes_cut: 'boot:1', outcomes: [] });
      if (path.endsWith('/project-groups'))
        return Response.json({ groups: [], ungrouped_count: 0, total_project_count: 0 });
      if (path.endsWith('/orch-alpha'))
        return Response.json({
          ...detail,
          task: { ...task, origin: 'registered', physical_cwd: '/repo' },
        });
      return Response.json(page);
    });
    // Act by opening the working diff in this host.
    if (mode === 'embedded')
      browse('/tasks/orch-alpha?panel=changes&root=%2Frepo&diff=file.ts&layer=local');
    else {
      window.history.replaceState({}, '', '/tasks/orch-alpha/diff?root=/repo&diff=file.ts');
      render(
        <ConfigProvider theme={{ token: { motion: false } }}>
          <App />
        </ConfigProvider>,
      );
    }
    // Assert the working revision identifies the task checkout.
    await waitFor(() => expect(screen.getByTestId('revision')).toHaveTextContent('working'), {
      timeout: 5000,
    });
    expect(JSON.parse(screen.getByTestId('source').textContent ?? '')).toEqual({
      target: { kind: 'task', taskId: 'orch-alpha' },
      root: '/repo',
      path: 'file.ts',
    });
    // Act by following the external definition.
    fireEvent.click(screen.getByText('External'));
    // Assert the host reveals a read-only destination.
    await waitFor(() => expect(screen.getByTestId('source')).toHaveTextContent('external'));
    await waitFor(() => expect(screen.getByTestId('position')).toHaveTextContent('2'));
    expect(screen.queryByText('Edit')).toBeNull();
    expect(screen.getByLabelText('Read only')).toBeInTheDocument();
    // Act by returning through the host's navigation controls.
    if (mode === 'standalone') {
      const show = screen.getByRole('button', { name: 'Show Changes' });
      fireEvent.click(show);
      // Assert the changes overlay takes over interaction.
      expect(show.closest('[inert]')).not.toBeNull();
      // Act by dismissing the overlay before going back.
      fireEvent.keyDown(window, { key: 'Escape' });
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    } else fireEvent.keyDown(window, { key: 'Escape' });
    // Assert the original working position is restored.
    await waitFor(() => expect(screen.getByTestId('revision')).toHaveTextContent('working'));
    await waitFor(() => expect(screen.getByTestId('position')).toHaveTextContent('6'));
  },
);

/** Files owner with a real route-backed viewer. */
function Stage() {
  return (
    <CenterInspectionStage
      review={useReview('one')}
      filesTarget={{ kind: 'task', taskId: 'one' }}
    />
  );
}
/** Files previews use the inspected grant, and Back protects a dirty jump destination. */
it('returns through the original browser request only after discard', async () => {
  // Arrange

  const router = createMemoryRouter(
    [
      {
        path: '/tasks/one',
        element: (
          <NavigationHistoryProvider storage={null} getBrowserBounds={() => ({})}>
            <DirtyGuardProvider>
              <FindShortcutProvider>
                <Stage />
              </FindShortcutProvider>
            </DirtyGuardProvider>
          </NavigationHistoryProvider>
        ),
      },
    ],
    { initialEntries: [`/tasks/one?browse=project&path=${file.name}`] },
  );
  vi.stubGlobal('fetch', async (input: string) => {
    if (input.endsWith('/open')) return Response.json(file);
    if (input.endsWith('/files/peer'))
      return Response.json({ ...file, token: 'peer', path: '/repo/x.ts', name: 'x.ts' });
    return Response.json({});
  });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <AntApp>
        <RouterProvider router={router} />
      </AntApp>
    </QueryClientProvider>,
  );
  // Act
  await waitFor(() => expect(screen.getByTestId('source')).toHaveTextContent('file'));
  fireEvent.click(screen.getByText('Peer'));
  await waitFor(() => expect(screen.getByTestId('source')).toHaveTextContent('peer'));
  // Act by editing the peer and requesting a return.
  fireEvent.click(screen.getByText('Edit'));
  fireEvent.click(screen.getByRole('button', { name: 'Back' }));
  // Act by confirming the discard prompt.
  fireEvent.click(await screen.findByRole('button', { name: 'Discard' }));
  // Assert the browser returns to the original location without closing.
  await waitFor(() => expect(screen.getByTestId('source')).toHaveTextContent('file'));
  await waitFor(() => expect(screen.getByTestId('position')).toHaveTextContent('6'));
  expect(router.state.location.search).toContain('browse=project');
});

/** Same-document jumps preserve the live draft, while crossing files asks first. */
it('keeps a changed draft through a same-file round trip and a cancelled exit', async () => {
  // Arrange
  vi.stubGlobal('fetch', async (input: string) =>
    Response.json(input.endsWith('/files/file') ? file : {}),
  );
  window.history.replaceState({}, '', '/files/file');
  render(
    <ConfigProvider theme={{ token: { motion: false } }}>
      <App />
    </ConfigProvider>,
  );
  await waitFor(() => expect(screen.getByTestId('revision')).toHaveTextContent('first'));
  // Act by editing and following a local definition.
  fireEvent.click(screen.getByText('Edit'));
  fireEvent.click(screen.getByText('Local'));
  // Assert the destination is revealed.
  await waitFor(() => expect(screen.getByTestId('position')).toHaveTextContent('2'));
  // Act by returning within the same editor.
  fireEvent.click(screen.getByRole('button', { name: 'Back' }));
  // Assert the draft and original position survived the round trip.
  await waitFor(() => expect(screen.getByTestId('position')).toHaveTextContent('6'));
  expect(screen.getByTestId('revision').textContent).toBe(draft);
  // Act by cancelling a jump out of the dirty editor.
  fireEvent.click(screen.getByText('External'));
  fireEvent.click(await screen.findByText('Cancel'));
  // Assert cancellation preserves the draft.
  expect(screen.getByTestId('revision').textContent).toBe(draft);
});
