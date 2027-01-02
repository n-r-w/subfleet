import { redo, undo } from '@codemirror/commands';
import { EditorView } from '@codemirror/view';
import {
  defaultScheduler,
  notifyManager,
  QueryClient,
  QueryClientProvider,
} from '@tanstack/react-query';
import {
  act,
  fireEvent,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import { App, ConfigProvider } from 'antd';
import { createMemoryRouter, RouterProvider, useLocation, useNavigate } from 'react-router';
import { afterEach, expect, it, vi } from 'vitest';
import { DirtyGuardProvider } from '../../state/DirtyGuardContext';
import {
  NavigationHistoryProvider,
  useNavigationHistory,
} from '../../state/NavigationHistoryContext';
import { LiveWorkspaceProvider, useLiveWorkspace } from '../../state/useLiveWorkspace';
import { stubElementWidth } from '../../test/layout';
import { NavigationRouter } from '../../test/NavigationRouter';
import * as textFormat from '../codeeditor/textFormat';
import { FindShortcutProvider } from '../find/FindShortcutContext';
import { FileViewer } from './FileViewer';
import viewerStyles from './FileViewer.module.css';
import {
  attribution,
  file,
  fileRequests,
  openViewer,
  pendingResponse,
  toggle,
} from './FileViewer.testHelpers';
import { FileViewerPage } from './FileViewerPage';

afterEach(() => {
  window.localStorage.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

/** Replaces the entire CodeMirror document inside the currently mounted textbox via a real transaction. */
function replaceSourceDocument(nextText: string) {
  const textbox = screen.getByRole('textbox');
  const view = EditorView.findFromDOM(textbox);
  if (!view) throw new Error('Expected mounted CodeMirror EditorView');
  act(() => {
    view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: nextText } });
  });
}

/** Exercise preference replacement through the same provider as the standalone viewer. */
function Standalone() {
  const history = useNavigationHistory();
  const location = useLocation();
  const navigate = useNavigate();
  return (
    <>
      <button
        type="button"
        onClick={() =>
          void navigate(location, {
            replace: true,
            state: history.buildPreferenceReplaceState(location),
          })
        }
      >
        Replace
      </button>
      <FileViewerPage />
    </>
  );
}

/** Render a standalone data router with a fresh tab mirror. */
function standalone(markdown = false, deferred?: Promise<Response>) {
  const storage = window.sessionStorage;
  storage.clear();
  let lookup: AbortSignal | null | undefined;
  let calls = 0;
  vi.stubGlobal(
    'EventSource',
    class {
      addEventListener() {}
      removeEventListener() {}
      close() {}
    },
  );
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    if (url.includes('/file-availability?'))
      return Response.json({ available: ['file', 'other'], expired: [] });
    if (url.endsWith('/code/definition')) {
      lookup = init?.signal;
      if (++calls === 2) return new Promise<Response>(() => {});
      return Response.json({
        status: 'ok',
        locations: [
          {
            token: 'other',
            same_file: calls === 1,
            path: '/repo/other.ts',
            display_path: 'other.ts',
            line: 0,
            character: 6,
            end_line: 0,
            end_character: 7,
            read_only: false,
          },
        ],
      });
    }
    if (url.endsWith('/files/file'))
      return (
        deferred ??
        Response.json(
          markdown
            ? {
                ...file,
                preview_kind: 'markdown',
                name: 'file.md',
                path: '/repo/file.md',
                text: '# Title\n[line](#L2) [self](file.md) [other](other.ts)',
                file_links: [
                  { raw_target: 'file.md', token: 'file' },
                  { raw_target: 'other.ts', token: 'other' },
                ],
              }
            : file,
        )
      );
    if (url.endsWith('/files/other'))
      return Response.json({ ...file, token: 'other', name: 'other.ts', path: '/repo/other.ts' });
    return Response.json({ status: 'not_in_repository' });
  });
  const router = createMemoryRouter(
    [
      {
        path: '/files/:token',
        element: (
          <NavigationHistoryProvider getBrowserBounds={() => ({})}>
            <DirtyGuardProvider>
              <FindShortcutProvider>
                <Standalone />
              </FindShortcutProvider>
            </DirtyGuardProvider>
          </NavigationHistoryProvider>
        ),
      },
    ],
    {
      initialEntries: [
        {
          pathname: '/files/file',
          search: '?base=repo',
          state: {
            nav: {
              visitId: 'first',
              reveal: deferred ? { kind: 'lines', lineStart: 2 } : undefined,
            },
          },
        },
      ],
    },
  );
  const mount = () =>
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ConfigProvider theme={{ token: { motion: false } }}>
          <App>
            <RouterProvider router={router} />
          </App>
        </ConfigProvider>
      </QueryClientProvider>,
    );
  const view = mount();
  return {
    router,
    remount: () => {
      view.unmount();
      mount();
    },
    lookup: () => lookup,
  };
}

