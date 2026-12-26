import { EditorView } from '@codemirror/view';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { board, boardTask, lane, stages } from '../test/board';
import { controls } from '../test/composer';
import { base, inspect, notes, openWorkbench, recentKey } from '../test/fileBrowser';
import { registerMonitorShellHooks } from '../test/monitorShell';
import { detail, StubEventSource } from '../test/shell';
import { connect, managed, ready, typeText } from '../test/workbench';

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
    const label = await reference().findByRole('button', { name: 'src/main.go#L2' });
    expect(label).toBeVisible();
    fireEvent.click(label);
    await waitFor(() =>
      expect(screen.getByText('src/main.go#L2', { selector: 'code' })).toBeVisible(),
    );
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
    expect(within(list).getByRole('status')).toBeVisible();
    list.scrollTop = 5;
    fireEvent.scroll(list);
    fireEvent.change(filter, { target: { value: 'no matches here' } });
    await waitFor(() => expect(within(list).queryByRole('button', { name: 'main.go' })).toBeNull());
    expect(await within(list).findByRole('status')).toBeVisible();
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

  // Desktop row insertion leaves center review before focusing the main draft.
  it('returns from desktop diff review to the focused draft on row Insert', async () => {
    // Arrange the editable chat behind the review, keeping the Files panel open.
    openWorkbench({
      path: '/tasks/orch-alpha?panel=files&root=base&diff=src/main.go',
      writable: true,
    });
    await connect();
    const folder = await row('src');
    // Act on the row menu without opening the folder.
    fireEvent.click(
      within(folder.parentElement as HTMLElement).getByRole('button', { name: 'File actions' }),
    );
    fireEvent.click(
      await screen.findByRole('menuitem', { name: 'Insert into chat: Relative path' }),
    );
    // Assert review no longer makes the draft inert and the reference is inserted there.
    const draft = await screen.findByRole('textbox', { name: 'Instruction' });
    await waitFor(() => {
      expect(draft.closest('[inert]')).toBeNull();
      expect(draft).toHaveFocus();
    });
    expect(EditorView.findFromDOM(draft)?.state.doc.toString()).toBe('src/');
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
    expect(await reference().findByRole('button', { name: 'src/main.go#L2' })).toBeVisible();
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
    expect(reference().getByRole('button', { name: 'src/main.go#L1-L3' })).toBeVisible();
    // Act by selecting a different file while its daemon response is pending.
    await openFile('other.go');
    // Assert exactly one preview tab and no stale reference or selection actions.
    expect(screen.getAllByRole('tab')).toHaveLength(2);
    expect(screen.getByRole('tab', { name: 'other.go' })).toHaveAttribute('aria-selected', 'true');
    expect(reference().queryByRole('button', { name: /main.go/ })).toBeNull();
    expect(reference().getByRole('button', { name: 'Copy' })).toBeDisabled();
    // Act and assert: completing the replacement starts with a whole-file reference.
    deliver(Response.json(inspect('other.go')));
    expect(await reference().findByRole('button', { name: 'src/other.go' })).toBeVisible();
    expect(await line(1)).toHaveAttribute('aria-pressed', 'false');
  });

  // Markdown switches between rendered and selectable source, and nested navigation stays in one tab.
  it.each([
    [undefined, 'L2'],
    [8, 'L2-L3'],
  ] as const)(
    'clears Markdown picks and follows a nested link with end %s',
    async (end, locator) => {
      // Arrange a single-line link or a range extending beyond the three-line file.
      const target = `main.go#L2${end ? `-L${end}` : ''}`;
      openWorkbench({
        override: (url, init) =>
          url.pathname.endsWith('/files/open') && String(init?.body).includes('guide.md')
            ? Response.json({
                ...inspect('guide.md', 'markdown'),
                text: `[Nested](${target})`,
                file_links: [
                  { token: 'nested-grant', raw_target: target, line_start: 2, line_end: end },
                ],
              })
            : undefined,
      });
      await openFile('guide.md');
      const nested = await screen.findByRole('link', { name: 'Nested' });
      expect(screen.queryByRole('button', { name: 'Line 1' })).toBeNull();
      // Act and assert: raw source is selectable; returning to Preview clears it.
      fireEvent.click(screen.getByText('Raw', { exact: true }));
      fireEvent.click(await line(1));
      expect(reference().getByRole('button', { name: 'src/guide.md#L1' })).toBeVisible();
      fireEvent.click(screen.getByText('Preview', { exact: true }));
      expect(await reference().findByRole('button', { name: 'src/guide.md' })).toBeVisible();
      // Act: open the nested file, then go back in the same preview tab.
      expect(nested).not.toBeInTheDocument();
      fireEvent.click(await screen.findByRole('link', { name: 'Nested' }));
      // Assert the incoming locator is an actionable selection and can be cleared.
      expect(
        await reference().findByRole('button', { name: `src/main.go#${locator}` }),
      ).toBeVisible();
      expect(await line(3)).toHaveAttribute('aria-pressed', end ? 'true' : 'false');
      const selected = await line(2);
      expect(selected).toHaveAttribute('aria-pressed', 'true');
      expect(screen.getByText(locator.replace('-L', '-'), { exact: true })).toBeVisible();
      fireEvent.click(reference().getByRole('button', { name: 'Clear line selection' }));
      expect(reference().getByRole('button', { name: 'src/main.go' })).toBeVisible();
      expect(selected).toHaveAttribute('aria-pressed', 'false');
      expect(screen.queryByText(locator.replace('-L', '-'), { exact: true })).toBeNull();
      expect(screen.getByRole('link', { name: 'Open in new tab' })).toHaveAttribute(
        'href',
        '/files/nested-grant',
      );
      fireEvent.click(screen.getByRole('button', { name: 'Back' }));
      // Assert the parent Markdown is rendered again without creating another tab.
      expect(await screen.findByRole('link', { name: 'Nested' })).toBeVisible();
      expect(screen.getAllByRole('tab')).toHaveLength(2);
    },
  );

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
    expect(reference().getByRole('button', { name: 'src/page.html' })).toBeVisible();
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
    expect(reference().getByRole('button', { name: 'Copy' })).toBeDisabled();
    // Act and assert: Retry restores the reference, and download uses a fresh browser grant.
    fireEvent.click(within(failure).getByRole('button', { name: 'Retry' }));
    expect(await reference().findByRole('button', { name: 'src/main.go' })).toBeVisible();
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

  // A failed download reinspection must not resurrect selected lines after Retry.
  it('clears the selection when a failed preflight is followed by a shorter file on Retry', async () => {
    // Arrange one browser open, a rejected download preflight and reinspection, and a shorter retry.
    let opens = 0;
    openWorkbench({
      override: (url, init) => {
        if (init?.method === 'HEAD') return new Response(null, { status: 404 });
        if (!url.pathname.endsWith('/files/open')) return undefined;
        opens++;
        if (opens === 2)
          return Response.json({ code: 'file_not_found', error: 'File removed' }, { status: 404 });
        const file = inspect('main.go');
        return Response.json(opens === 1 ? file : { ...file, text: 'replacement' });
      },
    });
    await openFile('main.go');
    fireEvent.click(await line(3));
    // Act and assert: failed reinspection disables the reference until Retry succeeds.
    fireEvent.click(screen.getByRole('link', { name: 'Download' }));
    const failure = await screen.findByRole('alert');
    expect(failure).toHaveAttribute('data-code', 'file_not_found');
    expect(reference().getByRole('button', { name: 'Copy' })).toBeDisabled();
    fireEvent.click(within(failure).getByRole('button', { name: 'Retry' }));
    // Assert the replacement is opened at whole-file scope, without a stale URL fragment.
    expect(await reference().findByRole('button', { name: 'src/main.go' })).toBeVisible();
    expect(await line(1)).toHaveAttribute('aria-pressed', 'false');
    expect(screen.queryByRole('button', { name: 'Line 3' })).toBeNull();
    expect(screen.getByRole('link', { name: 'Open in new tab' })).toHaveAttribute(
      'href',
      '/files/browser-grant',
    );
  });

  // A checkout failure during lazy expansion has the same recovery as a failed root.
  it('switches to File system when the checkout disappears during expansion', async () => {
    // Arrange a valid root and a child request that discovers a missing checkout.
    openWorkbench({
      writable: true,
      override: (url) =>
        url.pathname.endsWith('/files/tree') && url.searchParams.get('path') === 'src'
          ? Response.json({ code: 'missing_directory', error: 'Checkout removed' }, { status: 422 })
          : undefined,
    });
    const draft = await screen.findByRole('textbox', { name: 'Instruction' });
    typeText(draft, 'Keep my draft');
    // Act on the branch error's direct mode switch.
    fireEvent.click(await row('src'));
    const recovery = await row('Switch to File system');
    expect(inspector().queryByRole('button', { name: 'Retry' })).toBeNull();
    fireEvent.click(recovery);
    // Assert Host is available and the original chat draft is intact.
    expect(await row('host.go')).toBeVisible();
    expect(screen.getByRole('textbox', { name: 'Instruction' })).toBe(draft);
    expect(EditorView.findFromDOM(draft)?.state.doc.toString()).toBe('Keep my draft');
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

  // Only a resolved folder change dismisses the path editor after an unsuccessful submission.
  it('keeps an invalid typed path but dismisses completions when navigating Up', async () => {
    // Arrange Host in the notes folder and reject a typed location.
    openWorkbench({
      override: (url) =>
        url.pathname.endsWith('/fs/entries') && url.searchParams.get('path') === '/missing'
          ? Response.json({ code: 'not_found', error: 'Folder not found' }, { status: 404 })
          : undefined,
    });
    await switchMode('File system');
    fireEvent.click(await row('Home'));
    fireEvent.click(await row('notes'));
    await row('draft.txt');
    fireEvent.click(await row('Edit folder path'));
    const path = inspector().getByRole('combobox', { name: 'Host path' });
    // Act and assert: a failed submission retains the editable draft.
    fireEvent.change(path, { target: { value: '/missing' } });
    fireEvent.keyDown(path, { key: 'Enter' });
    expect(await inspector().findByText('Folder not found')).toBeVisible();
    expect(path).toHaveValue('/missing');
    expect(inspector().queryByRole('button', { name: 'draft.txt' })).toBeNull();
    expect(inspector().getByRole('button', { name: 'Return to previous folder' })).toBeVisible();
    // Act and assert: cancelling restores the last successful folder and clears its abandoned error.
    fireEvent.keyDown(path, { key: 'Escape' });
    expect(await row('notes')).toHaveAttribute('aria-current', 'location');
    expect(await row('draft.txt')).toBeVisible();
    expect(inspector().queryByRole('alert')).toBeNull();
    // Act: open a fresh completion popup and navigate to the parent instead.
    fireEvent.click(await row('Edit folder path'));
    const reopened = inspector().getByRole('combobox', { name: 'Host path' });
    fireEvent.change(reopened, { target: { value: '~/no' } });
    expect(await inspector().findByRole('option', { name: 'notes' })).toBeVisible();
    fireEvent.click(await row('Up'));
    // Assert the parent breadcrumbs replace the input and abandoned popup.
    expect(await row('lee')).toHaveAttribute('aria-current', 'location');
    expect(inspector().queryByRole('combobox', { name: 'Host path' })).toBeNull();
    expect(inspector().queryByRole('listbox', { name: 'Folder completions' })).toBeNull();
  });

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
    expect(await screen.findByRole('button', { name: `${notes}/draft.txt` })).toBeVisible();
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
    expect(reference().getByRole('button', { name: `${notes}/draft.txt` })).toBeVisible();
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
      expect(await reference().findByRole('button', { name: 'src/main.go' })).toBeVisible();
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
    expect(await reference().findByRole('button', { name: 'src/main.go' })).toBeVisible();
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

  // Narrow-screen preview insertion applies immediately without deferring until a later board close.
  it('inserts from a narrow center preview immediately and does not replay on board dismissal', async () => {
    // Arrange a narrow editable chat whose Files drawer is dismissed after opening main.go.
    vi.stubGlobal('innerWidth', 390);
    openWorkbench({
      writable: true,
      override: (url) => {
        if (url.pathname.endsWith('/board')) return Response.json(board([lane(boardTask)]));
        if (url.pathname.endsWith('/work-stages')) return Response.json({ stages });
        return undefined;
      },
    });
    await connect();
    const draft = await screen.findByRole('textbox', { name: 'Instruction' });
    typeText(draft, 'See');
    fireEvent.click(screen.getByRole('button', { name: 'Activity, Changes, and Files' }));
    await openFile('main.go');
    expect(await reference().findByRole('button', { name: 'src/main.go' })).toBeVisible();
    expect(screen.queryByRole('complementary', { name: 'Activity' })).toBeNull();

    // Act by inserting directly from the uncovered center preview.
    fireEvent.click(reference().getByRole('button', { name: 'Insert into chat' }));

    // Assert the draft updates immediately.
    expect(EditorView.findFromDOM(draft)?.state.doc.toString()).toBe('See src/main.go');
    expect(draft).toHaveFocus();

    // Act by replacing the draft with /compact and opening then dismissing Workspace board.
    const view = EditorView.findFromDOM(draft) as EditorView;
    act(() => {
      view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: '/compact' } });
    });
    const trigger = screen.getByRole('button', { name: 'Workspace board' });
    fireEvent.click(trigger);
    const frame = await screen.findByRole('region', { name: 'Workspace board' });
    fireEvent.keyDown(frame, { key: 'Escape' });
    await waitFor(() =>
      expect(screen.queryByRole('region', { name: 'Workspace board' })).toBeNull(),
    );
    await act(async () => {
      await new Promise((resolve) => requestAnimationFrame(resolve));
    });

    // Assert toggling Workspace board performs no stale deferred insertion.
    expect(view.state.doc.toString()).toBe('/compact');
  });

  // Returning from Workspace board to a center file preview keeps unseen chat outcomes unread until Chat is shown.
  it('does not acknowledge unread chat outcomes while hidden behind center file preview', async () => {
    // Arrange a visible chat, open a file preview, and prepare a later failed outcome cursor.
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
    const seenKey = 'subfleet:viewed:orch-alpha';
    let cursor = detail.cursor;
    let failedCursor: number | undefined;
    openWorkbench({
      writable: true,
      override: (url) => {
        if (url.pathname.endsWith('/board'))
          return Response.json(
            board([lane({ ...boardTask, id: 'orch-alpha' })], {
              counts: { ...board().counts, unstaged: 1 },
            }),
          );
        if (url.pathname.endsWith('/work-stages')) return Response.json({ stages });
        if (url.pathname.endsWith('/outcomes'))
          return Response.json({
            outcomes: [
              {
                id: 'orch-alpha',
                cursor,
                ...(failedCursor ? { failure_cursor: failedCursor } : {}),
              },
            ],
          });
        if (url.pathname.endsWith('/tasks/orch-alpha') && failedCursor)
          return Response.json({
            ...managed,
            task: { ...managed.task, origin: 'registered', physical_cwd: base },
            cursor,
          });
        return undefined;
      },
    });
    await connect();
    const stream = StubEventSource.instances.at(-1);
    if (!stream) throw new Error('Missing stream instance');
    await waitFor(() => expect(localStorage.getItem(seenKey)).toBe(String(detail.cursor)));
    await openFile('main.go');
    expect(await screen.findByRole('tab', { name: 'main.go' })).toHaveAttribute(
      'aria-selected',
      'true',
    );

    // Act by opening Board, delivering a newer failure, and closing Board back to the file preview.
    const trigger = screen.getByRole('button', { name: 'Workspace board' });
    fireEvent.click(trigger);
    await screen.findByRole('region', { name: 'Workspace board' });
    cursor = detail.cursor + 1;
    failedCursor = cursor;
    act(() => {
      stream.emitEvent('task_changed', { task_id: 'orch-alpha' });
      stream.emitEvent('fleet_changed', {});
    });
    const boardScope = within(screen.getByRole('region', { name: 'Workspace board' }));
    expect(await boardScope.findByRole('img', { name: 'Failed' })).toBeVisible();
    fireEvent.click(boardScope.getByRole('button', { name: 'Close workspace board' }));
    await waitFor(() =>
      expect(screen.queryByRole('region', { name: 'Workspace board' })).toBeNull(),
    );

    // Assert the unread failure survives while preview covers Chat.
    expect(localStorage.getItem(seenKey)).toBe(String(detail.cursor));

    // Act by reopening Board to verify the unread marker, then closing Board and selecting Chat.
    fireEvent.click(trigger);
    const reopened = within(await screen.findByRole('region', { name: 'Workspace board' }));
    expect(await reopened.findByRole('img', { name: 'Failed' })).toBeVisible();
    fireEvent.click(reopened.getByRole('button', { name: 'Close workspace board' }));
    await waitFor(() =>
      expect(screen.queryByRole('region', { name: 'Workspace board' })).toBeNull(),
    );
    fireEvent.click(screen.getByRole('tab', { name: 'Chat' }));

    // Assert selecting the Chat tab acknowledges the unseen failure cursor.
    await waitFor(() => expect(localStorage.getItem(seenKey)).toBe(String(cursor)));
  });

  // Inserting a file reference after /compact keeps argument validation active, while pointer compaction preserves a reference draft.
  it('enforces /compact validation on inserted references and preserves a reference draft on pointer compaction', async () => {
    // Arrange a compaction-capable chat with context usage and an open file preview.
    const mutations: string[] = [];
    let settledOperation: string | undefined;
    const compactManaged = {
      ...managed,
      task: {
        ...managed.task,
        origin: 'registered' as const,
        physical_cwd: base,
      },
      chat: {
        ...ready,
        context_usage: { used_tokens: 12000, limit_tokens: 32000 },
        controls: {
          ...controls,
          compact: true,
          can_compact: true,
          queue: [],
          commands: [],
        },
      },
    };
    openWorkbench({
      writable: true,
      override: (url, init) => {
        if (init?.method === 'POST' && url.pathname.includes('/tasks/orch-alpha/')) {
          mutations.push(url.pathname);
          const body = JSON.parse(String(init.body ?? '{}')) as { operation_id?: string };
          return Response.json(
            {
              task_id: 'orch-alpha',
              epoch: 1,
              kind: 'compact',
              operation_id: body.operation_id ?? 'op-compact',
              disposition: 'admitted',
            },
            { status: 202 },
          );
        }
        if (url.pathname.includes('/operations/')) {
          const operationId = url.pathname.split('/').at(-1) ?? 'op-compact';
          settledOperation = operationId;
          return Response.json({
            task_id: 'orch-alpha',
            epoch: 1,
            kind: 'compact',
            operation_id: operationId,
            disposition: 'completed',
          });
        }
        if (url.pathname.endsWith('/tasks/orch-alpha')) return Response.json(compactManaged);
        return undefined;
      },
    });
    await connect();
    const draft = await screen.findByRole('textbox', { name: 'Instruction' });
    await openFile('main.go');
    expect(await reference().findByRole('button', { name: 'src/main.go' })).toBeVisible();

    // Act by inserting a preview reference onto /compact without submitting.
    typeText(draft, '/compact');
    fireEvent.click(reference().getByRole('button', { name: 'Insert into chat' }));

    // Assert /compact rejects trailing file references and never sends a prompt.
    const view = EditorView.findFromDOM(draft) as EditorView;
    expect(view.state.doc.toString()).toBe('/compact src/main.go');
    expect(await screen.findByText('/compact does not take arguments.')).toBeVisible();
    expect(screen.getByRole('button', { name: /^Compact\b/ })).toBeDisabled();
    expect(mutations).toEqual([]);

    // Act by replacing the draft with a regular prompt + reference and confirming pointer compaction.
    act(() => {
      view.dispatch({
        changes: { from: 0, to: view.state.doc.length, insert: 'Review src/main.go' },
      });
    });
    fireEvent.mouseEnter(screen.getByRole('meter', { name: 'Context window' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Compact context' }));
    fireEvent.click(await screen.findByRole('button', { name: 'Compact' }));

    // Assert pointer compaction settles through the receipt poll without erasing the reference-bearing draft.
    await waitFor(() => expect(mutations).toEqual(['/api/v1/web/tasks/orch-alpha/compact']));
    await waitFor(() => expect(settledOperation).toBeDefined(), { timeout: 4000 });
    expect(view.state.doc.toString()).toBe('Review src/main.go');
  });
});
