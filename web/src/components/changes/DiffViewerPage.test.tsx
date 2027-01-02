// @vitest-environment-options {"url":"http://workbox.test:7777"}
import { EditorView } from '@codemirror/view';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { afterEach, expect, it, vi } from 'vitest';
import { App } from '../../App';
import type { MonitorDemand } from '../../api/types';
import { stubElementWidth } from '../../test/layout';
import { StubEventSource } from '../../test/shell';
import { file } from '../fileviewer/FileViewer.testHelpers';

/** A working comparison and its granted symbol destinations. */
function drill(cold = false, destinations = ['B', 'C', 'D']) {
  const files = ['a.ts', 'b.ts'].map((path) => ({
    path,
    preview: 'text',
    index: { status: '' },
    worktree: { status: 'M' },
  }));
  const tokens = cold ? ['D'] : destinations;
  let demand: MonitorDemand | undefined;
  StubEventSource.instances = [];
  vi.stubGlobal('EventSource', StubEventSource);
  vi.stubGlobal('fetch', async (input: string, init?: RequestInit) => {
    const url = new URL(input, location.origin);
    if (url.pathname.endsWith('/monitor/demand')) {
      demand = JSON.parse(String(init?.body)) as MonitorDemand;
      return Response.json({ revision: demand.revision }, { status: 202 });
    }
    if (url.pathname.endsWith('/checkout-observation'))
      return Response.json({
        id: 'selected',
        path: '/repo',
        branch: 'main',
        is_linked: true,
        removed: false,
      });
    if (url.pathname.endsWith('/changes')) return Response.json({ root: '/repo', files });
    if (url.pathname.endsWith('/diff'))
      return Response.json({
        file: files.find((f) => f.path === url.searchParams.get('path')),
        sections: [
          {
            section: 'unstaged',
            kind: 'text',
            editable: true,
            old_content: 'old',
            new_content: file.text,
            content_hash: 'working',
          },
        ],
      });
    if (url.pathname.endsWith('/code/definition')) {
      const token = tokens.shift();
      return Response.json({
        status: 'ok',
        locations: [
          {
            token,
            same_file: token === 'B',
            line: 0,
            character: 6,
            end_line: 0,
            end_character: 7,
            path: `/repo/${token}.ts`,
            display_path: `${token}.ts`,
            read_only: false,
          },
        ],
      });
    }
    if (url.pathname.includes('/files/')) {
      const token = url.pathname.split('/').at(-1);
      return Response.json({ ...file, token, path: `/repo/${token}.ts`, name: `${token}.ts` });
    }
    return Response.json({ status: 'not_in_repository' });
  });
  window.history.replaceState(
    {},
    '',
    `/tasks/task/diff?root=%2Frepo&diff=${cold ? 'b.ts&grant=C#L1' : 'a.ts'}`,
  );
  render(
    <ConfigProvider theme={{ token: { motion: false } }}>
      <App />
    </ConfigProvider>,
  );
  return () => demand;
}

/** Follow a definition from the currently exposed editor. */
async function jump() {
  const view = await waitFor(() => {
    const node =
      document.querySelector('.cm-merge-b .cm-content') ?? document.querySelector('.cm-content');
    const view = node instanceof HTMLElement ? EditorView.findFromDOM(node) : null;
    if (!view?.state.doc.length) throw Error('Editor unavailable');
    return view;
  });
  vi.spyOn(view, 'posAndSideAtCoords').mockReturnValue({ pos: 2, assoc: -1 });
  fireEvent.click(view.contentDOM.querySelector('.cm-line') as HTMLElement, { ctrlKey: true });
  return view;
}

