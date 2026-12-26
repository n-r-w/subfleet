import { EditorView } from '@codemirror/view';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { base, inspect, notes, openWorkbench, recentKey } from '../test/fileBrowser';
import { registerMonitorShellHooks } from '../test/monitorShell';
import { connect, typeText } from '../test/workbench';

// Scopes inspector controls apart from the center and the top bar.
const inspector = () => within(screen.getByRole('complementary', { name: 'Activity' }));
// Reads a file or directory row's semantic activation button.
const row = (name: string) => inspector().findByRole('button', { name });
// Activates a file beneath the standard fixture directory.
async function openFile(name: string) {
  const folder = await row('src');
  if (folder.getAttribute('aria-expanded') === 'false') fireEvent.click(folder);
  fireEvent.click(await row(name));
}
// Switches the inspector mode without closing the existing preview.
async function switchMode(mode: 'Project' | 'File system') {
  fireEvent.click(await row(mode === 'Project' ? 'File system' : 'Project'));
  fireEvent.click(await screen.findByRole('menuitem', { name: mode }));
}
// Installs the clipboard used by the real copy hooks.
function clipboard() {
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal('navigator', Object.create(navigator, { clipboard: { value: { writeText } } }));
  return writeText;
}
// Targets the reference bar separately from the contents toolbar.
const reference = () => within(screen.getByRole('group', { name: 'File reference' }));
// Selects an original file line in the inspectable source view.
const line = (number: number) => screen.findByRole('button', { name: `Line ${number}` });
// Distinguishes the HTML frame from the preview tab's path tooltip.
const htmlFrame = (title: string, element: Element | null) =>
  title === 'page.html' && element instanceof HTMLIFrameElement;

registerMonitorShellHooks();
beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
});