/** Line visits retain the draft and both surfaces' independent reading positions. */
it('restores standalone Markdown visits and live undo across POP', async () => {
  // Arrange
  const { router } = standalone(true);
  const link = await screen.findByRole('link', { name: 'line' });
  expect(screen.getByRole('button', { name: 'Back' })).toBeDisabled();
  expect(screen.getByRole('button', { name: 'Forward' })).toBeDisabled();
  const body = link.closest(`.${viewerStyles.body}`) as HTMLElement;
  body.scrollTop = 42;
  // Act
  fireEvent.click(link);
  const view = EditorView.findFromDOM(await screen.findByRole('textbox'));
  if (!view) throw Error();
  act(() =>
    view.dispatch({ changes: { from: 2, insert: 'Draft ' }, selection: { anchor: 3, head: 6 } }),
  );
  view.scrollDOM.scrollTop = 91;
  view.scrollDOM.scrollLeft = 15;
  expect(router.state.location.hash).toBe('#L2');
  // Act
  fireEvent.click(screen.getByRole('button', { name: 'Back' }));
  // Assert
  await waitFor(() => expect(screen.getByRole('heading', { name: 'Draft Title' })).toBeVisible());
  expect(body.scrollTop).toBe(42);
  // Act
  view.scrollDOM.scrollTop = 0;
  fireEvent.click(screen.getByRole('button', { name: 'Forward' }));
  await screen.findByRole('textbox');
  // Assert
  expect(EditorView.findFromDOM(screen.getByRole('textbox'))).toBe(view);
  expect(view.scrollDOM.scrollTop).toBe(91);
  expect(view.state.selection.main).toMatchObject({ anchor: 3, head: 6 });
  act(() => {
    undo(view);
  });
  expect(view.state.doc.toString()).toMatch(/^# Title/);
  act(() => {
    redo(view);
  });
  expect(view.state.doc.toString()).toMatch(/^# Draft/);
  // Act: same-file link bypasses the guard, nested link does not.
  await act(() => router.navigate(-1));
  fireEvent.click(await screen.findByRole('link', { name: 'self' }));
  await waitFor(() => expect(screen.getByRole('button', { name: 'Back' })).toBeEnabled());
  fireEvent.click(await screen.findByRole('link', { name: 'other' }));
  // Assert
  const dialog = await screen.findByRole('dialog');
  expect(router.state.location.pathname).toBe('/files/file');
  fireEvent.click(within(dialog).getByRole('button', { name: 'Discard' }));
  await waitFor(() => expect(router.state.location.pathname).toBe('/files/other'));
});
// A fresh viewer restores the saved selection rather than replaying the original line locator.
it('restores a standalone raw viewport after pagehide and remount', async () => {
  // Arrange
  const { remount } = standalone(true);
  fireEvent.click(await screen.findByRole('link', { name: 'line' }));
  const editor = EditorView.findFromDOM(await screen.findByRole('textbox'));
  if (!editor) throw Error('Missing editor');
  act(() => editor.dispatch({ selection: { anchor: 3, head: 6 } }));
  editor.scrollDOM.scrollTop = 91;
  // Act
  window.dispatchEvent(new Event('pagehide'));
  remount();
  // Assert
  const restored = EditorView.findFromDOM(await screen.findByRole('textbox'));
  await waitFor(() => expect(restored?.state.selection.main).toMatchObject({ anchor: 3, head: 6 }));
  expect(restored?.scrollDOM.scrollTop).toBe(91);
});

/** Replacing preferences cannot discard or repeat an arrival locator. */
it('applies standalone reveal once after delayed readiness', async () => {
  // Arrange
  const pending = pendingResponse();
  const { router } = standalone(false, pending.promise);
  // Act
  fireEvent.click(screen.getByText('Replace'));
  pending.resolve(Response.json({ ...file, text: 'one\ntwo' }));
  const view = EditorView.findFromDOM(await screen.findByRole('textbox'));
  // Assert
  await waitFor(() => expect(view?.state.selection.main).toMatchObject({ anchor: 4, head: 7 }));
  // Act
  act(() => view?.dispatch({ selection: { anchor: 1 } }));
  fireEvent.click(screen.getByText('Replace'));
  // Assert
  await waitFor(() => expect(router.state.location.state.nav.reveal).toBeUndefined());
  expect(view?.state.selection.main.head).toBe(1);
});

/** Symbol jumps use the same verified history as file links. */
it('pushes standalone symbols, aborts on POP and closes to the origin', async () => {
  // Arrange
  const { router, lookup } = standalone();
  const view = EditorView.findFromDOM(await screen.findByRole('textbox'));
  if (!view) throw Error();
  vi.spyOn(view, 'posAndSideAtCoords').mockReturnValue({ pos: 2, assoc: -1 });
  const jump = () =>
    fireEvent.click(view.contentDOM.firstElementChild as HTMLElement, { ctrlKey: true });
  act(() => view.dispatch({ selection: { anchor: 9 } }));
  view.scrollDOM.scrollTop = 3200;
  view.scrollDOM.scrollLeft = 40;
  // Act
  jump();
  await waitFor(() => expect(screen.getByRole('button', { name: 'Back' })).toBeEnabled());
  // Assert
  expect(router.state.location.state.nav.visitId).not.toBe('first');
  expect(router.state.location.pathname).toBe('/files/file');
  expect(view.state.selection.main).toMatchObject({ anchor: 6, head: 7 });
  // Act
  fireEvent.keyDown(view.contentDOM, { key: 'Escape' });
  expect(router.state.location.state.nav.visitId).not.toBe('first');
  fireEvent.keyDown(document.body, { key: 'Escape' });
  await waitFor(() => expect(router.state.location.state.nav.visitId).toBe('first'));
  expect(view.state.selection.main).toMatchObject({ anchor: 0, head: 5 });
  // Simulate CodeMirror adjusting its estimated line heights before the next measure.
  view.scrollDOM.scrollTop = 4756;
  view.scrollDOM.scrollLeft = 0;
  await waitFor(() => expect(view.scrollDOM.scrollTop).toBe(3200));
  expect(view.scrollDOM.scrollLeft).toBe(40);
  await act(() => router.navigate(1));
  jump();
  expect(lookup()?.aborted).toBe(false);
  await act(() => router.navigate(-1));
  // Assert
  await waitFor(() => expect(lookup()?.aborted).toBe(true));
  // A manual scroll wins over pending measurements.
  fireEvent.wheel(view.scrollDOM);
  view.scrollDOM.scrollTop = 200;
  await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  expect(view.scrollDOM.scrollTop).toBe(200);
  // Act
  await act(() => router.navigate(1));
  act(() => view.dispatch({ changes: { from: view.state.doc.length, insert: '!' } }));
  jump();
  fireEvent.click(await screen.findByRole('button', { name: 'Cancel' }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  // An ordinary departure after a cancelled jump must capture the moved caret.
  act(() =>
    view.dispatch({
      changes: { from: view.state.doc.length - 1, to: view.state.doc.length },
      selection: { anchor: 9 },
    }),
  );
  await act(() => router.navigate(-1));
  await act(() => router.navigate(1));
  expect(view.state.selection.main).toMatchObject({ anchor: 9, head: 9 });
  jump();
  // Assert the destination header is ready to close the nested file.
  await waitFor(() => {
    expect(router.state.location.pathname).toBe('/files/other');
    expect(screen.getByRole('button', { name: 'Close' })).toBeEnabled();
  });
  // Act and assert: Close returns directly to the original visit.
  fireEvent.click(screen.getByRole('button', { name: 'Close' }));
  await waitFor(() => expect(router.state.location.state.nav.visitId).toBe('first'));
});

/** Asserts that an Ant Design button exposes its disabled pending state and loading spinner semantically. */
function expectPendingButton(button: HTMLElement) {
  expect(button).toBeInTheDocument();
  expect(button).toBeDisabled();
  expect(within(button).getByRole('img', { name: 'loading' })).toBeInTheDocument();
}

// Touch selection arms the viewer action without replacing the editor selection.
it('searches only the last tapped identifier and clears it on punctuation', async () => {
  // Arrange a coarse pointer and two identifiers in the same expression.
  const media = window.matchMedia.bind(window);
  vi.spyOn(window, 'matchMedia').mockImplementation((query) =>
    query === '(any-pointer: coarse)'
      ? Object.defineProperty(media(query), 'matches', { value: true })
      : media(query),
  );
  const request = fileRequests(
    () => Response.json({ status: 'available' }),
    () => Response.json(attribution),
    () => Response.json({ ...file, text: 'client.event()' }),
  );
  openViewer();
  const editor = await screen.findByRole('textbox');
  const view = EditorView.findFromDOM(editor);
  if (!view) throw Error();
  const hit = vi.spyOn(view, 'posAndSideAtCoords');
  vi.spyOn(view, 'coordsForChar').mockReturnValue(null);
  const button = screen.getByRole('button', { name: 'Find References' });
  function tap(pos: number) {
    hit.mockReturnValue({ pos, assoc: 1 });
    const line = editor.firstElementChild;
    if (!line) throw Error();
    fireEvent.pointerDown(line, { pointerType: 'touch' });
    fireEvent.click(line);
  }
  // Act and assert: tapping punctuation clears a previous target.
  expect(button).toBeDisabled();
  tap(1);
  expect(button).toBeEnabled();
  tap(6);
  expect(button).toBeDisabled();
  // Act on another identifier without selecting the entire word.
  tap(9);
  expect(view.state.selection.main.empty).toBe(true);
  expect(view.state.selection.main.head).toBe(9);
  request.mockResolvedValueOnce(Response.json({ status: 'ok', locations: [], truncated: false }));
  fireEvent.click(button);
  // Assert the navigation request uses the identifier start rather than the caret.
  const lookup = request.mock.calls.find(([url]) => url.endsWith('/code/references'));
  expect(JSON.parse(String(lookup?.[1]?.body))).toMatchObject({ line: 0, character: 7 });
  expect(await screen.findByRole('dialog', { name: 'References' })).toBeVisible();
});
/** Source is delivered immediately and a settled availability probe cannot duplicate early activation. */
it.each(['available', 'transient failure'])(
  'waits for pending availability to settle as %s',
  async (outcome) => {
    // Arrange an inspection with a pending initial Git probe.
    const pending = pendingResponse();
    const blame = vi.fn(() => Response.json(attribution));
    fileRequests(async () => (await pending.promise).clone(), blame);
    openViewer();
    const button = await toggle();
    expect(screen.getByRole('textbox')).toHaveTextContent('const x = 1;');
    // Act by activating before the probe resolves.
    fireEvent.click(button);
    // Assert immediate intent without starting attribution early.
    expect(button).toHaveAttribute('aria-pressed', 'true');
    expect(blame).not.toHaveBeenCalled();
    // Assert the pending spinner is initially hidden and eventually appears in the original slot.
    expect(button).not.toHaveAttribute('aria-busy');
    await waitFor(() => expect(button).toHaveAttribute('aria-busy', 'true'));
    // Act by settling the initial availability check.
    await act(() =>
      pending.resolve(
        outcome === 'available'
          ? Response.json({ status: 'available', head_oid: 'head' })
          : Response.json({ code: 'timeout', error: 'Availability timed out' }, { status: 504 }),
      ),
    );

    // Assert the source is attributed once.
    expect(await screen.findByText('Uncommitted')).toBeVisible();
    expect(blame).toHaveBeenCalledOnce();
  },
);

/** An authoritative blame denial hides source while the owning inspection is still pending. */
it('suppresses content before a permission reinspection finishes', async () => {
  // Arrange a readable grant and a pending reinspection.
  const reinspection = pendingResponse();
  const inspect = vi
    .fn<() => Response | Promise<Response>>()
    .mockReturnValueOnce(Response.json(file))
    .mockReturnValue(reinspection.promise);
  fileRequests(
    () => Response.json({ status: 'available' }),
    () =>
      Response.json({ code: 'permission_denied', error: 'Access denied by host' }, { status: 403 }),
    inspect,
  );
  openViewer();
  // Act by initiating blame for a now-denied file.
  fireEvent.click(await toggle());
  await waitFor(() => expect(inspect).toHaveBeenCalledTimes(2));
  // Assert the old document and its actions have disappeared before inspection returns.
  expect(screen.queryByText('const x = 1;')).not.toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Git blame' })).not.toBeInTheDocument();
  // Act by completing inspection with an authoritative access denial.
  await act(() =>
    reinspection.resolve(
      Response.json({ code: 'permission_denied', error: 'Access denied by host' }, { status: 403 }),
    ),
  );
  // Assert the inspection diagnostic replaces the hidden content.
  expect(await screen.findByText('Access denied by host')).toBeVisible();
});

/** Lost denial bodies still hide source and actions on either route before reinspection, without looping if the file stays readable. */
it.each([
  { status: 403, route: 'probe' },
  { status: 404, route: 'blame' },
])(
  'suppresses content after a bodyless $status from $route and bounds recovery',
  async ({ status, route }) => {
    // Arrange an inspection and a denial whose headers arrive but whose body cannot be read.
    const denial = pendingResponse();
    const reinspection = pendingResponse();
    const inspect = vi
      .fn<() => Response | Promise<Response>>(() => Response.json(file))
      .mockResolvedValueOnce(Response.json(file))
      .mockReturnValueOnce(reinspection.promise);
    let allowBlame = false;
    const probe = vi
      .fn<() => Response | Promise<Response>>(() =>
        route !== 'probe' || allowBlame
          ? Response.json({ status: 'available' })
          : new Response(null, { status }),
      )
      .mockReturnValueOnce(
        route === 'probe' ? denial.promise : Response.json({ status: 'available' }),
      );
    const blame = vi.fn<() => Response | Promise<Response>>(() =>
      allowBlame ? Response.json(attribution) : new Response(null, { status }),
    );
    if (route === 'blame') blame.mockReturnValueOnce(denial.promise);
    fileRequests(probe, blame, inspect);
    openViewer();
    const button = await toggle();
    expect(screen.getByRole('textbox')).toHaveTextContent('const x = 1;');

    // Act by delivering the denial on the chosen route.
    if (route === 'blame') fireEvent.click(button);
    const response = new Response(null, { status });
    vi.spyOn(response, 'text').mockRejectedValue(new Error('Body interrupted'));
    await act(() => denial.resolve(response));

    // Assert access is gated while reinspection is still pending.
    await waitFor(() => expect(inspect).toHaveBeenCalledTimes(2));
    expect(screen.queryByText('const x = 1;')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Git blame' })).not.toBeInTheDocument();

    // Act by letting reinspection succeed with the exact same snapshot while the route stays denied.
    // Deliver query notifications within act rather than waiting on a wall-clock delay.
    notifyManager.setScheduler(queueMicrotask);
    try {
      await act(async () => reinspection.resolve(Response.json(file)));
      expect(screen.getByRole('textbox')).toHaveTextContent('const x = 1;');

      // Assert the denied route was not automatically retried after reinspection.
      const deniedRead = route === 'probe' ? probe : blame;
      expect(inspect).toHaveBeenCalledTimes(2);
      expect(deniedRead).toHaveBeenCalledOnce();
      const retry =
        route === 'probe'
          ? await toggle()
          : within(screen.getByRole('alert')).getByRole('button', { name: 'Retry' });

      // Act by allowing access and explicitly retrying through the appropriate control.
      allowBlame = true;
      fireEvent.click(retry);

      // Assert recovery succeeds with one additional read of the denied route and no reinspection.
      expect(await screen.findByText('Uncommitted')).toBeVisible();
      expect(deniedRead).toHaveBeenCalledTimes(2);
      expect(inspect).toHaveBeenCalledTimes(2);
    } finally {
      notifyManager.setScheduler(defaultScheduler);
    }
  },
);

/** A compatibility failure leaves source readable and offers explicit, not automatic, retry. */
it('shows the full blame diagnostic and retries without reinspecting the file', async () => {
  // Arrange incompatible attribution on the first attempt.
  const diagnostic = 'Git normalized a source row\nSource lines do not match';
  const inspect = vi.fn(() => Response.json(file));
  const blame = vi
    .fn(() => Response.json(attribution))
    .mockReturnValueOnce(
      Response.json({ code: 'incompatible_content', error: diagnostic }, { status: 422 }),
    );
  fileRequests(() => Response.json({ status: 'available' }), blame, inspect);
  openViewer();
  // Act by requesting attribution.
  fireEvent.click(await toggle());
  // Assert the failure is actionable.
  const alert = within(await screen.findByRole('alert'));
  expect(alert.getByRole('button', { name: 'Retry' })).toBeVisible();
  // Act by opening the details.
  fireEvent.click(alert.getByRole('button', { name: 'Details' }));
  // Assert the complete diagnostic and continued access to the source.
  expect(alert.getByText(diagnostic, { normalizer: (text) => text })).toBeVisible();
  expect(screen.getByRole('textbox')).toHaveTextContent('const x = 1;');
  expect(blame).toHaveBeenCalledOnce();
  // Act by retrying explicitly.
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
  // Assert blame, not document inspection, was retried.
  expect(await screen.findByText('Uncommitted')).toBeVisible();
  expect(inspect).toHaveBeenCalledOnce();
  expect(blame).toHaveBeenCalledTimes(2);
});

/** Snapshot reconciliation suppresses mismatched attribution until the new source arrives. */
it('reinspects after a hash mismatch and attributes the matching source', async () => {
  // Arrange an inspection that became obsolete before blame started.
  const latest = pendingResponse();
  const inspect = vi
    .fn<() => Response | Promise<Response>>()
    .mockReturnValueOnce(Response.json(file))
    .mockReturnValue(latest.promise);
  const blame = vi.fn(() => Response.json({ ...attribution, content_hash: 'second' }));
  fileRequests(() => Response.json({ status: 'available', head_oid: 'head' }), blame, inspect);
  openViewer();
  // Act by triggering blame for the older inspection.
  fireEvent.click(await toggle());
  await waitFor(() => expect(inspect).toHaveBeenCalledTimes(2));
  // Assert newer attribution has not been painted over stale bytes.
  expect(screen.queryByText('Uncommitted')).not.toBeInTheDocument();
  // Act by completing inspection with the matching bytes.
  await act(() =>
    latest.resolve(Response.json({ ...file, text: 'const x = 2;', content_hash: 'second' })),
  );
  // Assert the viewer computes attribution against the new snapshot key.
  expect(await screen.findByText('Uncommitted')).toBeVisible();
  expect(screen.getByRole('textbox')).toHaveTextContent('const x = 2;');
  expect(blame).toHaveBeenCalledTimes(2);
});

/** A matching hash is insufficient if attribution would point at different source rows. */
it('rejects a line-count mismatch without reloading source', async () => {
  // Arrange a blame response with the matching hash but the wrong row count.
  const inspect = vi.fn(() => Response.json(file));
  fileRequests(
    () => Response.json({ status: 'available', head_oid: 'head' }),
    () => Response.json({ ...attribution, line_count: 2 }),
    inspect,
  );
  openViewer();
  // Act by enabling attribution.
  fireEvent.click(await toggle());
  // Assert inconsistent attribution is rejected rather than being aligned against the file.
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(screen.queryByText('Uncommitted')).not.toBeInTheDocument();
  expect(inspect).toHaveBeenCalledOnce();
});

/** A missing file retains its last readable source and explains why blame stopped. */
it('retains stale source after blame reports a missing file', async () => {
  // Arrange a file that disappeared after inspection.
  const missing = () =>
    Response.json({ code: 'file_not_found', error: 'File disappeared' }, { status: 404 });
  const inspect = vi.fn(missing).mockReturnValueOnce(Response.json(file));
  fileRequests(() => Response.json({ status: 'available', head_oid: 'head' }), missing, inspect);
  openViewer();
  // Act by requesting attribution.
  fireEvent.click(await toggle());
  await screen.findByRole('alert');
  const disabled = await toggle();
  // Act by focusing the disabled control.
  fireEvent.focus(disabled);
  // Assert the stale source stays visible but the blame toggle explains why it cannot run.
  expect(disabled).toHaveAttribute('aria-disabled', 'true');
  expect(await screen.findByRole('tooltip')).toHaveTextContent('File is out of date');
  const source = screen.getByRole('textbox');
  expect(source).toHaveTextContent('const x = 1;');
  expect(inspect).toHaveBeenCalledTimes(2);

  // Act and assert: the stale source stays in the tab order for read-only commands.
  expect(source.tabIndex).toBe(0);
  act(() => source.focus());
  expect(source).toHaveFocus();
  fireEvent.keyDown(source, { key: 'ContextMenu' });
  expect(await screen.findByRole('menuitem', { name: /Select all/ })).toBeInTheDocument();
  expect(screen.queryByRole('menuitem', { name: /Cut|Paste/ })).toBeNull();
});

/** A temporarily missing file can return with the same snapshot and still needs an actionable error. */
it('offers retry when a missing file reappears with the same snapshot', async () => {
  // Arrange an attribution read during a brief replacement of the file.
  const inspect = vi.fn(() => Response.json(file));
  const blame = vi
    .fn(() => Response.json(attribution))
    .mockReturnValueOnce(
      Response.json({ code: 'file_not_found', error: 'File disappeared' }, { status: 404 }),
    );
  fileRequests(() => Response.json({ status: 'available', head_oid: 'head' }), blame, inspect);
  openViewer();

  // Act by requesting attribution and letting the follow-up inspection find the same file.
  fireEvent.click(await toggle());

  // Assert the viewer surfaces the failure rather than automatically retrying or silently giving up.
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(await toggle()).toHaveAttribute('aria-pressed', 'true');
  expect(inspect).toHaveBeenCalledTimes(2);
  expect(blame).toHaveBeenCalledOnce();

  // Act by opening the diagnostic details.
  fireEvent.click(screen.getByRole('button', { name: 'Details' }));
  // Assert the original diagnostic is available.
  expect(screen.getByText('File disappeared')).toBeVisible();

  // Act by retrying attribution.
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
  // Assert Retry reads attribution on the same inspected snapshot.
  expect(await screen.findByText('Uncommitted')).toBeVisible();
  expect(blame).toHaveBeenCalledTimes(2);
  expect(inspect).toHaveBeenCalledTimes(2);
});

/** Repeated incompatible hashes stop at the retry limit without poisoning the source. */
it('stops automatic reconciliation after two unchanged inspections', async () => {
  // Arrange source and attribution that persistently disagree about their snapshot.
  const inspect = vi.fn(() => Response.json(file));
  const blame = vi.fn(() => Response.json({ ...attribution, content_hash: 'second' }));
  fileRequests(() => Response.json({ status: 'available', head_oid: 'head' }), blame, inspect);
  openViewer();
  // Act by enabling attribution.
  fireEvent.click(await toggle());
  // Assert recovery stops at an actionable error while keeping the source readable.
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(screen.getByRole('textbox')).toHaveTextContent('const x = 1;');
  expect(screen.queryByText('Uncommitted')).not.toBeInTheDocument();
  expect(inspect).toHaveBeenCalledTimes(3);
  expect(blame).toHaveBeenCalledOnce();
});

/** Only files below the project root use relative titles. */
it.each([
  ['/repo/src/file.ts', 'src/file.ts'],
  ['/repo-other/tmp/file.ts', '/repo-other/tmp/file.ts'],
])('displays the viewer path for %s', async (path, title) => {
  // Arrange
  stubElementWidth('sf-viewer-header', 1200, 36);
  fileRequests(
    () => Response.json({ status: 'unavailable' }),
    () => Response.json(attribution),
    () => Response.json({ ...file, path }),
  );
  // Act
  openViewer();
  // Assert
  expect((await screen.findByTitle(path)).textContent).toBe(title);
});

/** Narrow headers move secondary file tools into More actions while preserving disabled blame reasons. */
it('collapses secondary file tools into More actions on narrow widths and preserves disabled blame reason', async () => {
  // Arrange an ultra-narrow 290px viewer where Git blame is unavailable for an untracked file.
  stubElementWidth('sf-viewer-header', 290, 36);
  fileRequests(
    () => Response.json({ status: 'untracked' }),
    () => Response.json(attribution),
  );
  openViewer();
  expect(await screen.findByRole('textbox')).toHaveTextContent('const x = 1;');

  // Assert secondary tools left the bar and More actions is visible.
  expect(screen.queryByRole('button', { name: 'Word wrap' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Git blame' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Copy file contents' })).toBeNull();
  const more = screen.getByRole('button', { name: 'More actions' });

  // Act by opening the overflow menu.
  fireEvent.click(more);

  // Assert disabled Git blame carries its reason inline and Word wrap/Download/Copy are available.
  const blameItem = await screen.findByRole('menuitem', { name: /Git blame/i });
  await waitFor(() => {
    expect(blameItem).toHaveAttribute('aria-disabled', 'true');
    expect(screen.getByRole('menuitem', { name: 'Disable word wrap' })).toBeVisible();
    expect(screen.getByRole('menuitem', { name: 'Copy file contents' })).toBeVisible();
  });
  expect(blameItem).toHaveTextContent('File is not tracked by Git');
  expect(screen.getByRole('menuitem', { name: 'Download' })).toBeVisible();

  // Act by disabling word wrap through the overflow menu.
  fireEvent.click(screen.getByRole('menuitem', { name: 'Disable word wrap' }));

  // Assert soft wrapping disabled in place and reopening the menu offers Enable word wrap.
  await waitFor(() => expect(screen.getByRole('textbox')).not.toHaveClass('cm-lineWrapping'));
  fireEvent.click(more);
  await waitFor(() => {
    expect(screen.getByRole('menuitem', { name: 'Enable word wrap' })).toBeVisible();
  });
});

/** Plain text files without Preview | Raw stay inline at moderate pane widths. */
it('keeps plain text tools inline at 480px without an overflow trigger', async () => {
  // Arrange a plain text viewer at 480px where all actions fit without Preview | Raw.
  stubElementWidth('sf-viewer-header', 480, 36);
  fileRequests(
    () => Response.json({ status: 'available' }),
    () => Response.json(attribution),
  );
  openViewer();
  expect(await screen.findByRole('textbox')).toHaveTextContent('const x = 1;');

  // Assert plain text keeps every action inline without an overflow trigger.
  expect(screen.getByRole('button', { name: 'Word wrap' })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Git blame' })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Copy file contents' })).toBeVisible();
  expect(screen.getByRole('link', { name: 'Download' })).toBeVisible();
  expect(screen.queryByRole('button', { name: 'More actions' })).toBeNull();
});

/** Markdown files with Preview | Raw fold lower-priority utilities before Copy and Git blame. */
it('folds only lower-priority markdown actions into More actions at intermediate widths', async () => {
  // Arrange a markdown viewer at 505px where Preview | Raw and pinned Find in file consume extra header width.
  stubElementWidth('sf-viewer-header', 505, 36);
  fileRequests(
    () => Response.json({ status: 'available' }),
    () => Response.json(attribution),
    () =>
      Response.json({
        ...file,
        name: 'AGENTS.md',
        path: '/repo/AGENTS.md',
        preview_kind: 'markdown',
        text: '# Rules',
      }),
  );
  openViewer();
  expect(await screen.findByRole('heading', { name: 'Rules' })).toBeVisible();

  // Assert Find in file, Preview | Raw, Copy, and Git blame stay inline while Download and Open in new tab overflow.
  expect(screen.getByRole('button', { name: 'Find in file' })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Copy file contents' })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Git blame' })).toBeVisible();
  expect(screen.queryByRole('link', { name: 'Download' })).toBeNull();
  expect(screen.queryByRole('link', { name: 'Open in new tab' })).toBeNull();

  // Act by opening the overflow menu.
  fireEvent.click(screen.getByRole('button', { name: 'More actions' }));

  // Assert only overflowed actions appear in the menu without duplicating inline tools.
  const downloadItem = await screen.findByRole('menuitem', { name: 'Download' });
  await waitFor(() => {
    expect(downloadItem).toBeVisible();
    expect(screen.getByRole('menuitem', { name: 'Open in new tab' })).toBeVisible();
  });
  expect(screen.queryByRole('menuitem', { name: 'Copy file contents' })).toBeNull();
});

/** Direct editing shows dirty controls, pauses active Git blame, saves via PUT, and resumes blame on clean. */
it('edits source directly, pauses active blame while dirty, saves via PUT, and resumes blame', async () => {
  // Arrange a tracked source file with PUT save support.
  const saveBodies: { content: string; expected_hash: string }[] = [];
  let currentHash = 'first';
  let currentText = 'const x = 1;';
  const request = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.endsWith('/blame/status'))
      return Response.json({ status: 'available', head_oid: 'head' });
    if (url.endsWith('/blame'))
      return Response.json({ ...attribution, content_hash: currentHash, line_count: 1 });
    if (url.endsWith('/files/file') && init?.method === 'PUT') {
      const body = JSON.parse(String(init.body)) as { content: string; expected_hash: string };
      saveBodies.push(body);
      currentText = body.content;
      currentHash = 'second';
      return Response.json({
        ...file,
        text: currentText,
        content_hash: currentHash,
        size: currentText.length,
      });
    }
    if (url.endsWith('/files/file'))
      return Response.json({ ...file, text: currentText, content_hash: currentHash });
    throw new Error(`Unexpected request: ${url}`);
  });
  vi.stubGlobal('fetch', request);
  openViewer();
  const textbox = await screen.findByRole('textbox');
  expect(textbox).toHaveTextContent('const x = 1;');

  // Act: enable Git blame, then edit text inside the CM6 surface.
  fireEvent.click(await toggle());
  expect(await screen.findByText('Uncommitted')).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();

  // Dispatch an edit through the CM6 DOM input.
  const line = textbox.querySelector('.cm-line');
  if (!line) throw new Error('Expected CM6 line element');
  act(() => {
    line.textContent = 'const x = 42;';
  });
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeVisible());

  // Assert blame paused with inline notice while dirty.
  expect(screen.getByText(/Git blame paused while editing/)).toBeVisible();
  expect(screen.queryByText('Uncommitted')).toBeNull();

  // Act: click Save and verify PUT payload and resumed blame on new content_hash.
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  await waitFor(() =>
    expect(saveBodies).toEqual([{ content: 'const x = 42;', expected_hash: 'first' }]),
  );
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Save' })).toBeNull());
  expect(await screen.findByText('Uncommitted')).toBeVisible();
});