// Same-document drill visits preserve the merge editor and return to the stepped comparison.
it('steps, drills, closes, goes Forward and reselects the underlying diff', async () => {
  // Arrange
  stubElementWidth('sf-diff', 360);
  drill();
  await screen.findByText('1/2');
  expect(screen.getByRole('button', { name: 'Back' })).toBeDisabled();
  expect(screen.getByRole('button', { name: 'Forward' })).toBeDisabled();
  // Act and assert: file paging creates ordinary history, not drill depth.
  fireEvent.click(screen.getByRole('button', { name: 'Next file' }));
  await screen.findByText('2/2');
  fireEvent.click(screen.getByRole('button', { name: 'Back' }));
  await screen.findByText('1/2');
  fireEvent.click(screen.getByRole('button', { name: 'Forward' }));
  await screen.findByText('2/2');
  // Act
  const working = await jump();
  // Assert
  await waitFor(() => expect(working.state.selection.main).toMatchObject({ anchor: 6, head: 7 }));
  expect(working.dom.isConnected).toBe(true);
  expect(screen.queryByRole('button', { name: 'Close' })).toBeNull();
  // Act and assert: both lifecycle actions survive the cross-file drill.
  await jump();
  await screen.findByText('C.ts');
  expect(screen.getByRole('button', { name: 'Hide Changes' })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Close' })).toBeVisible();
  await jump();
  await screen.findByText('D.ts');
  fireEvent.click(screen.getByRole('button', { name: 'Back' }));
  await screen.findByText('C.ts');
  fireEvent.click(screen.getByRole('button', { name: 'Close' }));
  await screen.findByText('2/2');
  expect(screen.getByRole('button', { name: 'Back' })).toBeEnabled();
  const originKey = history.state.key;
  fireEvent.click(screen.getByRole('button', { name: 'Forward' }));
  await waitFor(() => expect(history.state.key).not.toBe(originKey));
  window.history.forward();
  await screen.findByText('C.ts');
  window.history.forward();
  await screen.findByText('D.ts');
  fireEvent.click(within(screen.getByRole('complementary')).getByRole('button', { name: /b\.ts/ }));
  await screen.findByText('2/2');
  expect(location.search).not.toContain('grant=');
  expect(screen.getByRole('button', { name: 'Forward' })).toBeDisabled();
  expect(screen.queryByRole('button', { name: 'Close' })).toBeNull();
});

// A narrow comparison keeps lifecycle controls and the live buffer across repeated symbols.
it('keeps Back, Close, Changes and steppers on a narrow working diff', async () => {
  // Arrange
  stubElementWidth('sf-diff', 360);
  drill(false, ['B', 'B']);
  await screen.findByText('1/2');
  const working = await jump();
  await waitFor(() => expect(screen.getByRole('button', { name: 'Back' })).toBeEnabled());
  act(() => working.dispatch({ changes: { from: working.state.doc.length, insert: ' draft' } }));
  // Act
  await jump();
  const close = await screen.findByRole('button', { name: 'Close' });
  // Assert
  for (const name of ['Back', 'Hide Changes', 'Next file', 'Previous file']) {
    expect(screen.getByRole('button', { name })).toBeVisible();
  }
  expect(working.dom.isConnected).toBe(true);
  await waitFor(() => expect(working.state.selection.main).toMatchObject({ anchor: 6, head: 7 }));
  // Act and assert: Close restores the symbol origin without losing the live draft.
  fireEvent.click(close);
  await waitFor(() => expect(screen.getByRole('button', { name: 'Back' })).toBeDisabled());
  expect(working.state.doc.toString()).toContain('draft');
  await waitFor(() => expect(working.state.selection.main).toMatchObject({ anchor: 0, head: 5 }));
});

// A blocked selection retains the narrow drawer; a committed POP dismisses it.
it('dismisses the Changes drawer only after a committed visit', async () => {
  // Arrange
  vi.stubGlobal('innerWidth', 400);
  stubElementWidth('sf-diff', 360);
  drill();
  await screen.findByText('1/2');
  fireEvent.click(screen.getByRole('button', { name: 'Next file' }));
  await screen.findByText('2/2');
  const view = await waitFor(() => {
    const node = document.querySelector<HTMLElement>('.cm-content[contenteditable=true]');
    const editor = node && EditorView.findFromDOM(node);
    if (!editor?.state.doc.length) throw Error('Missing editor');
    return editor;
  });
  act(() => view.dispatch({ changes: { from: 0, insert: 'draft' } }));
  fireEvent.click(screen.getByRole('button', { name: 'Show Changes' }));
  // Act
  fireEvent.click(within(screen.getByRole('complementary')).getByRole('button', { name: /a\.ts/ }));
  fireEvent.click(
    within(await screen.findByRole('dialog')).getByRole('button', { name: 'Cancel' }),
  );
  // Assert
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  expect(screen.getByRole('complementary')).toBeVisible();
  // Act
  window.history.back();
  fireEvent.click(
    within(await screen.findByRole('dialog')).getByRole('button', { name: 'Discard' }),
  );
  // Assert
  await screen.findByText('1/2');
  expect(screen.queryByRole('complementary')).toBeNull();
  expect(await screen.findByRole('button', { name: 'Show Changes' })).toBeVisible();
});

// Revocation leaves navigation available even when no underlying comparison visit exists.
it.each(['monitor_removed', 'checkout', 'grant_invalid'])(
  'keeps cold drill navigation after %s',
  async (reason) => {
    // Arrange
    const demand = drill(true);
    await screen.findByText('C.ts');
    const stream = StubEventSource.instances.at(-1);
    await act(async () => {
      stream?.emitOpen();
      stream?.emitEvent('monitor_ready', { connection_id: 'diff' });
    });
    await jump();
    await screen.findByText('D.ts');
    const interest = () => demand()?.interests.find((i) => i.kind === 'file' && i.token === 'D');
    await waitFor(() => expect(interest()).toBeDefined());
    // Act
    await act(async () =>
      reason === 'checkout'
        ? stream?.emitEvent('monitor_removed', {
            items: [{ kind: 'checkout', worktree_id: 'selected' }],
          })
        : reason === 'monitor_removed'
          ? stream?.emitEvent(reason, { items: [{ kind: 'task', task_id: 'task' }] })
          : stream?.emitEvent('monitor_update', {
              revision: demand()?.revision,
              items: [{ key: interest()?.key, state: 'unavailable', reason, dirty: true }],
            }),
    );
    // Assert
    await waitFor(() => expect(screen.queryByText('D.ts')).toBeNull());
    expect(screen.getByRole('button', { name: 'Back' })).toBeVisible();
    const close = screen.getByRole('button', { name: 'Close' });
    if (reason === 'checkout') {
      expect(document.querySelector('.cm-editor')).toBeNull();
      expect(screen.queryByRole('complementary')).toBeNull();
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
      await waitFor(() => expect(location.search).toContain('grant=C'));
      return;
    }
    if (reason === 'monitor_removed') fireEvent.click(close);
    else {
      fireEvent.keyDown(document.body, { key: 'Escape' });
      await screen.findByText('C.ts');
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    }
    if (reason === 'monitor_removed') await screen.findByText('Checkout is no longer available.');
    else await screen.findByText('2/2');
    expect(location.search).not.toContain('grant=');
    expect(location.hash).toBe('');
  },
);

// Standalone navigation revalidates the requested checkout and keeps its list read-only.
it.each([
  ['tasks', 'worktree', 'session_id'],
  ['projects', 'checkout', 'worktree_id'],
] as const)(
  'opens a standalone %s diff and pages within its checkout',
  async (owner, selector, apiSelector) => {
    // Arrange a cold standalone locator and a daemon with two binary changes.
    const files = ['first.png', 'second.png'].map((path) => ({
      path,
      index: { status: '' },
      worktree: { status: path === 'first.png' ? 'M' : 'D' },
      preview: 'binary',
    }));
    window.history.replaceState(
      {},
      '',
      `/${owner}/one/diff?root=%2Frepo&diff=first.png&${selector}=linked`,
    );
    const request = vi.fn(async (input: string) => {
      const url = new URL(input, 'http://localhost');
      expect(url.searchParams.get(apiSelector)).toBe('linked');
      if (url.pathname.endsWith('/changes'))
        return Response.json({ root: '/repo', branch: 'topic', files, host_user: 'dev' });
      expect(url.pathname).toBe(`/api/v1/web/${owner}/one/diff`);
      expect(url.searchParams.get('root')).toBe('/repo');
      return Response.json({
        file: files.find((file) => file.path === url.searchParams.get('path')),
        sections: [{ section: 'unstaged', kind: 'unavailable', editable: false }],
      });
    });
    vi.stubGlobal('fetch', request);
    // Act by opening and reselecting the original file.
    render(<App />);
    const changes = within(await screen.findByRole('complementary', { name: 'Changes' }));
    const first = await changes.findByRole('button', { name: /first\.png/ });
    fireEvent.click(first);
    // Assert the viewer stays open and does not expose write operations.
    expect(await screen.findByText('Preview unavailable: binary')).toBeVisible();
    expect(first).toHaveAttribute('aria-current', 'true');
    expect(changes.queryByRole('button', { name: /stage|discard|delete/i })).toBeNull();
    expect(screen.getByText('1/2')).toBeVisible();
    // Act and assert: both the header and read-only tree reuse confirmed daemon metadata and omit Files navigation.
    expect(screen.queryByRole('button', { name: 'Open in Files' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Show in Files' })).toBeNull();
    const launch = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    fireEvent.click(screen.getByRole('button', { name: 'Open in VS Code' }));
    fireEvent.contextMenu(first, { button: 2 });
    expect(screen.queryByRole('menuitem', { name: /Show in Files/ })).toBeNull();
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Open in VS Code' }));
    expect(
      launch.mock.contexts.map((link) => (link as HTMLAnchorElement).getAttribute('href')),
    ).toEqual([
      'vscode://vscode-remote/ssh-remote+dev@workbox.test/repo/first.png:1',
      'vscode://vscode-remote/ssh-remote+dev@workbox.test/repo/first.png:1',
    ]);
    launch.mockRestore();
    // Act through the standalone filter and the remaining row.
    fireEvent.change(changes.getByRole('textbox', { name: 'Filter paths' }), {
      target: { value: 'second' },
    });
    expect(screen.queryByText('1/2')).toBeNull();
    expect(screen.getByRole('button', { name: 'Next file' })).toBeDisabled();
    fireEvent.click(changes.getByRole('button', { name: /second\.png/ }));
    // Assert the new URL and filter-scoped position.
    expect(await screen.findByText('1/1')).toBeVisible();
    expect(new URLSearchParams(location.search).get('diff')).toBe('second.png');
    // Assert a deleted local file is copyable but not editor-openable from either surface.
    expect(screen.queryByRole('button', { name: 'Open in VS Code' })).toBeNull();
    fireEvent.contextMenu(changes.getByRole('button', { name: /second\.png/ }), { button: 2 });
    expect(await screen.findByRole('menuitem', { name: 'Copy absolute path' })).toBeInTheDocument();
    expect(screen.queryByRole('menuitem', { name: 'Open in VS Code' })).toBeNull();
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape', keyCode: 27 });
    fireEvent.click(screen.getByRole('button', { name: 'Hide Changes' }));
    expect(screen.queryByRole('complementary', { name: 'Changes' })).toBeNull();
  },
);

// Editor eligibility follows the live checkout in both the diff header and the layered tree.
it.each([
  { layer: 'committed', deleted: true },
  { layer: 'commit', commit: 'head', deleted: true },
  { layer: 'commit', commit: 'older', branchDeletion: false, deleted: false },
  { layer: 'commit', commit: 'older', branchDeletion: true, deleted: true },
  { layer: 'staged', index: 'M', worktree: 'D', deleted: true },
  { layer: 'staged', index: 'D', worktree: '', deleted: true },
  { layer: 'staged', index: 'D', worktree: '?', deleted: false },
])('editor eligibility: $layer $commit $index/$worktree $branchDeletion', async (scenario) => {
  // Arrange a deletion comparison or a local path with independent index and worktree entries.
  const path = 'example.png';
  const gitFile = { path, status: 'D', preview: 'binary' };
  const localFile = {
    path,
    index: { status: scenario.index ?? '' },
    worktree: { status: scenario.worktree ?? '' },
    preview: 'binary',
  };
  const { layer, commit } = scenario;
  const branchDeletion = layer === 'committed' || scenario.branchDeletion;
  const locator = new URLSearchParams({ root: '/repo', diff: path, layer });
  if (commit) locator.set('commit', commit);
  if (branchDeletion) locator.set('base', 'main');
  window.history.replaceState({}, '', `/projects/one/diff?${locator}`);
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string) => {
      if (new URL(input, location.origin).pathname.endsWith('/changes'))
        return Response.json({
          root: '/repo',
          branch: 'topic',
          git_state: { head_oid: 'head' },
          files: layer === 'staged' ? [localFile] : [],
          committed: branchDeletion ? { base_ref: 'main', files: [gitFile] } : undefined,
          selected_commit: commit ? { oid: commit, files: [gitFile] } : undefined,
        });
      return Response.json({
        file: localFile,
        committed_layer: layer === 'staged' ? undefined : { status: 'D' },
        sections: [{ section: layer, kind: 'unavailable', editable: false }],
      });
    }),
  );

  // Act by loading the patch and opening the context menu on its selected row.
  render(<App />);
  expect(await screen.findByText('Preview unavailable: binary')).toBeVisible();
  const tree = within(screen.getByRole('complementary', { name: 'Changes' }));
  const row = tree
    .getAllByRole('button', { name: /example\.png/ })
    .find((button) => button.getAttribute('aria-current') === 'true');
  expect(row).toBeDefined();
  if (!row) throw Error('Missing selected diff row');
  fireEvent.contextMenu(row, { button: 2 });

  // Assert copy stays available and both surfaces agree on whether the file can be opened.
  expect(await screen.findByRole('menuitem', { name: 'Copy absolute path' })).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Copy file path' })).toBeVisible();
  expect({
    header: !!screen.queryByRole('button', { name: 'Open in VS Code' }),
    row: !!screen.queryByRole('menuitem', { name: 'Open in VS Code' }),
  }).toEqual({ header: !scenario.deleted, row: !scenario.deleted });
});

// Combined paging visits each local path at its first position in the rendered tree.
it('pages combined-local changes in tree order without revisiting partially staged files', async () => {
  // Arrange raw status in an order that differs from the grouped, directories-first tree.
  const files = [
    { path: 'root.png', index: { status: 'M' }, worktree: { status: '' }, preview: 'binary' },
    { path: 'src/first.png', index: { status: 'M' }, worktree: { status: 'M' }, preview: 'binary' },
    { path: 'src/last.png', index: { status: '' }, worktree: { status: 'M' }, preview: 'binary' },
  ];
  window.history.replaceState(
    {},
    '',
    '/tasks/one/diff?root=%2Frepo&diff=src%2Ffirst.png&layer=local',
  );
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string) => {
      const url = new URL(input, 'http://localhost');
      if (url.pathname.endsWith('/changes'))
        return Response.json({ root: '/repo', branch: 'topic', git_state: {}, files });
      return Response.json({
        file: files.find((file) => file.path === url.searchParams.get('path')),
        sections: [{ section: 'unstaged', kind: 'unavailable', editable: false }],
      });
    }),
  );
  // Act by opening the combined patch and reading the visible tree order.
  render(<App />);
  const changes = within(await screen.findByRole('complementary', { name: 'Changes' }));
  const rows = await changes.findAllByRole('button', { name: /\.png/ });
  const treeOrder = [...new Set(rows.map((row) => row.getAttribute('title')))];
  // Assert directories precede root rows, and staged rows precede unstaged rows.
  expect(treeOrder).toEqual(['src/first.png', 'root.png', 'src/last.png']);
  expect(await screen.findByText('1/3')).toBeVisible();
  // Act and assert: both next steps follow that same order and stay in the combined layer.
  for (const [index, path] of treeOrder.slice(1).entries()) {
    fireEvent.click(screen.getByRole('button', { name: 'Next file' }));
    expect(await screen.findByText(`${index + 2}/3`)).toBeVisible();
    const query = new URLSearchParams(location.search);
    expect(query.get('diff')).toBe(path);
    expect(query.get('layer')).toBe('local');
  }
  expect(screen.getByRole('button', { name: 'Next file' })).toBeDisabled();
});