describe('Workbench Files', () => {
  // The right inspector lazily expands a directory and opens one center preview.
  it('expands project folders and opens a selectable preview without inspecting the grant twice', async () => {
    // Arrange the selected registered chat at its Files URL.
    const fetcher = openWorkbench();
    // Act and assert: the child fetch begins only after expanding its parent.
    const folder = await row('src');
    expect(fetcher.mock.calls.some(([url]) => url.includes('path=src'))).toBe(false);
    fireEvent.click(folder);
    fireEvent.click(await row('main.go'));
    // Assert the loaded preview is selectable and uses the POST response.
    expect(await screen.findByRole('tab', { name: 'main.go' })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    fireEvent.click(await line(2));
    expect(await reference().findByText('src/main.go#L2')).toBeVisible();
    expect(screen.getByRole('link', { name: 'Open in new tab' })).toHaveAttribute(
      'href',
      '/files/browser-grant#L2',
    );
    expect(fetcher.mock.calls.filter(([url]) => url.includes('/files/browser-grant'))).toHaveLength(
      0,
    );
  });

  // Ranked search preserves the expanded tree and its separate offset.
  it('shows parent context, restores the tree after clearing search, and toggles ignored files', async () => {
    // Arrange an expanded tree and a saved offset.
    openWorkbench();
    fireEvent.click(await row('src'));
    await row('main.go');
    const list = inspector().getByRole('region', { name: 'Project files' });
    list.scrollTop = 73;
    fireEvent.scroll(list);
    // Act and assert: search for a nested match, then an empty result.
    fireEvent.click(await row('Search'));
    const filter = inspector().getByRole('textbox', { name: 'Search project files' });
    fireEvent.change(filter, { target: { value: 'main' } });
    expect(within(await row('main.go')).getByText('src/')).toBeVisible();
    expect(inspector().getByText(/keep typing/)).toBeVisible();
    list.scrollTop = 5;
    fireEvent.scroll(list);
    fireEvent.change(filter, { target: { value: 'no matches here' } });
    expect(await inspector().findByText('No matching files')).toBeVisible();
    // Act and assert: Escape restores the expanded tree and its speed-independent position.
    fireEvent.keyDown(filter, { key: 'Escape' });
    expect(await row('src')).toHaveAttribute('aria-expanded', 'true');
    expect(await row('other.go')).toBeVisible();
    expect(list.scrollTop).toBe(73);
    // Act and assert: the ignored file is shown only when explicitly requested.
    fireEvent.click(await row('More options'));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Show Git-ignored files' }));
    expect(await row('ignored.txt')).toBeVisible();
  });

  // Row menus operate on the selected row without opening it.
  it('copies and inserts a folder at the live draft caret without sending or previewing it', async () => {
    // Arrange the editable main chat with an existing draft and caret.
    const write = clipboard();
    const fetcher = openWorkbench({ writable: true });
    await connect();
    const draft = await screen.findByRole('textbox', { name: 'Instruction' });
    typeText(draft, 'Compare  with notes.');
    const view = EditorView.findFromDOM(draft);
    act(() => view?.dispatch({ selection: { anchor: 8 } }));
    const folder = await row('src');
    const menu = within(folder.parentElement as HTMLElement).getByRole('button', {
      name: 'File actions',
    });
    // Act and assert: copy the absolute directory reference without activating the row.
    fireEvent.click(menu);
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy: Absolute path' }));
    expect(write).toHaveBeenLastCalledWith(`${base}/src/`);
    expect(folder).toHaveAttribute('aria-expanded', 'false');
    // Act and assert: insert the relative reference at the live caret without sending.
    fireEvent.click(menu);
    fireEvent.click(
      await screen.findByRole('menuitem', { name: 'Insert into chat: Relative path' }),
    );
    expect(view?.state.doc.toString()).toBe('Compare src/ with notes.');
    expect(draft).toHaveFocus();
    expect(screen.queryByRole('tablist', { name: 'Chat and file preview' })).toBeNull();
    expect(fetcher.mock.calls.some(([url]) => url.endsWith('/messages'))).toBe(false);
  });

  // Center tabs preserve the live draft and the still-open inspection when focus moves between them.
  it('switches between Chat and preview without rebuilding the draft or rereading the file', async () => {
    // Arrange a writable chat with a draft and an active source selection.
    const fetcher = openWorkbench({ writable: true });
    const draft = await screen.findByRole('textbox', { name: 'Instruction' });
    typeText(draft, 'Keep this draft');
    await openFile('main.go');
    fireEvent.click(await line(2));
    // Act and assert: Chat becomes visible while the preview is outside keyboard navigation.
    fireEvent.click(screen.getByRole('tab', { name: 'Chat' }));
    expect(screen.getByRole('tabpanel', { name: 'Chat' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Line 2' })).toBeNull();
    expect(screen.getByRole('textbox', { name: 'Instruction' })).toBe(draft);
    // Act and assert: returning to the same preview preserves the selected line and inspection.
    fireEvent.click(screen.getByRole('tab', { name: 'main.go' }));
    expect(await reference().findByText('src/main.go#L2')).toBeVisible();
    expect(fetcher.mock.calls.filter(([url]) => url.endsWith('/files/open'))).toHaveLength(1);
    // Act and assert: closing the preview restores the chat and keeps the editor contents.
    fireEvent.click(screen.getByRole('button', { name: 'Close preview' }));
    expect(screen.queryByRole('tab', { name: 'main.go' })).toBeNull();
    expect(EditorView.findFromDOM(draft)?.state.doc.toString()).toBe('Keep this draft');
  });

  // A second open replaces the single preview and suppresses stale actions immediately.
  it('clears selected lines and references while a replacement file loads', async () => {
    // Arrange a pending second inspection and select lines in the initial document.
    let deliver: (response: Response) => void = () => {};
    const delayed = new Promise<Response>((resolve) => {
      deliver = resolve;
    });
    openWorkbench({
      override: (url, init) =>
        url.pathname.endsWith('/files/open') && String(init?.body).includes('other.go')
          ? delayed
          : undefined,
    });
    await openFile('main.go');
    fireEvent.click(await line(1));
    fireEvent.click(await line(3), { shiftKey: true });
    expect(reference().getByText('src/main.go#L1-L3')).toBeVisible();
    // Act by selecting a different file while its daemon response is pending.
    await openFile('other.go');
    // Assert exactly one preview tab and no stale reference or selection actions.
    expect(screen.getAllByRole('tab')).toHaveLength(2);
    expect(screen.getByRole('tab', { name: 'other.go' })).toHaveAttribute('aria-selected', 'true');
    expect(reference().queryByText(/main.go/)).toBeNull();
    expect(reference().getByRole('button', { name: 'Copy' })).toBeDisabled();
    // Act and assert: completing the replacement starts with a whole-file reference.
    deliver(Response.json(inspect('other.go')));
    expect(await reference().findByText('src/other.go')).toBeVisible();
    expect(await line(1)).toHaveAttribute('aria-pressed', 'false');
  });

  // Markdown switches between rendered and selectable source, and nested navigation stays in one tab.
  it('clears Markdown line picks on Preview and follows a nested link with Back', async () => {
    // Arrange a Markdown file with a valid nested link.
    openWorkbench();
    await openFile('guide.md');
    const nested = await screen.findByRole('link', { name: 'Nested' });
    expect(screen.queryByRole('button', { name: 'Line 1' })).toBeNull();
    // Act and assert: raw source is selectable; returning to Preview clears it.
    fireEvent.click(screen.getByText('Raw', { exact: true }));
    fireEvent.click(await line(1));
    expect(reference().getByText('src/guide.md#L1')).toBeVisible();
    fireEvent.click(screen.getByText('Preview', { exact: true }));
    expect(await reference().findByText('src/guide.md')).toBeVisible();
    // Act: open the nested file, then go back in the same preview tab.
    expect(nested).not.toBeInTheDocument();
    fireEvent.click(await screen.findByRole('link', { name: 'Nested' }));
    expect(await reference().findByText('src/main.go')).toBeVisible();
    expect(await line(2)).toHaveAttribute('aria-pressed', 'false');
    fireEvent.click(screen.getByRole('button', { name: 'Back' }));
    // Assert the parent Markdown is rendered again without creating another tab.
    expect(await screen.findByRole('link', { name: 'Nested' })).toBeVisible();
    expect(screen.getAllByRole('tab')).toHaveLength(2);
  });

  // HTML reinspection on Raw-to-Preview reconciles the grant; source and references copy differently.
  it('refreshes HTML Preview and keeps contents copy separate from path copy', async () => {
    // Arrange two versions of an HTML file, and the real clipboard action with a stub transport.
    const write = clipboard();
    let version = 0;
    openWorkbench({
      override: (url, init) =>
        url.pathname.endsWith('/files/open') && String(init?.body).includes('page.html')
          ? Response.json({
              ...inspect('page.html', 'html', undefined, `html-${++version}`),
              text: '<p>Hello</p>',
            })
          : undefined,
    });
    await openFile('page.html');
    expect(await screen.findByTitle(htmlFrame)).toHaveAttribute(
      'src',
      '/api/v1/web/files/html-1/preview',
    );
    // Act and assert: raw line selection can copy the reference or copy the raw document.
    fireEvent.click(screen.getByText('Raw', { exact: true }));
    fireEvent.click(await line(1));
    fireEvent.click(reference().getByRole('button', { name: 'Copy' }));
    expect(write).toHaveBeenLastCalledWith('src/page.html#L1');
    fireEvent.click(screen.getByRole('button', { name: 'Copy file contents' }));
    expect(write).toHaveBeenLastCalledWith('<p>Hello</p>');
    // Act and assert: Preview uses the refreshed response and drops the line selection.
    fireEvent.click(screen.getByText('Preview', { exact: true }));
    await waitFor(() =>
      expect(screen.getByTitle(htmlFrame)).toHaveAttribute(
        'src',
        '/api/v1/web/files/html-2/preview',
      ),
    );
    expect(reference().getByText('src/page.html')).toBeVisible();
    expect(screen.getByRole('link', { name: 'Open in new tab' })).toHaveAttribute(
      'href',
      '/api/v1/web/files/html-2/preview',
    );
  });

  // Browser-open errors and expired downloads recover through the browser request, not the transcript.
  it('retries a browser-open error and recovers a failed download probe with a fresh grant', async () => {
    // Arrange a failing first open followed by successful inspections and a rejected download preflight.
    let opens = 0;
    const nativeDownload = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(() => {});
    const fetcher = openWorkbench({
      override: (url, init) => {
        if (url.pathname.endsWith('/files/open')) {
          opens++;
          if (opens === 1)
            return Response.json(
              { code: 'grant_invalid', error: 'The file cannot currently be opened.' },
              { status: 404 },
            );
          return Response.json(inspect('main.go', 'text', undefined, `renewed-${opens}`));
        }
        if (init?.method === 'HEAD') return new Response(null, { status: 404 });
        return undefined;
      },
    });
    await openFile('main.go');
    // Assert a blocked open disables references and gives recovery in this viewer.
    const failure = await screen.findByRole('alert');
    expect(failure).toHaveAttribute('data-code', 'grant_invalid');
    expect(within(failure).queryByText(/reopen the file link/i)).toBeNull();
    expect(reference().getByRole('button', { name: 'Copy' })).toBeDisabled();
    // Act and assert: Retry restores the reference, and download uses a fresh browser grant.
    fireEvent.click(within(failure).getByRole('button', { name: 'Retry' }));
    expect(await reference().findByText('src/main.go')).toBeVisible();
    fireEvent.click(screen.getByRole('link', { name: 'Download' }));
    await waitFor(() => expect(nativeDownload).toHaveBeenCalledOnce());
    expect(nativeDownload.mock.instances[0]).toHaveAttribute(
      'href',
      '/api/v1/web/files/renewed-3/content?download=true',
    );
    expect(
      fetcher.mock.calls.filter(
        ([url, init]) => url.includes('/files/renewed-') && init?.method !== 'HEAD',
      ),
    ).toHaveLength(0);
  });

  // Missing and unregistered checkouts never substitute another Project location.
  it.each([{ missing: true }, { unregistered: true }])(
    'offers an explicit host fallback for an unavailable checkout (%o)',
    async (options) => {
      // Arrange an unavailable registered checkout or observed-only task, both with a path hint.
      const fetcher = openWorkbench(options);
      // Act by choosing the explicit host browsing recovery.
      fireEvent.click(await row('Switch to File system'));
      // Assert the mode recovers to daemon home, without treating observed cwd as registered.
      expect(await row('notes')).toBeVisible();
      expect(inspector().queryByRole('button', { name: 'src' })).toBeNull();
      if (options.unregistered)
        expect(
          fetcher.mock.calls.some(
            ([url]) => url.includes('/files/tree') || url.includes('path=%2Fwork'),
          ),
        ).toBe(false);
    },
  );

  // Host path completion and history do not replace the independently opened center preview.
  it('uses the working directory, completes paths, opens typed files, and preserves both browser modes', async () => {
    // Arrange an expanded Project tree, then switch to File system for the first time.
    const fetcher = openWorkbench();
    fireEvent.click(await row('src'));
    await row('other.go');
    await switchMode('File system');
    expect(await row('host.go')).toBeVisible();
    expect(inspector().getByRole('button', { name: 'alpha-repo' })).toHaveAttribute(
      'aria-current',
      'location',
    );
    // Act and assert: Home, completion and returning to the typed path use the same breadcrumbs.
    fireEvent.click(await row('Home'));
    await row('notes');
    fireEvent.click(await row('Edit folder path'));
    const path = inspector().getByRole('combobox', { name: 'Host path' });
    fireEvent.change(path, { target: { value: '~/no' } });
    expect(await inspector().findByRole('option', { name: 'notes' })).toBeVisible();
    fireEvent.keyDown(path, { key: 'ArrowDown' });
    fireEvent.keyDown(path, { key: 'Tab' });
    expect(path).toHaveValue(`${notes}/`);
    fireEvent.keyDown(path, { key: 'Enter' });
    expect(await row('draft.txt')).toBeVisible();
    // Act and assert: an edited file path opens the file and keeps its containing directory active.
    fireEvent.click(await row('Edit folder path'));
    const file = inspector().getByRole('combobox', { name: 'Host path' });
    fireEvent.change(file, { target: { value: '~/notes/draft.txt' } });
    fireEvent.keyDown(file, { key: 'Enter' });
    expect(await screen.findByText(`${notes}/draft.txt`)).toBeVisible();
    expect(inspector().getByRole('button', { name: 'notes' })).toHaveAttribute(
      'aria-current',
      'location',
    );
    // Act and assert: host filtering is server-side when the folder listing is truncated.
    fireEvent.click(await row('Search'));
    fireEvent.change(inspector().getByRole('textbox', { name: 'Filter this folder' }), {
      target: { value: 'draft' },
    });
    await waitFor(() =>
      expect(
        fetcher.mock.calls.some(
          ([url]) => url.includes('prefix=draft') && !url.includes('dirs_only'),
        ),
      ).toBe(true),
    );
    // Act and assert: switching modes leaves the preview open and restores host filter and Project disclosure.
    await switchMode('Project');
    expect(await row('src')).toHaveAttribute('aria-expanded', 'true');
    expect(await row('other.go')).toBeVisible();
    await switchMode('File system');
    expect(inspector().getByRole('textbox', { name: 'Filter this folder' })).toHaveValue('draft');
    expect(reference().getByText(`${notes}/draft.txt`)).toBeVisible();
    // Act and assert: traverse history, Up, a breadcrumb, and persisted Recent folders.
    fireEvent.click(await row('Back'));
    const hostList = within(inspector().getByRole('region', { name: 'Host files' }));
    expect(await hostList.findByRole('button', { name: 'notes' })).toBeVisible();
    fireEvent.click(await row('Forward'));
    expect(await row('draft.txt')).toBeVisible();
    fireEvent.click(await row('Up'));
    expect(await hostList.findByRole('button', { name: 'notes' })).toBeVisible();
    fireEvent.click(await row('home'));
    await waitFor(() =>
      expect(inspector().getByRole('button', { name: 'home' })).toHaveAttribute(
        'aria-current',
        'location',
      ),
    );
    fireEvent.click(await row('Recent'));
    fireEvent.click(await screen.findByRole('menuitem', { name: notes }));
    expect(await row('draft.txt')).toBeVisible();
    expect(JSON.parse(localStorage.getItem(recentKey) ?? '[]')[0]).toBe(notes);
  });

  // External and archived chats retain Copy without offering insertion into a hidden or read-only editor.
  it.each([{ writable: false }, { writable: true, archived: true }])(
    'keeps reference copying in a read-only chat (%o)',
    async (options) => {
      // Arrange a read-only chat and its file inspector.
      const write = clipboard();
      openWorkbench(options);
      // Act: inspect the row actions, then open the file.
      const folder = await row('src');
      fireEvent.click(
        within(folder.parentElement as HTMLElement).getByRole('button', { name: 'File actions' }),
      );
      const copy = await screen.findByRole('menuitem', { name: 'Copy: Absolute path' });
      await waitFor(() => expect(copy).toBeVisible());
      expect(screen.queryByRole('menuitem', { name: /Insert into chat/ })).toBeNull();
      await openFile('main.go');
      // Assert Copy remains the primary bar action and writes the expected relative reference.
      expect(await reference().findByText('src/main.go')).toBeVisible();
      expect(reference().queryByRole('button', { name: 'Insert into chat' })).toBeNull();
      fireEvent.click(reference().getByRole('button', { name: 'Copy' }));
      expect(write).toHaveBeenLastCalledWith('src/main.go');
    },
  );

  // At narrow widths both open and row insertion dismiss the overlay, with focus restored after dismissal.
  it('dismisses the narrow Files overlay on open and on row Insert', async () => {
    // Arrange an editable chat with a floating inspector and draft.
    vi.stubGlobal('innerWidth', 390);
    openWorkbench({ writable: true });
    await connect();
    const draft = await screen.findByRole('textbox', { name: 'Instruction' });
    typeText(draft, 'See');
    const toggle = () => screen.getByRole('button', { name: 'Activity, Changes, and Files' });
    // Act and assert: opening a file dismisses the overlay and keeps the editor mounted.
    fireEvent.click(toggle());
    await openFile('main.go');
    expect(await reference().findByText('src/main.go')).toBeVisible();
    expect(screen.queryByRole('complementary', { name: 'Activity' })).toBeNull();
    expect(screen.getByRole('textbox', { name: 'Instruction' })).toBe(draft);
    // Act and assert: reopen on the previous tree and return focus from the row menu to the draft.
    fireEvent.click(toggle());
    const item = await row('other.go');
    fireEvent.click(
      within(item.parentElement as HTMLElement).getByRole('button', { name: 'File actions' }),
    );
    fireEvent.click(
      await screen.findByRole('menuitem', { name: 'Insert into chat: Relative path' }),
    );
    await waitFor(() => expect(draft).toHaveFocus());
    expect(screen.queryByRole('complementary', { name: 'Activity' })).toBeNull();
    expect(EditorView.findFromDOM(draft)?.state.doc.toString()).toBe('See src/other.go');
    expect(screen.getByRole('tab', { name: 'main.go' })).toHaveAttribute('aria-selected', 'true');
  });
});