/** 409 save conflict preserves local edits, disables header Save, updates paused blame copy, and retries against conflict.current_hash. */
it('handles 409 conflict with Reload or Overwrite using conflict.current_hash', async () => {
  // Arrange a file with active Git blame whose first PUT returns 409 conflict and second PUT succeeds against current_hash.
  const saveCalls: { content: string; expected_hash: string }[] = [];
  const request = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.endsWith('/blame/status'))
      return Response.json({ status: 'available', head_oid: 'head' });
    if (url.endsWith('/blame'))
      return Response.json({ ...attribution, content_hash: 'first', line_count: 1 });
    if (url.endsWith('/files/file') && init?.method === 'PUT') {
      const body = JSON.parse(String(init.body)) as { content: string; expected_hash: string };
      saveCalls.push(body);
      if (saveCalls.length === 1) {
        return Response.json(
          {
            code: 'conflict',
            error: 'file changed on disk before save',
            current_hash: 'disk-hash',
          },
          { status: 409 },
        );
      }
      return Response.json({ ...file, text: body.content, content_hash: 'final-hash' });
    }
    if (url.endsWith('/files/file')) return Response.json(file);
    throw new Error(`Unexpected request: ${url}`);
  });
  vi.stubGlobal('fetch', request);
  openViewer();
  const textbox = await screen.findByRole('textbox');
  fireEvent.click(await toggle());
  expect(await screen.findByText('Uncommitted')).toBeVisible();

  const line = textbox.querySelector('.cm-line');
  if (!line) throw new Error('Expected CM6 line element');
  act(() => {
    line.textContent = 'const x = 99;';
  });
  const saveButton = await screen.findByRole('button', { name: 'Save' });
  expect(saveButton).toBeVisible();
  expect(screen.getByRole('button', { name: 'Discard changes' })).toHaveTextContent('Discard');
  expect(document.querySelector('.sf-viewer-header .sf-view-header-divider')).not.toBeNull();

  // Act: Save hits 409 conflict, then click Overwrite with my changes.
  fireEvent.click(saveButton);
  expect(
    await screen.findByText(
      'File changed on disk since you opened it. Reload to discard your edits, or overwrite the disk version.',
    ),
  ).toBeVisible();
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
  expect(screen.getByText('Git blame paused until conflict is resolved.')).toBeVisible();
  const overwriteBtn = screen.getByRole('button', { name: 'Overwrite with my changes' });
  expect(overwriteBtn).toHaveClass('ant-btn-primary');
  expect(overwriteBtn).toHaveClass('ant-btn-dangerous');
  fireEvent.click(overwriteBtn);

  // Assert second save used conflict.current_hash and cleared dirty state.
  await waitFor(() =>
    expect(saveCalls).toEqual([
      { content: 'const x = 99;', expected_hash: 'first' },
      { content: 'const x = 99;', expected_hash: 'disk-hash' },
    ]),
  );
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Save' })).toBeNull());
});