// Invalid explicit selectors report a cold-route error without a request.
it('rejects unknown comparison layers', async () => {
  // Arrange an unsupported comparison.
  window.history.replaceState(
    {},
    '',
    '/tasks/one/diff?root=%2Frepo&diff=first.png&layer=unknown&grant=direct',
  );
  const request = vi.fn();
  vi.stubGlobal('fetch', request);
  // Act by visiting it directly.
  render(<App />);
  // Assert no scope was silently inferred.
  expect(await screen.findByRole('alert')).toHaveTextContent('Invalid diff link');
  expect(screen.getByRole('button', { name: 'Back' })).toBeDisabled();
  expect(request).not.toHaveBeenCalled();
});

// Standalone paging keeps the requested comparison, even while looking at local files.
it('preserves the list base and count when paging between committed and local rows', async () => {
  // Arrange distinct default and requested comparison lists.
  mockComparisons('committed.png&layer=committed&base=release');
  // Act and assert: page back to the local file, then forward into the same comparison.
  expect(await screen.findByText('2/3')).toBeVisible();
  fireEvent.click(screen.getByRole('button', { name: 'Previous file' }));
  expect(await screen.findByText('1/3')).toBeVisible();
  expect(new URLSearchParams(location.search).get('base')).toBe('release');
  fireEvent.click(screen.getByRole('button', { name: 'Next file' }));
  expect(await screen.findByText('2/3')).toBeVisible();
  expect(new URLSearchParams(location.search).get('base')).toBe('release');
});

// A stale pin changes only after explicitly selecting the fallback comparison.
it('recovers a stale pin by selecting the fallback row for the same path', async () => {
  // Arrange a deleted ref whose list resolves to the default comparison.
  const request = mockComparisons('committed.png&layer=committed&base=deleted');
  // Act by waiting for the old locator to be rejected.
  expect(await screen.findByRole('alert')).toBeVisible();
  // Assert no implicit patch request uses the fallback.
  expect(request.mock.calls.some(([url]) => url.includes('/diff?'))).toBe(false);
  expect(new URLSearchParams(location.search).get('base')).toBe('deleted');
  // Act by explicitly selecting the fallback row.
  fireEvent.click(screen.getByRole('button', { name: /committed\.png/ }));
  // Assert that the URL and patch now use the explicitly chosen comparison.
  expect(await screen.findByText('Preview unavailable: binary')).toBeVisible();
  expect(new URLSearchParams(location.search).get('base')).toBe('main');
});

// Partial filtering leaves permitted rows available for review.
it('shows permitted rows beside the restricted-path notice', async () => {
  // Arrange a checkout with both permitted and excluded paths.
  mockComparisons('local.png&layer=unstaged', { restricted: true });
  // Act by opening the standalone locator.
  const sidebar = within(await screen.findByRole('complementary', { name: 'Changes' }));
  // Assert the omission notice, allowed row and its patch all appear.
  expect(await screen.findByText(/restricted paths omitted/i)).toBeVisible();
  expect(sidebar.getByRole('button', { name: /local\.png/ })).toHaveAttribute(
    'aria-current',
    'true',
  );
  expect(await screen.findByText('Preview unavailable: binary')).toBeVisible();
});