/** Switching dirty Markdown from Raw to Preview renders live draft text, mixed-EOL notice, and Save controls. */
it('renders live draft in Markdown Preview while dirty and preserves Save controls', async () => {
  // Arrange a mixed-EOL Markdown file.
  fileRequests(
    () => Response.json({ status: 'not_in_repository' }),
    () => Response.json(attribution),
    () =>
      Response.json({
        ...file,
        name: 'NOTES.md',
        path: '/repo/NOTES.md',
        preview_kind: 'markdown',
        text: '# Original Heading\r\nbody\n',
      }),
  );
  openViewer();
  expect(await screen.findByRole('heading', { name: 'Original Heading' })).toBeVisible();

  // Act: switch to Raw, edit heading, then switch back to Preview.
  fireEvent.click(screen.getByRole('radio', { name: 'Raw' }));
  const textbox = await screen.findByRole('textbox');
  const line = textbox.querySelector('.cm-line');
  if (!line) throw new Error('Expected CM6 line element');
  act(() => {
    line.textContent = '# Draft Heading';
  });
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeVisible());
  act(() => EditorView.findFromDOM(textbox)?.dispatch({ selection: { anchor: 2, head: 5 } }));
  fireEvent.click(screen.getByRole('radio', { name: 'Preview' }));

  // Assert live draft and mixed-EOL notice rendered in Markdown Preview and Save remains visible.
  expect(await screen.findByRole('heading', { name: 'Draft Heading' })).toBeVisible();
  expect((screen.getByRole('link', { name: 'Open in new tab' }) as HTMLAnchorElement).hash).toBe(
    '',
  );
  expect(screen.getByText(/This file has mixed line endings/)).toBeVisible();
  expect(screen.getByRole('button', { name: 'Save' })).toBeVisible();
});