// A narrow resize starts with a clear diff and still offers a dismissible Changes overlay.
it('closes the sidebar on a narrow resize and allows reopening and dismissal', async () => {
  // Arrange a docked desktop sidebar.
  vi.stubGlobal('innerWidth', 1440);
  mockComparisons('local.png&layer=unstaged');
  expect(await screen.findByRole('complementary', { name: 'Changes' })).toBeVisible();
  // Act by crossing the breakpoint.
  vi.stubGlobal('innerWidth', 390);
  fireEvent(window, new Event('resize'));
  // Assert the docked sidebar closes and can be reopened on demand.
  expect(screen.queryByRole('complementary', { name: 'Changes' })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Show Changes' }));
  expect(screen.getByRole('complementary', { name: 'Changes' })).toBeVisible();
  // Act by opening and dismissing the file's action menu.
  const changes = within(screen.getByRole('complementary', { name: 'Changes' }));
  fireEvent.change(changes.getByRole('textbox', { name: 'Filter paths' }), {
    target: { value: 'local.png' },
  });
  const actions = await changes.findByRole('button', { name: 'File actions' });
  fireEvent.click(actions);
  await waitFor(() => expect(actions).toHaveAttribute('aria-expanded', 'true'));
  expect(await screen.findByRole('menu')).toBeInTheDocument();
  fireEvent.keyDown(actions, { key: 'Escape' });
  // Assert only the row menu closed.
  await waitFor(() => expect(actions).toHaveAttribute('aria-expanded', 'false'));
  expect(screen.getByRole('complementary', { name: 'Changes' })).toBeVisible();

  // Act by pressing Escape again with no visible popup.
  fireEvent.keyDown(actions, { key: 'Escape' });
  // Assert the Changes overlay closes.
  expect(screen.queryByRole('complementary', { name: 'Changes' })).toBeNull();
});

// An unavailable checkout offers no empty list to filter, but recovery restores the sidebar.
it('hides the empty Changes sidebar on checkout failure and restores it on refresh', async () => {
  // Arrange a checkout that is initially unreadable.
  const status = { failing: true };
  mockComparisons('local.png&layer=unstaged', status);
  // Act by waiting for the failure.
  expect(await screen.findByRole('alert')).toBeVisible();
  // Assert there is no active list or filter.
  expect(screen.queryByRole('complementary', { name: 'Changes' })).toBeNull();
  expect(screen.queryByRole('textbox', { name: 'Filter paths' })).toBeNull();
  // Act and assert: a successful refresh restores the sidebar and filter.
  status.failing = false;
  fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));
  expect(await screen.findByRole('textbox', { name: 'Filter paths' })).toBeVisible();
});