/** HTML Preview exposes shared conflict/error recovery without rendering a duplicate secondary Save button. */
it('shows conflict recovery and single header Save in HTML Preview while dirty', async () => {
  // Arrange an HTML file whose PUT returns 409 conflict.
  const htmlFile = {
    ...file,
    name: 'page.html',
    path: '/repo/page.html',
    preview_kind: 'html' as const,
    text: '<h1>Hello</h1>\r\n<p>Body</p>\n',
  };
  const request = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.endsWith('/blame/status')) return Response.json({ status: 'not_in_repository' });
    if (url.endsWith('/files/file') && init?.method === 'PUT') {
      return Response.json(
        { code: 'conflict', error: 'file changed on disk before save', current_hash: 'html-h2' },
        { status: 409 },
      );
    }
    if (url.endsWith('/files/file')) return Response.json(htmlFile);
    throw new Error(`Unexpected request: ${url}`);
  });
  vi.stubGlobal('fetch', request);
  openViewer();

  // Act: edit in Raw, switch to HTML Preview, and trigger header Save.
  fireEvent.click(await screen.findByRole('radio', { name: 'Raw' }));
  const textbox = await screen.findByRole('textbox');
  const line = textbox.querySelector('.cm-line');
  if (!line) throw new Error('Expected CM6 line element');
  act(() => {
    line.textContent = '<h1>Updated</h1>';
  });
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeVisible());
  fireEvent.click(screen.getByRole('radio', { name: 'Preview' }));

  // Assert only one Save button exists (in header), and mixed-EOL + HTML preview notice appear.
  await waitFor(() => expect(screen.getAllByRole('button', { name: 'Save' })).toHaveLength(1));
  expect(screen.getByText(/Preview shows the last saved HTML/)).toBeVisible();
  expect(screen.getByText(/This file has mixed line endings/)).toBeVisible();

  // Act: click header Save in Preview and verify conflict recovery actions appear right in Preview.
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  expect(
    await screen.findByText(
      'File changed on disk since you opened it. Reload to discard your edits, or overwrite the disk version.',
    ),
  ).toBeVisible();
  expect(screen.getByRole('button', { name: 'Overwrite with my changes' })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Reload from disk' })).toBeVisible();
});

/** Recoverable refresh failure or binary replacement while dirty preserves the draft, Copy/Discard, and beforeunload. */
it('preserves dirty draft, guard, and Copy/Discard when disk changes to binary or refresh transiently fails', async () => {
  // Arrange a source file whose next reinspection returns binary.
  let inspection = file;
  const monitor = renderHook(useLiveWorkspace).result.current;
  const request = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.endsWith('/blame/status')) return Response.json({ status: 'not_in_repository' });
    if (url.endsWith('/monitor/demand')) return new Response(null, { status: 204 });
    if (url.endsWith('/files/file') && init?.method !== 'PUT') return Response.json(inspection);
    throw new Error(`Unexpected request: ${url}`);
  });
  vi.stubGlobal('fetch', request);
  openViewer(monitor);
  act(() => monitor.ready({ connection_id: 'monitor' }));
  const textbox = await screen.findByRole('textbox');
  const line = textbox.querySelector('.cm-line');
  if (!line) throw new Error('Expected CM6 line element');
  act(() => {
    line.textContent = 'const draft = 123;';
  });
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeVisible());

  // Act: simulate external replacement with binary content and trigger monitor refresh.
  inspection = {
    ...file,
    preview_kind: 'binary',
    text: undefined,
    content_hash: undefined,
    media_type: 'application/octet-stream',
  };
  await waitFor(() =>
    expect(request.mock.calls.some(([url]) => String(url).endsWith('/monitor/demand'))).toBe(true),
  );
  const demandBody = JSON.parse(
    String(
      request.mock.calls.filter(([url]) => String(url).endsWith('/monitor/demand')).at(-1)?.[1]
        ?.body,
    ),
  ) as { revision: number; interests: { key: string; kind: string; token?: string }[] };
  const fileInterest = demandBody.interests.find((item) => item.kind === 'file');
  if (!fileInterest) throw new Error('Expected file monitor interest');
  act(() =>
    monitor.update({
      revision: demandBody.revision,
      items: [{ key: fileInterest.key, state: 'ready', dirty: true }],
    }),
  );

  // Assert draft remains open with disabled Save, active Copy/Discard, notice, and active beforeunload.
  expect(
    await screen.findByText(/File on disk changed to a non-text or oversized file/),
  ).toBeVisible();
  expect(screen.getByRole('textbox')).toHaveTextContent('const draft = 123;');
  expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
  expect(screen.getByRole('button', { name: 'Copy contents' })).toBeVisible();
  const unload = new Event('beforeunload', { cancelable: true });
  window.dispatchEvent(unload);
  expect(unload.defaultPrevented).toBe(true);

  // Act: click Discard inside the banner -> binary fallback card appears and unload clears.
  fireEvent.click(screen.getByRole('button', { name: 'Discard' }));
  expect(await screen.findByText('No preview is available for this format.')).toBeVisible();
  const cleanUnload = new Event('beforeunload', { cancelable: true });
  window.dispatchEvent(cleanUnload);
  expect(cleanUnload.defaultPrevented).toBe(false);
});

/** Definitive save access loss gates stale metadata while write-only permission_denied stays recoverable inline. */
it('gates viewer on grant_invalid save loss while keeping write-only permission_denied recoverable inline', async () => {
  // Arrange a file whose first save fails with permission_denied and second fails with grant_invalid.
  let putCount = 0;
  const request = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.endsWith('/blame/status')) return Response.json({ status: 'not_in_repository' });
    if (url.endsWith('/files/file') && init?.method === 'PUT') {
      putCount += 1;
      if (putCount === 1) {
        return Response.json(
          { code: 'permission_denied', error: 'read-only file on disk' },
          { status: 403 },
        );
      }
      return Response.json(
        { code: 'grant_invalid', error: 'The file link is no longer available.' },
        { status: 404 },
      );
    }
    if (url.endsWith('/files/file')) return Response.json(file);
    throw new Error(`Unexpected request: ${url}`);
  });
  vi.stubGlobal('fetch', request);
  openViewer();
  const textbox = await screen.findByRole('textbox');
  const line = textbox.querySelector('.cm-line');
  if (!line) throw new Error('Expected CM6 line element');
  act(() => {
    line.textContent = 'const x = 7;';
  });
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeVisible());

  // Act: first Save returns write-only permission_denied -> stays inline with Retry save.
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  expect(await screen.findByText('read-only file on disk')).toBeVisible();
  const retrySaveButton = screen.getByRole('button', { name: 'Retry save' });
  expect(retrySaveButton).toBeVisible();
  expect(retrySaveButton).toBeEnabled();
  expect(screen.getByRole('textbox')).toBeVisible();

  // Act: Retry save returns grant_invalid -> enters denial card and removes stale editor/Save.
  fireEvent.click(screen.getByRole('button', { name: 'Retry save' }));
  expect(await screen.findByText('Expired or invalid file link')).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
  expect(screen.queryByRole('textbox')).toBeNull();
});

/** Typing in a dirty source file does not invoke serializeDiskText during render; Copy serializes on click. */
it('avoids serializing the full draft on keystrokes and serializes only when Copy is clicked', async () => {
  // Arrange a CRLF source file with a spy on serializeDiskText and mocked clipboard.
  const serializeSpy = vi.spyOn(textFormat, 'serializeDiskText');
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
  fileRequests(
    () => Response.json({ status: 'not_in_repository' }),
    () => Response.json(attribution),
    () => Response.json({ ...file, text: 'line1\r\nline2\r\n' }),
  );
  openViewer();
  await screen.findByRole('textbox');

  // Act: edit the document twice while header renders dirty controls.
  replaceSourceDocument('line1-edit\nline2\n');
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeVisible());
  replaceSourceDocument('line1-edit-2\nline2\n');
  expect(screen.getByRole('textbox')).toHaveTextContent('line1-edit-2');

  // Assert zero serializeDiskText calls occurred during typing/rendering.
  expect(serializeSpy).not.toHaveBeenCalled();

  // Act: click Copy file contents.
  fireEvent.click(screen.getByRole('button', { name: 'Copy file contents' }));

  // Assert serialization ran on click and copied exact CRLF draft text.
  await waitFor(() => expect(serializeSpy).toHaveBeenCalledOnce());
  expect(writeText).toHaveBeenCalledWith('line1-edit-2\r\nline2\r\n');
});

/** Reload from disk locks controls with stable loading and ignores duplicate clicks while pending. */
it('locks Reload from disk and Overwrite with stable loading while a disk reload is in flight', async () => {
  // Arrange a 409 save conflict whose subsequent disk reload stays pending until resolved.
  let getCount = 0;
  const pendingReload = pendingResponse();
  const request = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.endsWith('/blame/status')) return Response.json({ status: 'not_in_repository' });
    if (url.endsWith('/files/file') && init?.method === 'PUT') {
      return Response.json(
        {
          code: 'conflict',
          error: 'file changed on disk before save',
          current_hash: 'disk-hash',
        },
        { status: 409 },
      );
    }
    if (url.endsWith('/files/file')) {
      getCount += 1;
      if (getCount === 1) return Response.json(file);
      return pendingReload.promise;
    }
    throw new Error(`Unexpected request: ${url}`);
  });
  vi.stubGlobal('fetch', request);
  openViewer();
  const textbox = await screen.findByRole('textbox');
  const line = textbox.querySelector('.cm-line');
  if (!line) throw new Error('Expected CM6 line element');
  act(() => {
    line.textContent = 'const x = 42;';
  });
  fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
  const reloadBtn = await screen.findByRole('button', { name: 'Reload from disk' });
  const overwriteBtn = screen.getByRole('button', { name: 'Overwrite with my changes' });

  // Act: activate Reload from disk twice rapidly while the refetch is pending.
  fireEvent.click(reloadBtn);
  fireEvent.click(reloadBtn);

  // Assert immediate locking, semantic loading spinner, and single in-flight request.
  await waitFor(() => expectPendingButton(reloadBtn));
  expect(overwriteBtn).toBeDisabled();
  expect(within(overwriteBtn).queryByRole('img', { name: 'loading' })).toBeNull();
  expect(getCount).toBe(2);

  // Act: resolve reload with updated disk contents.
  await act(async () => {
    pendingReload.resolve(
      Response.json({ ...file, text: 'const x = 100;', content_hash: 'disk-hash' }),
    );
  });

  // Assert editor adopts disk contents and clears conflict banner and dirty state.
  await waitFor(() =>
    expect(screen.queryByRole('button', { name: 'Reload from disk' })).toBeNull(),
  );
  expect(screen.getByRole('textbox')).toHaveTextContent('const x = 100;');
  expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
});

/** Browser Retry and stale Refresh buttons lock with stable loading while their retry request is in flight. */
it('locks browser Retry and stale Refresh buttons with stable loading while retrying', async () => {
  // Arrange a browser-opened file whose initial open fails, retry succeeds, and a later stale refresh is pending.
  let openCalls = 0;
  const pendingRetry = pendingResponse();
  const pendingStaleRefresh = pendingResponse();
  const monitor = renderHook(useLiveWorkspace).result.current;
  const request = vi.fn(async (url: string, _init?: RequestInit) => {
    if (url.endsWith('/monitor/demand')) return Response.json({});
    if (url.endsWith('/blame/status')) return Response.json({ status: 'not_in_repository' });
    if (url.endsWith('/files/open')) {
      openCalls += 1;
      if (openCalls === 1) {
        return Response.json(
          { code: 'not_found', error: 'Temporary read failure' },
          { status: 404 },
        );
      }
      if (openCalls === 2) return pendingRetry.promise;
      if (openCalls === 3) {
        return Response.json(
          { code: 'file_not_found', error: 'Transient stale error' },
          { status: 404 },
        );
      }
      return pendingStaleRefresh.promise;
    }
    throw new Error(`Unexpected request: ${url}`);
  });
  vi.stubGlobal('fetch', request);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <ConfigProvider theme={{ token: { motion: false } }}>
      <QueryClientProvider client={client}>
        <NavigationRouter>
          <App>
            <LiveWorkspaceProvider.Provider value={monitor}>
              <FileViewer
                browserRequest={{
                  target: { kind: 'task', taskId: 'task' },
                  scope: 'project',
                  path: 'file.ts',
                }}
                presentation="embedded"
                registeredBase="/repo"
                onNavigateFile={() => {}}
              />
            </LiveWorkspaceProvider.Provider>
          </App>
        </NavigationRouter>
      </QueryClientProvider>
    </ConfigProvider>,
  );
  act(() => monitor.ready({ connection_id: 'monitor' }));

  // Act: click browser Retry twice while the retry request stays pending.
  const retryBtn = await screen.findByRole('button', { name: 'Retry' });
  fireEvent.click(retryBtn);
  fireEvent.click(retryBtn);

  // Assert Retry locks immediately with a loading indicator and sends only one retry request.
  await waitFor(() => expectPendingButton(retryBtn));
  expect(openCalls).toBe(2);

  // Act: resolve the browser retry, then trigger a failed monitor refresh to enter the stale state.
  await act(async () => {
    pendingRetry.resolve(Response.json(file));
  });
  await screen.findByRole('textbox');
  await waitFor(() =>
    expect(request.mock.calls.some(([url]) => String(url).endsWith('/monitor/demand'))).toBe(true),
  );
  const demandBody = JSON.parse(
    String(
      request.mock.calls.filter(([url]) => String(url).endsWith('/monitor/demand')).at(-1)?.[1]
        ?.body,
    ),
  ) as { revision: number; interests: { key: string; kind: string }[] };
  const fileInterest = demandBody.interests.find((item) => item.kind === 'file');
  if (!fileInterest) throw new Error('Expected file monitor interest');
  act(() =>
    monitor.update({
      revision: demandBody.revision,
      items: [{ key: fileInterest.key, state: 'ready', dirty: true }],
    }),
  );

  // Assert the monitor reports freshness without the diagnostic.
  await waitFor(() => expect(openCalls).toBe(3));
  expect(screen.queryByText(/Transient stale error/)).toBeNull();

  // Act: click stale Refresh twice while its refetch stays pending.
  const refreshBtn = await screen.findByRole('button', { name: 'Refresh' });
  fireEvent.click(refreshBtn);
  fireEvent.click(refreshBtn);

  // Assert stale Refresh locks immediately with a loading indicator and deduplicates clicks.
  await waitFor(() => expectPendingButton(refreshBtn));
  expect(openCalls).toBe(4);
  expect(screen.queryByText(/Transient stale error/)).toBeNull();

  // Act: resolve stale Refresh with the current file.
  await act(async () => {
    pendingStaleRefresh.resolve(Response.json(file));
  });

  // Assert stale banner clears cleanly.
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Refresh' })).toBeNull());
});

/** Edits typed while an explicit Reload from disk GET is in flight are preserved as dirty when the GET settles. */
it('preserves edits typed while Reload from disk is pending instead of overwriting them', async () => {
  // Arrange a 409 save conflict with a deferred reload GET.
  let getCount = 0;
  const pendingReload = pendingResponse();
  const request = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.endsWith('/blame/status')) return Response.json({ status: 'not_in_repository' });
    if (url.endsWith('/files/file') && init?.method === 'PUT') {
      return Response.json(
        {
          code: 'conflict',
          error: 'file changed on disk before save',
          current_hash: 'disk-hash',
        },
        { status: 409 },
      );
    }
    if (url.endsWith('/files/file')) {
      getCount += 1;
      if (getCount === 1) return Response.json(file);
      return pendingReload.promise;
    }
    throw new Error(`Unexpected request: ${url}`);
  });
  vi.stubGlobal('fetch', request);
  openViewer();
  await screen.findByRole('textbox');
  replaceSourceDocument('const x = 42;');
  fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
  const reloadBtn = await screen.findByRole('button', { name: 'Reload from disk' });

  // Act: start Reload from disk, then type newer edits before the GET settles.
  fireEvent.click(reloadBtn);
  await waitFor(() => expect(getCount).toBe(2));
  await waitFor(() => expectPendingButton(reloadBtn));
  replaceSourceDocument('const x = 42; // typed after reload click');
  expect(screen.getByRole('textbox')).toHaveTextContent(
    'const x = 42; // typed after reload click',
  );

  await act(async () => {
    pendingReload.resolve(
      Response.json({ ...file, text: 'const x = 100;', content_hash: 'disk-hash' }),
    );
  });
  await waitFor(() => expect(reloadBtn).not.toBeDisabled());

  // Assert the newer edits remain intact and dirty rather than being replaced by disk contents.
  expect(screen.getByRole('textbox')).toHaveTextContent(
    'const x = 42; // typed after reload click',
  );
  expect(screen.getByRole('button', { name: 'Save' })).toBeVisible();
});