/** Opens a binary diff against a controllable Changes response. */
function mockComparisons(
  locator: string,
  status: { restricted?: boolean; failing?: boolean } = {},
) {
  const local = {
    path: 'local.png',
    index: { status: '' },
    worktree: { status: 'M' },
    preview: 'binary',
  };
  const committed = { path: 'committed.png', status: 'M', preview: 'binary' };
  const request = vi.fn(async (input: string) => {
    const url = new URL(input, 'http://localhost');
    const base = url.searchParams.get('base') === 'release' ? 'release' : 'main';
    if (url.pathname.endsWith('/changes')) {
      if (status.failing)
        return Response.json({ code: 'unavailable', error: 'checkout offline' }, { status: 404 });
      return Response.json({
        root: '/repo',
        branch: 'topic',
        git_state: {},
        files: [local],
        restricted: status.restricted,
        committed: {
          base_ref: base,
          files:
            base === 'release' ? [committed, { ...committed, path: 'extra.png' }] : [committed],
        },
      });
    }
    return Response.json({
      file: local,
      sections: [{ section: 'unstaged', kind: 'unavailable', editable: false }],
    });
  });
  vi.stubGlobal('fetch', request);
  window.history.replaceState({}, '', `/projects/one/diff?root=%2Frepo&diff=${locator}`);
  render(
    <ConfigProvider theme={{ token: { motion: false } }}>
      <App />
    </ConfigProvider>,
  );
  return request;
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.history.replaceState({}, '', '/');
});