/** Retry save and Overwrite with my changes stay mounted, disabled, and spinning while their PUT is pending. */
it('keeps Retry save and Overwrite with my changes mounted and spinning during pending save requests', async () => {
  // Arrange a file whose saves fail with permission_denied, then a deferred retry hits 409, then a deferred overwrite succeeds.
  let putCount = 0;
  const pendingRetrySave = pendingResponse();
  const pendingOverwrite = pendingResponse();
  const request = vi.fn(async (url: string, init?: RequestInit) => {
    if (url.endsWith('/blame/status')) return Response.json({ status: 'not_in_repository' });
    if (url.endsWith('/files/file') && init?.method === 'PUT') {
      putCount += 1;
      if (putCount === 1) {
        return Response.json(
          { code: 'permission_denied', error: 'read-only file on disk' },
          { status: 403 },
        );
      }
      if (putCount === 2) return pendingRetrySave.promise;
      return pendingOverwrite.promise;
    }
    if (url.endsWith('/files/file')) return Response.json(file);
    throw new Error(`Unexpected request: ${url}`);
  });
  vi.stubGlobal('fetch', request);
  openViewer();
  await screen.findByRole('textbox');
  replaceSourceDocument('const x = 7;');
  fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
  const retryBtn = await screen.findByRole('button', { name: 'Retry save' });

  // Act: click Retry save while the second PUT stays pending, then type an extra edit while in flight.
  fireEvent.click(retryBtn);
  fireEvent.click(retryBtn);
  await waitFor(() => expectPendingButton(retryBtn));
  replaceSourceDocument('const x = 7; // extra');

  // Assert the same disabled spinning Retry save button stays mounted on one request and keeps the newer text.
  expectPendingButton(retryBtn);
  expect(screen.getByText('read-only file on disk')).toBeVisible();
  expect(screen.getByRole('textbox')).toHaveTextContent('const x = 7; // extra');
  expect(putCount).toBe(2);

  // Act: resolve the retry with a 409 conflict, then trigger Overwrite with my changes while pending.
  await act(async () => {
    pendingRetrySave.resolve(
      Response.json(
        {
          code: 'conflict',
          error: 'file changed on disk before save',
          current_hash: 'disk-hash-2',
        },
        { status: 409 },
      ),
    );
  });
  const overwriteBtn = await screen.findByRole('button', { name: 'Overwrite with my changes' });
  const reloadBtn = screen.getByRole('button', { name: 'Reload from disk' });
  expect(screen.getByRole('textbox')).toHaveTextContent('const x = 7; // extra');
  fireEvent.click(overwriteBtn);
  fireEvent.click(overwriteBtn);

  // Assert Overwrite stays mounted, disabled, and spinning while Reload is disabled without spinning.
  await waitFor(() => expectPendingButton(overwriteBtn));
  expect(reloadBtn).toBeDisabled();
  expect(within(reloadBtn).queryByRole('img', { name: 'loading' })).toBeNull();
  expect(putCount).toBe(3);

  // Act: resolve overwrite cleanly.
  await act(async () => {
    pendingOverwrite.resolve(
      Response.json({
        ...file,
        text: 'const x = 7; // extra',
        content_hash: 'saved-hash-3',
      }),
    );
  });

  // Assert conflict banner and Save clear once overwrite settles and the newer text survived.
  await waitFor(() =>
    expect(screen.queryByRole('button', { name: 'Overwrite with my changes' })).toBeNull(),
  );
  expect(screen.getByRole('textbox')).toHaveTextContent('const x = 7; // extra');
  expect(screen.queryByRole('button', { name: 'Save' })).toBeNull();
});

// Unified find in FileViewer searches virtualized source from 1 char, updates live on edit, preserves L<n>, and closes via Escape/×.
it('searches source files from 1 char, updates live on edits, preserves line selection, and handles repeat Ctrl+F and Escape', async () => {
  // Arrange a source file with multiple occurrences of "alpha" and a line selection on line 1.
  fileRequests(
    () => Response.json({ status: 'available' }),
    () => Response.json(attribution),
    () =>
      Response.json({
        ...file,
        text: 'const alpha = 1;\nconst beta = 2;\nconst ALPHA = 3;\n',
      }),
  );
  openViewer();
  const editor = await screen.findByRole('textbox');
  const firstGutter = document.querySelector<HTMLElement>('.cm-lineNumbers .cm-gutterElement');
  if (firstGutter) fireEvent.click(firstGutter);

  // Act by opening Find via header button, verifying immediate 1-character search ("b"), then searching "alpha".
  const trigger = screen.getByRole('button', { name: 'Find in file' });
  fireEvent.click(trigger);
  const bar = await screen.findByRole('search', { name: 'Find in file' });
  const input = within(bar).getByRole('textbox', { name: 'Find in file' });
  expect(trigger).toHaveAttribute('aria-pressed', 'true');
  fireEvent.change(input, { target: { value: 'b' } });
  expect(within(bar).getByRole('status')).toHaveTextContent('1 / 1');
  fireEvent.change(input, { target: { value: 'alpha' } });

  // Assert case-insensitive count, wrap-around stepping, and live edit update.
  expect(within(bar).getByRole('status')).toHaveTextContent('1 / 2');
  fireEvent.keyDown(input, { key: 'Enter' });
  expect(within(bar).getByRole('status')).toHaveTextContent('2 / 2');
  fireEvent.keyDown(input, { key: 'Enter' });
  expect(within(bar).getByRole('status')).toHaveTextContent('1 / 2');

  const view = EditorView.findFromDOM(editor);
  if (!view) throw new Error('Expected mounted EditorView');
  act(() => {
    view.dispatch({ changes: { from: view.state.doc.length, insert: 'const alpha3 = 4;\n' } });
  });
  await waitFor(() => expect(within(bar).getByRole('status')).toHaveTextContent('1 / 3'));

  // Act by focusing the editor and pressing Ctrl+F again to refocus and select query, then pressing Escape.
  editor.focus();
  const repeat = new KeyboardEvent('keydown', {
    key: 'f',
    ctrlKey: true,
    bubbles: true,
    cancelable: true,
  });
  fireEvent(editor, repeat);
  expect(repeat.defaultPrevented).toBe(true);
  expect(input).toHaveFocus();
  expect(input).toHaveProperty('selectionEnd', 'alpha'.length);

  fireEvent.keyDown(editor, { key: 'Escape' });
  expect(screen.queryByRole('search', { name: 'Find in file' })).toBeNull();
  expect(trigger).toHaveAttribute('aria-pressed', 'false');
});

// Markdown find matches visible rendered text in Preview and retains query across Preview <-> Raw transitions.
it('preserves Markdown find across Preview and Raw transitions and omits raw syntax punctuation in Preview', async () => {
  // Arrange a Markdown file whose heading and emphasis punctuation exist only in Raw mode.
  fileRequests(
    () => Response.json({ status: 'available' }),
    () => Response.json(attribution),
    () =>
      Response.json({
        ...file,
        name: 'guide.md',
        path: '/repo/guide.md',
        preview_kind: 'markdown',
        text: '# Heading\n\nSome **bold** word.\n',
      }),
  );
  openViewer();
  expect(await screen.findByRole('heading', { name: 'Heading' })).toBeVisible();

  // Act by opening Find in Preview and searching for raw "**" (0 matches), then switching to Raw.
  fireEvent.click(screen.getByRole('button', { name: 'Find in file' }));
  const bar = await screen.findByRole('search', { name: 'Find in file' });
  const input = within(bar).getByRole('textbox', { name: 'Find in file' });
  fireEvent.change(input, { target: { value: '**' } });
  expect(within(bar).getByRole('status')).toHaveTextContent('0 / 0');

  fireEvent.click(screen.getByText('Raw'));
  await waitFor(() => expect(within(bar).getByRole('status')).toHaveTextContent('1 / 2'));

  // Act by searching visible word "bold" and toggling back to Preview.
  fireEvent.change(input, { target: { value: 'bold' } });
  expect(within(bar).getByRole('status')).toHaveTextContent('1 / 1');
  fireEvent.click(screen.getByText('Preview'));
  await waitFor(() => expect(within(bar).getByRole('status')).toHaveTextContent('1 / 1'));
});

// HTML Preview keeps Find visible as focusable disabled with explanatory tooltip, enables in Raw, and closes on Raw -> Preview.
it('renders disabled Find trigger in HTML Preview, enables Find in Raw, and closes without stealing focus on Raw -> Preview', async () => {
  // Arrange an HTML file starting in Preview mode.
  fileRequests(
    () => Response.json({ status: 'available' }),
    () => Response.json(attribution),
    () =>
      Response.json({
        ...file,
        name: 'demo.html',
        path: '/repo/demo.html',
        preview_kind: 'html',
        text: '<h1>Hello HTML</h1>',
      }),
  );
  openViewer();
  const disabledTrigger = await screen.findByRole('button', { name: 'Find in file' });
  expect(disabledTrigger).toHaveAttribute('aria-disabled', 'true');

  // Act by switching to Raw, opening Find, searching, and switching back to Preview during a delayed reinspection.
  fireEvent.click(screen.getByText('Raw'));
  const enabledTrigger = await screen.findByRole('button', { name: 'Find in file' });
  expect(enabledTrigger).not.toHaveAttribute('aria-disabled', 'true');
  fireEvent.click(enabledTrigger);
  const bar = await screen.findByRole('search', { name: 'Find in file' });
  fireEvent.change(within(bar).getByRole('textbox', { name: 'Find in file' }), {
    target: { value: 'Hello' },
  });
  expect(within(bar).getByRole('status')).toHaveTextContent('1 / 1');

  const previewRadio = screen.getByRole('radio', { name: 'Preview' });
  previewRadio.focus();
  fireEvent.click(previewRadio);
  await waitFor(() => expect(screen.queryByRole('search', { name: 'Find in file' })).toBeNull());
  expect(screen.getByRole('button', { name: 'Find in file' })).toHaveAttribute(
    'aria-disabled',
    'true',
  );
  // Assert closing Find on HTML Raw -> Preview did not steal keyboard focus from the Preview control.
  expect(previewRadio).toHaveFocus();
});

// HTML Find trigger stays visible as disabled during a delayed Raw -> Preview reinspection fetch.
it('keeps disabled Find trigger mounted while HTML Raw to Preview reinspection is pending', async () => {
  // Arrange an HTML file whose second inspection (Raw -> Preview) stays pending until resolved.
  let inspectCalls = 0;
  const pendingReinspect = pendingResponse();
  const htmlPayload = {
    ...file,
    name: 'slow.html',
    path: '/repo/slow.html',
    preview_kind: 'html',
    text: '<h1>Slow HTML</h1>',
  };
  fileRequests(
    () => Response.json({ status: 'available' }),
    () => Response.json(attribution),
    () => {
      inspectCalls += 1;
      if (inspectCalls === 1) return Response.json(htmlPayload);
      return pendingReinspect.promise;
    },
  );
  openViewer();
  expect(await screen.findByRole('button', { name: 'Find in file' })).toHaveAttribute(
    'aria-disabled',
    'true',
  );

  // Act by switching to Raw, then back to Preview while reinspection stays in flight.
  fireEvent.click(screen.getByRole('radio', { name: 'Raw' }));
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Find in file' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    ),
  );
  fireEvent.click(screen.getByRole('radio', { name: 'Preview' }));

  // Assert Find trigger stays mounted as focusable disabled instead of disappearing mid-fetch.
  await waitFor(() => expect(inspectCalls).toBe(2));
  expect(screen.getByRole('button', { name: 'Find in file' })).toHaveAttribute(
    'aria-disabled',
    'true',
  );

  await act(async () => {
    pendingReinspect.resolve(Response.json(htmlPayload));
  });
  expect(screen.getByRole('button', { name: 'Find in file' })).toHaveAttribute(
    'aria-disabled',
    'true',
  );
});

// Non-textual file previews omit the Find trigger entirely.
it('omits the Find trigger for non-textual image previews', async () => {
  // Arrange an image file response.
  fileRequests(
    () => Response.json({ status: 'available' }),
    () => Response.json(attribution),
    () =>
      Response.json({
        ...file,
        name: 'diagram.png',
        path: '/repo/diagram.png',
        preview_kind: 'image',
        text: undefined,
      }),
  );
  openViewer();
  expect(await screen.findByAltText('diagram.png')).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: 'Find in file' })).toBeNull();
});

// Route navigation while a FileViewer PUT is pending joins that write and keeps Undo-before-ack protected.
it('joins an in-flight FileViewer save on navigation without offering Discard or allowing Undo escape', async () => {
  // Arrange a writable file inside a data router with DirtyGuardProvider and deferred PUT responses.
  let putCount = 0;
  let diskSnapshot = file;
  let pendingSave = pendingResponse();
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    if (init?.method === 'PUT' && url.includes(`/api/v1/web/files/${file.token}`)) {
      putCount += 1;
      return pendingSave.promise;
    }
    if (url.includes(`/api/v1/web/files/${file.token}/blame`)) return Response.json(attribution);
    if (url.includes(`/api/v1/web/files/${file.token}`)) return Response.json(diskSnapshot);
    return Response.json({ status: 'available' });
  });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter(
    [
      {
        element: (
          <NavigationHistoryProvider storage={null} getBrowserBounds={() => ({})}>
            <DirtyGuardProvider>
              <FileViewer token={file.token} presentation="standalone" />
            </DirtyGuardProvider>
          </NavigationHistoryProvider>
        ),
        path: '/files/:token',
      },
      { path: '/other', element: <div data-testid="other-route">Other</div> },
    ],
    { initialEntries: [`/files/${file.token}`] },
  );
  render(
    <ConfigProvider theme={{ token: { motion: false } }}>
      <App>
        <QueryClientProvider client={client}>
          <FindShortcutProvider>
            <LiveWorkspaceProvider.Provider value={null}>
              <RouterProvider router={router} />
            </LiveWorkspaceProvider.Provider>
          </FindShortcutProvider>
        </QueryClientProvider>
      </App>
    </ConfigProvider>,
  );

  // Act: edit, start Save, undo back to the old baseline while PUT is pending, and attempt navigation.
  await screen.findByRole('textbox');
  replaceSourceDocument('const x = 99;');
  fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
  await waitFor(() => expect(putCount).toBe(1));
  replaceSourceDocument(file.text ?? '');
  await act(async () => {
    await router.navigate('/other');
  });

  // Assert navigation waits on the pending PUT without offering Discard or leaving early.
  expect(router.state.location.pathname).toBe(`/files/${file.token}`);
  expect(screen.queryByRole('dialog')).toBeNull();
  expect(putCount).toBe(1);

  // Act: simulate a live refresh observing the written disk bytes before the PUT response finishes.
  diskSnapshot = { ...file, text: 'const x = 99;', content_hash: 'saved-hash-99' };
  await act(async () => {
    await client.refetchQueries({ queryKey: ['file', file.token] });
  });

  // Assert the undone text and beforeunload protection both survive the intermediate disk refresh.
  expect(screen.getByRole('textbox')).toHaveTextContent(file.text ?? '');
  const unload = new Event('beforeunload', { cancelable: true });
  window.dispatchEvent(unload);
  expect(unload.defaultPrevented).toBe(true);

  // Act: acknowledge the PUT; the undone local text now differs from disk so departure must stay canceled.
  await act(async () => {
    pendingSave.resolve(Response.json(diskSnapshot));
  });
  await waitFor(() => expect(screen.getByRole('button', { name: 'Save' })).toBeEnabled());
  expect(screen.getByRole('textbox')).toHaveTextContent(file.text ?? '');
  expect(router.state.location.pathname).toBe(`/files/${file.token}`);

  // Act: save the undone text, navigate while in flight, then settle cleanly.
  pendingSave = pendingResponse();
  diskSnapshot = { ...file, text: file.text, content_hash: 'saved-hash-restored' };
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(putCount).toBe(2));
  await act(async () => {
    await router.navigate('/other');
  });
  expect(router.state.location.pathname).toBe(`/files/${file.token}`);
  expect(screen.queryByRole('dialog')).toBeNull();
  await act(async () => {
    pendingSave.resolve(Response.json(diskSnapshot));
  });

  // Assert navigation proceeds to /other on settlement without sending a duplicate PUT.
  await waitFor(() => expect(router.state.location.pathname).toBe('/other'));
  expect(putCount).toBe(2);
});

/** Source files start with word wrap enabled, toggle in place without losing edits, and persist independently from DiffView. */
it('enables word wrap by default, toggles in place across edits, and persists independently from diff wrap', async () => {
  // Arrange a clean browser profile with DiffView wrap explicitly enabled.
  window.localStorage.setItem('subfleet:diff-wrap', 'wrap');
  fileRequests(
    () => Response.json({ status: 'available' }),
    () => Response.json(attribution),
  );
  const { unmount } = render(
    <ConfigProvider theme={{ token: { motion: false } }}>
      <QueryClientProvider
        client={new QueryClient({ defaultOptions: { queries: { retryDelay: 0 } } })}
      >
        <NavigationRouter>
          <App>
            <FindShortcutProvider>
              <LiveWorkspaceProvider.Provider value={null}>
                <FileViewer
                  token={file.token}
                  presentation="embedded"
                  registeredBase="/repo"
                  onNavigateFile={() => {}}
                />
              </LiveWorkspaceProvider.Provider>
            </FindShortcutProvider>
          </App>
        </NavigationRouter>
      </QueryClientProvider>
    </ConfigProvider>,
  );
  const textbox = await screen.findByRole('textbox');
  const initialView = EditorView.findFromDOM(textbox);
  const wrapButton = screen.getByRole('button', { name: 'Word wrap' });

  // Assert word wrap starts enabled on the CodeMirror surface.
  expect(wrapButton).toHaveAttribute('aria-pressed', 'true');
  expect(wrapButton).toHaveAttribute('title', 'Word wrap: on (switch to scroll)');
  expect(textbox).toHaveClass('cm-lineWrapping');

  // Act by making an unsaved edit and disabling word wrap from the toolbar.
  replaceSourceDocument('const edited = "long line";');
  fireEvent.click(wrapButton);

  // Assert wrapping disables in place without remounting the editor, losing edits, or changing diff wrap.
  expect(wrapButton).toHaveAttribute('aria-pressed', 'false');
  expect(wrapButton).toHaveAttribute('title', 'Word wrap: off (switch to wrap)');
  expect(textbox).not.toHaveClass('cm-lineWrapping');
  expect(EditorView.findFromDOM(screen.getByRole('textbox'))).toBe(initialView);
  expect(screen.getByRole('textbox')).toHaveTextContent('const edited = "long line";');
  expect(window.localStorage.getItem('subfleet:file-wrap')).toBe('scroll');
  expect(window.localStorage.getItem('subfleet:diff-wrap')).toBe('wrap');

  // Act by unmounting and reopening the viewer to verify browser persistence.
  unmount();
  openViewer();
  const reopenedTextbox = await screen.findByRole('textbox');
  const reopenedWrap = screen.getByRole('button', { name: 'Word wrap' });

  // Assert the persisted scroll preference stays off independently of diff-wrap.
  expect(reopenedWrap).toHaveAttribute('aria-pressed', 'false');
  expect(reopenedTextbox).not.toHaveClass('cm-lineWrapping');
});

/** Word wrap control appears only when source text is visible (hidden in rendered previews and non-source files). */
it('shows the word wrap button only in source view across Markdown Preview and Raw transitions', async () => {
  // Arrange a Markdown file that opens in rendered Preview mode.
  fileRequests(
    () => Response.json({ status: 'available' }),
    () => Response.json(attribution),
    () =>
      Response.json({
        ...file,
        name: 'README.md',
        path: '/repo/README.md',
        preview_kind: 'markdown',
        text: '# Heading\n\nLong paragraph line.',
      }),
  );
  openViewer();
  expect(await screen.findByRole('heading', { name: 'Heading' })).toBeVisible();

  // Assert Word wrap is hidden while rendered Preview is active.
  expect(screen.queryByRole('button', { name: 'Word wrap' })).toBeNull();

  // Act by switching to Raw source mode.
  fireEvent.click(screen.getByText('Raw'));
  const textbox = await screen.findByRole('textbox');
  const wrapButton = screen.getByRole('button', { name: 'Word wrap' });

  // Assert Word wrap appears and toggles the Raw CodeMirror editor.
  expect(wrapButton).toHaveAttribute('aria-pressed', 'true');
  expect(textbox).toHaveClass('cm-lineWrapping');
  fireEvent.click(wrapButton);
  expect(textbox).not.toHaveClass('cm-lineWrapping');

  // Act by returning to Preview mode.
  fireEvent.click(screen.getByText('Preview'));

  // Assert Word wrap hides again in Preview mode.
  await waitFor(() => expect(screen.queryByRole('button', { name: 'Word wrap' })).toBeNull());
});