// Narrow standalone Changes overlay deactivates DiffView find so Escape dismisses the visible overlay before the covered find bar.
it('dismisses narrow Changes overlay before an underlying covered DiffView find bar on Escape', async () => {
  // Arrange a narrow standalone textual diff viewport.
  const originalWidth = window.innerWidth;
  Object.defineProperty(window, 'innerWidth', { configurable: true, writable: true, value: 640 });
  const file = {
    path: 'app.ts',
    index: { status: '' },
    worktree: { status: 'M' },
    preview: 'text',
  };
  window.history.replaceState({}, '', '/projects/one/diff?root=%2Frepo&diff=app.ts');
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string) => {
      if (new URL(input, location.origin).pathname.endsWith('/changes')) {
        return Response.json({ root: '/repo', branch: 'main', files: [file] });
      }
      return Response.json({
        file,
        sections: [
          {
            section: 'unstaged',
            kind: 'text',
            editable: false,
            old_name: 'app.ts',
            new_name: 'app.ts',
            old_content: 'alpha\n',
            new_content: 'alpha beta\n',
          },
        ],
      });
    }),
  );

  try {
    render(
      <ConfigProvider theme={{ token: { motion: false } }}>
        <App />
      </ConfigProvider>,
    );
    const findBtn = await screen.findByRole('button', { name: 'Find in diff' });

    // Act 1: open Find, enter a query, then open the narrow Changes overlay covering the diff.
    fireEvent.click(findBtn);
    const bar = await screen.findByRole('search', { name: 'Find in diff' });
    const findInput = within(bar).getByRole('textbox', { name: 'Find in diff' });
    fireEvent.change(findInput, { target: { value: 'alpha' } });
    expect(within(bar).getByRole('status')).toHaveTextContent('1 / 2');

    fireEvent.click(screen.getByRole('button', { name: 'Show Changes' }));
    expect(await screen.findByRole('button', { name: 'Dismiss Changes' })).toBeVisible();

    // Assert covered diff is inert and focus moved into the drawer's Filter paths input.
    const diffSection = document.querySelector<HTMLElement>('section.sf-diff');
    expect(diffSection).toHaveAttribute('inert');
    const filterInput = screen.getByRole('textbox', { name: 'Filter paths' });
    expect(filterInput).toHaveFocus();

    // Act 2: Escape during IME composition in Filter paths must not dismiss the drawer or Find.
    fireEvent(
      filterInput,
      new KeyboardEvent('keydown', { key: 'Escape', isComposing: true, bubbles: true }),
    );
    expect(screen.getByRole('button', { name: 'Dismiss Changes' })).toBeVisible();

    // Act 3: ordinary Escape from the drawer dismisses Changes first, leaving Find open with its query intact.
    fireEvent.keyDown(filterInput, { key: 'Escape' });
    expect(screen.queryByRole('button', { name: 'Dismiss Changes' })).toBeNull();
    expect(diffSection).not.toHaveAttribute('inert');
    expect(screen.getByRole('search', { name: 'Find in diff' })).toBeVisible();
    expect(within(bar).getByRole('textbox', { name: 'Find in diff' })).toHaveValue('alpha');

    // Act 4: composing Escape inside the Find input does not dismiss Find; ordinary Escape closes Find.
    fireEvent(
      findInput,
      new KeyboardEvent('keydown', { key: 'Escape', isComposing: true, bubbles: true }),
    );
    expect(screen.getByRole('search', { name: 'Find in diff' })).toBeVisible();
    fireEvent.keyDown(findInput, { key: 'Escape' });
    expect(screen.queryByRole('search', { name: 'Find in diff' })).toBeNull();
  } finally {
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      writable: true,
      value: originalWidth,
    });
  }
});
