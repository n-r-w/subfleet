import { EditorView } from '@codemirror/view';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { checkoutState } from '../components/changes/fixtures.testdata';
import {
  base,
  inspect,
  inspector,
  line,
  notes,
  openFile,
  openWorkbench,
  queryLine,
  recentKey,
  row,
  switchMode,
} from '../test/fileBrowser';
import { registerMonitorShellHooks } from '../test/monitorShell';
import { connect, typeText } from '../test/workbench';

// Scopes controls rendered inside the unified center stage.
const stage = () => within(screen.getByRole('region', { name: 'Inspection' }));
// Installs the clipboard used by the real copy hooks.
function clipboard() {
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal('navigator', Object.create(navigator, { clipboard: { value: { writeText } } }));
  return writeText;
}
// Distinguishes the HTML frame from the filename tooltip.
const htmlFrame = (title: string, element: Element | null) =>
  title === 'page.html' && element instanceof HTMLIFrameElement;

/** Chooses one reference from the viewer header's copy menu. */
async function copyHeaderReference(mode: 'relative' | 'absolute', lines = false) {
  fireEvent.click(
    await stage().findByRole('button', { name: lines ? 'Copy line reference' : 'Copy file path' }),
  );
  fireEvent.click(
    await screen.findByRole('menuitem', {
      name: `Copy ${mode} ${lines ? 'line reference' : 'path'}`,
    }),
  );
}

registerMonitorShellHooks();
beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
});

describe('Workbench Files', () => {
  // The right inspector lazily expands a directory and opens the unified center stage.
  it('expands project folders, opens the unified center stage, and copies selected line ranges from the header', async () => {
    // Arrange the selected registered chat at its Files URL.
    const write = clipboard();
    const fetcher = openWorkbench();
    // Act and assert: the child fetch begins only after expanding its parent.
    const folder = await row('src');
    expect(fetcher.mock.calls.some(([url]) => url.includes('path=src'))).toBe(false);
    fireEvent.click(folder);
    fireEvent.click(await row('main.go'));
    // Assert the stage identifies the file by its project path and retains the absolute tooltip.
    expect(await stage().findByTitle(`${base}/src/main.go`)).toHaveTextContent(/^src\/main\.go$/);
    expect(screen.queryByRole('tablist', { name: 'Chat and file preview' })).toBeNull();
    expect(screen.queryByRole('group', { name: 'File reference' })).toBeNull();
    await copyHeaderReference('relative');
    expect(write).toHaveBeenLastCalledWith('src/main.go');
    await copyHeaderReference('absolute');
    expect(write).toHaveBeenLastCalledWith(`${base}/src/main.go`);
    // Act and assert: multi-line Shift+Click selection updates the header chip and copied paths.
    fireEvent.click(await line(1));
    fireEvent.click(await line(3), { shiftKey: true });
    expect(stage().getByRole('button', { name: 'L1-3' })).toBeVisible();
    await copyHeaderReference('relative', true);
    expect(write).toHaveBeenLastCalledWith('src/main.go#L1-L3');
    await copyHeaderReference('absolute', true);
    expect(write).toHaveBeenLastCalledWith(`${base}/src/main.go#L1-L3`);
    expect(stage().getByRole('link', { name: 'Open in new tab' })).toHaveAttribute(
      'href',
      `/files/browser-grant?base=${encodeURIComponent(base)}#L1-L3`,
    );
    expect(
      fetcher.mock.calls.filter(
        ([url]) => url.includes('/files/browser-grant') && !url.endsWith('/blame/status'),
      ),
    ).toHaveLength(0);
    // Act on the source line after selecting lines in reverse order.
    fireEvent.click(await line(3));
    fireEvent.click(await line(2), { shiftKey: true });
    const gutter = await line(2);
    const source = within(stage().getByRole('textbox')).getByText('third');
    expect(fireEvent.contextMenu(source, { button: 2 })).toBe(false);
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy relative line reference' }));
    // Assert the relative reference uses ascending line numbers.
    expect(write).toHaveBeenLastCalledWith('src/main.go#L2-L3');
    // Act through the highlighted gutter.
    expect(fireEvent.contextMenu(gutter, { button: 2 })).toBe(false);
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy absolute line reference' }));
    // Assert the absolute reference covers the same lines.
    expect(write).toHaveBeenLastCalledWith(`${base}/src/main.go#L2-L3`);
    // Act by copying the selection from the gutter context menu.
    fireEvent.contextMenu(gutter, { button: 2 });
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy contents' }));
    // Assert only the selected lines are copied and remain selected.
    expect(write).toHaveBeenLastCalledWith('second\nthird');
    const selectedLines = stage().getByRole('textbox').querySelectorAll('.cm-line');
    expect(selectedLines[1]).toHaveClass('sf-line-target');
    expect(selectedLines[2]).toHaveClass('sf-line-target');
    expect(fireEvent.contextMenu(await line(1), { button: 2 })).toBe(true);
    // Act through the original toolbar.
    fireEvent.click(stage().getByRole('button', { name: 'Copy file contents' }));
    // Assert the toolbar still copies the whole file.
    expect(write).toHaveBeenLastCalledWith('first\nsecond\nthird');
    // Act and assert: clearing selection removes the chip and restores whole-file copying.
    fireEvent.click(stage().getByRole('button', { name: 'Clear line selection' }));
    expect(stage().queryByRole('button', { name: 'L2-3' })).toBeNull();
    expect(fireEvent.contextMenu(source, { button: 2 })).toBe(true);
    await copyHeaderReference('relative');
    expect(write).toHaveBeenLastCalledWith('src/main.go');
  });

  // Both filters navigate visible matches without leaving the text field.
  it.each([
    ['Project', 'Search project files', 'main', 'main.go'],
    ['File system', 'Filter this folder', 's', 'host.go'],
  ] as const)('opens a keyboard match in %s', async (mode, label, query, name) => {
    // Arrange a ready listing and type in its filter.
    openWorkbench();
    await row('src');
    if (mode === 'File system') await switchMode(mode);
    fireEvent.click(await row('Search'));
    const filter = inspector().getByRole('textbox', { name: label });
    fireEvent.change(filter, { target: { value: query } });
    const file = await row(name);
    // Act and assert: Down starts at the first result and Up wraps to the last.
    fireEvent.keyDown(filter, { key: 'ArrowDown' });
    const first = mode === 'Project' ? file : await row('src');
    expect(first.id).not.toBe('');
    expect(filter).toHaveAttribute('aria-activedescendant', first.id);
    fireEvent.keyDown(filter, { key: 'ArrowUp' });
    expect(filter).toHaveFocus();
    expect(filter).toHaveAttribute('aria-activedescendant', file.id);
    // Act and assert: Enter opens the indicated file.
    fireEvent.keyDown(filter, { key: 'Enter' });
    expect(await line(1)).toBeVisible();
    expect(file).toHaveAttribute('aria-current', 'true');
  });

  // Ranked search preserves the expanded tree and its separate offset.
  it('shows parent context and restores the expanded tree with ignored entries after search', async () => {
    // Arrange an expanded tree and track membership-only requests.
    const membership: [string | null, string | null][] = [];
    openWorkbench({
      override: (url) => {
        if (/\/files\/(tree|search)$/.test(url.pathname))
          membership.push([
            url.searchParams.get('include_ignored'),
            url.searchParams.get('membership_only'),
          ]);
        return undefined;
      },
    });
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
    // Act and assert: editing invalidates the keyboard target before the next response.
    fireEvent.keyDown(filter, { key: 'ArrowDown' });
    fireEvent.change(filter, { target: { value: 'no matches here' } });
    fireEvent.keyDown(filter, { key: 'Enter' });
    expect(filter).not.toHaveAttribute('aria-activedescendant');
    expect(screen.queryByRole('region', { name: 'Inspection' })).toBeNull();
    await waitFor(() => expect(within(list).queryByRole('button', { name: 'main.go' })).toBeNull());
    expect(await within(list).findByRole('status')).toBeVisible();
    // Act and assert: Escape restores the expanded tree and its speed-independent position.
    fireEvent.keyDown(filter, { key: 'Escape' });
    expect(await row('src')).toHaveAttribute('aria-expanded', 'true');
    expect(await row('other.go')).toBeVisible();
    expect(list.scrollTop).toBe(73);
    // Assert unclassified ignored paths are admitted without an extra interaction.
    expect(await row('ignored.txt')).toBeVisible();
    expect(membership.length).toBeGreaterThan(1);
    expect(membership.every(([ignored, only]) => ignored === 'true' && only === 'true')).toBe(true);
  });

  // Refresh refetches mounted folders in place without unmounting rows or resetting scrollTop.
  it('preserves scroll position and expanded DOM across Refresh in Project and File system modes', async () => {
    // Arrange an expanded Project tree scrolled down, and track tree fetches.
    let rootFetches = 0;
    let hostFetches = 0;
    openWorkbench({
      override: (url) => {
        if (url.pathname.endsWith('/files/tree') && !url.searchParams.get('path')) rootFetches++;
        if (url.pathname.endsWith('/fs/entries') && !url.searchParams.get('dirs_only'))
          hostFetches++;
        return undefined;
      },
    });
    const folder = await row('src');
    fireEvent.click(folder);
    const child = await row('main.go');
    const list = inspector().getByRole('region', { name: 'Project files' });
    list.scrollTop = 140;
    fireEvent.scroll(list);
    const fetchesBefore = rootFetches;

    // Act by clicking Refresh in Project mode.
    fireEvent.click(await row('Refresh'));
    await waitFor(() => expect(rootFetches).toBeGreaterThan(fetchesBefore));

    // Assert the tree stayed mounted and kept the exact scroll offset.
    expect(await row('main.go')).toBe(child);
    expect(list.scrollTop).toBe(140);

    // Act: switch to File system, scroll down, and click Refresh.
    await switchMode('File system');
    const hostFile = await row('host.go');
    const hostList = inspector().getByRole('region', { name: 'Host files' });
    hostList.scrollTop = 95;
    fireEvent.scroll(hostList);
    const hostBefore = hostFetches;
    fireEvent.click(await row('Refresh'));
    await waitFor(() => expect(hostFetches).toBeGreaterThan(hostBefore));

    // Assert the host list stayed mounted and kept its scroll offset.
    expect(await row('host.go')).toBe(hostFile);
    expect(hostList.scrollTop).toBe(95);
  });

  // Context actions use the clicked entry without changing the inspected file.
  it('copies folder and file references by right-click without opening either', async () => {
    // Arrange a writable chat.
    const write = clipboard();
    openWorkbench({ writable: true });
    await connect();
    for (const [name, path] of [
      ['src', 'src/'],
      ['main.go', 'src/main.go'],
    ] as const) {
      // Act on the row rather than its trailing button.
      if (name === 'main.go') fireEvent.click(await row('src'));
      const target = await row(name);
      expect(fireEvent.contextMenu(target, { button: 2 })).toBe(false);
      fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy relative path' }));
      // Assert the correct reference was copied without navigation.
      expect(write).toHaveBeenLastCalledWith(path);
      expect(await row('src')).toHaveAttribute('aria-expanded', String(name === 'main.go'));
      expect(screen.queryByRole('region', { name: 'Inspection' })).toBeNull();
    }
  });

  // The root row supports opening the directory but has no relative reference to itself.
  it('offers editor actions and omits Copy relative path on the project root row', async () => {
    // Arrange an editable chat and inspect both the project root row and a child folder row.
    const write = clipboard();
    openWorkbench({ writable: true });
    await connect();
    const rootHeader = document.querySelector<HTMLElement>('.sf-files-root');
    if (!rootHeader) throw new Error('Missing project root header');
    const rootMenu = within(rootHeader).getByRole('button', { name: 'File actions' });

    // Act and assert: the project root exposes the launcher and absolute path copy only.
    fireEvent.click(rootMenu);
    expect(await screen.findByRole('menuitem', { name: 'Open in VS Code' })).toBeInTheDocument();
    const rootAbs = await screen.findByRole('menuitem', { name: 'Copy absolute path' });
    expect(screen.queryByRole('menuitem', { name: 'Copy relative path' })).toBeNull();
    expect(screen.queryByRole('menuitem', { name: /Insert into chat/ })).toBeNull();
    fireEvent.click(rootAbs);
    expect(write).toHaveBeenLastCalledWith(`${base}/`);

    // Act and assert: a child folder offers both Copy relative path and Copy absolute path without expanding.
    const folder = await row('src');
    const childMenu = within(folder.parentElement as HTMLElement).getByRole('button', {
      name: 'File actions',
    });
    fireEvent.click(childMenu);
    const childRel = await screen.findByRole('menuitem', { name: 'Copy relative path' });
    expect(screen.queryByRole('menuitem', { name: /Insert into chat/ })).toBeNull();
    fireEvent.click(childRel);
    expect(write).toHaveBeenLastCalledWith('src/');
    expect(folder).toHaveAttribute('aria-expanded', 'false');

    fireEvent.click(childMenu);
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy absolute path' }));
    expect(write).toHaveBeenLastCalledWith(`${base}/src/`);
  });

  // Opening and closing the center stage keeps the underlying chat and live draft untouched.
  it('keeps the live draft mounted while opening, inspecting, and closing the center stage', async () => {
    // Arrange a writable chat with an active draft.
    openWorkbench({ writable: true });
    const draft = await screen.findByRole('textbox', { name: 'Instruction' });
    typeText(draft, 'Keep this draft');

    // Act by opening a file in the center stage, then closing it.
    await openFile('main.go');
    expect(await stage().findByRole('button', { name: 'Copy file path' })).toBeVisible();
    fireEvent.click(stage().getByRole('button', { name: 'Back' }));

    // Assert the stage closes cleanly and the live draft editor remained mounted intact.
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Inspection' })).toBeNull());
    expect(screen.getByRole('textbox', { name: 'Instruction' })).toBe(draft);
    expect(EditorView.findFromDOM(draft)?.state.doc.toString()).toBe('Keep this draft');
  });

  // Clicking the active browser root again dismisses it before the inspection response arrives.
  it('toggles the same Files entry closed during loading', async () => {
    // Arrange a Files inspection waiting on its response.
    let complete!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => {
      complete = resolve;
    });
    openWorkbench({
      override: (url) => (url.pathname.endsWith('/files/open') ? pending : undefined),
    });

    // Act by opening and immediately selecting the same row again.
    await openFile('main.go');
    expect(stage().getByRole('button', { name: 'Back' })).toBeVisible();
    expect(stage().queryByRole('button', { name: 'Close' })).not.toBeInTheDocument();
    fireEvent.click(await row('main.go'));
    await act(async () => complete(Response.json(inspect('main.go'))));

    // Assert a late response cannot reopen the dismissed stage.
    expect(screen.queryByRole('region', { name: 'Inspection' })).not.toBeInTheDocument();
  });

  // A second open replaces the stage content and suppresses stale copy actions while loading.
  it('clears selected lines and path copy actions while a replacement file loads', async () => {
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
    expect(stage().getByRole('button', { name: 'L1-3' })).toBeVisible();

    // Act by selecting a different file while its daemon response is pending.
    await openFile('other.go');

    // Assert no stale selection or main.go copy buttons remain during the pending load.
    expect(stage().queryByRole('button', { name: 'L1-3' })).toBeNull();
    expect(stage().queryByRole('button', { name: 'Copy file path' })).toBeNull();
    expect(stage().queryByRole('button', { name: 'Copy line reference' })).toBeNull();

    // Act and assert: completing the replacement starts at whole-file scope.
    deliver(Response.json(inspect('other.go')));
    fireEvent.click(await stage().findByRole('button', { name: 'Copy file path' }));
    expect(await screen.findByRole('menuitem', { name: 'Copy relative path' })).toHaveTextContent(
      'src/other.go',
    );
    expect(await line(1)).toBeVisible();
    expect(document.querySelectorAll('.cm-line.sf-line-target')).toHaveLength(0);
  });

  // Markdown switches between rendered and selectable source, and nested navigation stays in one stage.
  it.each([
    [undefined, 'L2'],
    [8, 'L2-L3'],
  ] as const)(
    'clears Markdown picks and follows a nested link with end %s',
    async (end, locator) => {
      // Arrange a single-line link or a range extending beyond the three-line file.
      const write = clipboard();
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
      expect(queryLine(1)).toBeNull();

      // Act and assert: raw source is selectable; returning to Preview clears it.
      fireEvent.click(stage().getByText('Raw', { exact: true }));
      fireEvent.click(await line(1));
      await copyHeaderReference('relative', true);
      expect(write).toHaveBeenLastCalledWith('src/guide.md#L1');
      fireEvent.click(stage().getByText('Preview', { exact: true }));
      await copyHeaderReference('relative');
      expect(write).toHaveBeenLastCalledWith('src/guide.md');

      // Act: open the nested file, then go back in the same stage.
      expect(nested).not.toBeInTheDocument();
      fireEvent.click(await screen.findByRole('link', { name: 'Nested' }));

      // Assert the incoming locator is an actionable selection and can be cleared.
      const chipText = locator.replace('-L', '-');
      expect(await stage().findByRole('button', { name: chipText })).toBeVisible();
      const lines = stage().getByRole('textbox').querySelectorAll('.cm-line');
      if (end) expect(lines[2]).toHaveClass('sf-line-target');
      else expect(lines[2]).not.toHaveClass('sf-line-target');
      expect(lines[1]).toHaveClass('sf-line-target');
      await copyHeaderReference('relative', true);
      expect(write).toHaveBeenLastCalledWith(`src/main.go#${locator}`);
      fireEvent.click(stage().getByRole('button', { name: 'Clear line selection' }));
      expect(stage().queryByRole('button', { name: chipText })).toBeNull();
      expect(lines[1]).not.toHaveClass('sf-line-target');
      expect(stage().getByRole('link', { name: 'Open in new tab' })).toHaveAttribute(
        'href',
        `/files/nested-grant?base=${encodeURIComponent(base)}`,
      );
      fireEvent.click(stage().getByRole('button', { name: 'Back' }));

      // Assert the parent Markdown is rendered again in the same stage.
      expect(await screen.findByRole('link', { name: 'Nested' })).toBeVisible();
    },
  );

  // HTML reinspection on Raw-to-Preview reconciles the grant; source and path copy stay separate.
  it('refreshes HTML Preview and keeps contents copy separate from path copy', async () => {
    // Arrange two versions of an HTML file and a real clipboard spy.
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
    // Act and assert: raw line selection copies path+line or raw document contents separately.
    fireEvent.click(stage().getByText('Raw', { exact: true }));
    fireEvent.click(await line(1));
    await copyHeaderReference('relative', true);
    expect(write).toHaveBeenLastCalledWith('src/page.html#L1');
    fireEvent.click(stage().getByRole('button', { name: 'Copy file contents' }));
    expect(write).toHaveBeenLastCalledWith('<p>Hello</p>');
    fireEvent.contextMenu(await line(1), { button: 2 });
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy relative line reference' }));
    expect(write).toHaveBeenLastCalledWith('src/page.html#L1');
    fireEvent.contextMenu(await line(1), { button: 2 });
    await screen.findByRole('menuitem', { name: 'Copy contents' });
    // Act by switching back to Preview.
    fireEvent.click(stage().getByText('Preview', { exact: true }));
    // Assert the refreshed preview replaces the selection and menu.
    await waitFor(() =>
      expect(screen.getByTitle(htmlFrame)).toHaveAttribute(
        'src',
        '/api/v1/web/files/html-2/preview',
      ),
    );
    expect(screen.queryByRole('menu', { name: 'Highlighted line actions' })).toBeNull();
    await copyHeaderReference('relative');
    expect(write).toHaveBeenLastCalledWith('src/page.html');
    expect(stage().getByRole('link', { name: 'Open in new tab' })).toHaveAttribute(
      'href',
      '/api/v1/web/files/html-2/preview',
    );
  });

  // Browser-open errors and expired downloads recover through the browser request.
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
    // Assert a blocked open offers Retry directly inside the stage.
    const failure = await screen.findByRole('alert');
    expect(failure).toHaveAttribute('data-code', 'grant_invalid');
    expect(stage().queryByRole('button', { name: 'Copy line reference' })).toBeNull();
    // Act and assert: Retry restores path copy controls, and download uses a fresh browser grant.
    fireEvent.click(within(failure).getByRole('button', { name: 'Retry' }));
    expect(await stage().findByRole('button', { name: 'Copy file path' })).toBeVisible();
    fireEvent.click(stage().getByRole('link', { name: 'Download' }));
    await waitFor(() => expect(nativeDownload).toHaveBeenCalledOnce());
    expect(nativeDownload.mock.instances[0]).toHaveAttribute(
      'href',
      '/api/v1/web/files/renewed-3/content?download=true',
    );
    expect(
      fetcher.mock.calls.filter(
        ([url, init]) =>
          url.includes('/files/renewed-') &&
          init?.method !== 'HEAD' &&
          !url.endsWith('/blame/status'),
      ),
    ).toHaveLength(0);
  });

  // A failed reinspection retains the snapshot; a shorter replacement drops the out-of-bounds selection.
  it('clears the selection when a failed preflight is followed by a shorter file on Refresh', async () => {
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
    // Act and assert: failed reinspection labels the snapshot until Refresh succeeds.
    fireEvent.click(stage().getByRole('link', { name: 'Download' }));
    const failure = await screen.findByRole('alert');
    expect(failure).toHaveAttribute('data-code', 'file_not_found');
    expect(failure).toHaveTextContent('File is out of date');
    fireEvent.click(within(failure).getByRole('button', { name: 'Refresh' }));
    // Assert the replacement opens at whole-file scope, without a stale URL fragment.
    expect(await stage().findByRole('button', { name: 'Copy file path' })).toBeVisible();
    expect(await line(1)).toBeVisible();
    expect(document.querySelectorAll('.cm-line.sf-line-target')).toHaveLength(0);
    expect(queryLine(3)).toBeNull();
    expect(stage().getByRole('link', { name: 'Open in new tab' })).toHaveAttribute(
      'href',
      `/files/browser-grant?base=${encodeURIComponent(base)}`,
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

  // Host path completion and history keep the center stage independent and omit relative copy outside the project.
  it('uses the working directory, completes paths, opens typed files in the stage, and preserves both browser modes', async () => {
    // Arrange an expanded Project tree, then switch to File system for the first time.
    const write = clipboard();
    const fetcher = openWorkbench();
    fireEvent.click(await row('src'));
    await row('other.go');
    await switchMode('File system');
    const hostFile = await row('host.go');
    expect(hostFile).toBeVisible();
    // Act and assert: a File system row launches using the host path without opening a preview.
    const launch = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    fireEvent.contextMenu(hostFile, { button: 2 });
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Open in VS Code' }));
    expect(launch.mock.contexts.at(-1)).toHaveAttribute('href', `vscode://file${base}/host.go`);
    expect(screen.queryByRole('region', { name: 'Inspection' })).toBeNull();
    launch.mockRestore();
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
    // Act and assert: an edited file path opens in the stage with absolute-only path copy (outside project).
    fireEvent.click(await row('Edit folder path'));
    const file = inspector().getByRole('combobox', { name: 'Host path' });
    fireEvent.change(file, { target: { value: '~/notes/draft.txt' } });
    fireEvent.keyDown(file, { key: 'Enter' });
    const hostStage = within(await screen.findByRole('region', { name: 'Inspection' }));
    fireEvent.click(await hostStage.findByRole('button', { name: 'Copy file path' }));
    const absItem = await screen.findByRole('menuitem', { name: 'Copy absolute path' });
    expect(screen.queryByRole('menuitem', { name: 'Copy relative path' })).toBeNull();
    fireEvent.click(absItem);
    expect(write).toHaveBeenLastCalledWith(`${notes}/draft.txt`);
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
    // Act and assert: switching modes leaves the stage open and restores host filter and Project disclosure.
    await switchMode('Project');
    expect(await row('src')).toHaveAttribute('aria-expanded', 'true');
    expect(await row('other.go')).toBeVisible();
    await switchMode('File system');
    expect(inspector().getByRole('textbox', { name: 'Filter this folder' })).toHaveValue('draft');
    expect(stage().getByRole('button', { name: 'Copy file path' })).toBeVisible();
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

  // External and archived chats can open or copy paths without changing the chat.
  it.each([{ writable: false }, { writable: true, archived: true }])(
    'keeps file path actions available in a read-only chat (%o)',
    async (options) => {
      // Arrange a read-only chat and its file inspector.
      const write = clipboard();
      openWorkbench(options);
      // Act: inspect the row actions, then open the file in the center stage.
      const folder = await row('src');
      fireEvent.click(
        within(folder.parentElement as HTMLElement).getByRole('button', { name: 'File actions' }),
      );
      const copy = await screen.findByRole('menuitem', { name: 'Copy absolute path' });
      await waitFor(() => expect(copy).toBeVisible());
      expect(screen.getByRole('menuitem', { name: 'Open in VS Code' })).toBeVisible();
      expect(screen.queryByRole('menuitem', { name: /Insert into chat/ })).toBeNull();
      fireEvent.click(copy);
      await openFile('main.go');
      // Assert the header exposes relative copy and writes the expected relative path.
      await copyHeaderReference('relative');
      expect(write).toHaveBeenLastCalledWith('src/main.go');
    },
  );

  // At narrow widths opening a file dismisses the floating Files overlay and opens the center stage.
  it('dismisses the narrow Files overlay when opening a file in the center stage', async () => {
    // Arrange an editable chat with a floating inspector and draft.
    vi.stubGlobal('innerWidth', 390);
    openWorkbench({ writable: true });
    await connect();
    const draft = await screen.findByRole('textbox', { name: 'Instruction' });
    typeText(draft, 'See');
    const toggle = () =>
      screen.getByRole('button', { name: 'Activity, Changes, Files, and Terminal' });
    // Act and assert: opening a file dismisses the overlay and opens the unified stage.
    fireEvent.click(toggle());
    await openFile('main.go');
    expect(await stage().findByRole('button', { name: 'Copy file path' })).toBeVisible();
    expect(screen.queryByRole('complementary', { name: 'Inspector' })).toBeNull();
    expect(screen.getByRole('textbox', { name: 'Instruction' })).toBe(draft);
    // Act and assert: closing the stage returns straight to the intact draft.
    fireEvent.click(stage().getByRole('button', { name: 'Back' }));
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Inspection' })).toBeNull());
    expect(EditorView.findFromDOM(draft)?.state.doc.toString()).toBe('See');
  });

  // Show in Files from Changes reveals without opening; Open in Files from Diff opens the file in FileViewer and positions it in Project Files.
  it('reveals from Changes without opening and opens plus reveals from Diff, disabling on deleted files', async () => {
    // Arrange a Git checkout with a renamed file, a modified file, and a deleted file.
    const scrolledRows: HTMLElement[] = [];
    const scrollIntoView = vi
      .spyOn(Element.prototype, 'scrollIntoView')
      .mockImplementation(function (this: Element) {
        if (this instanceof HTMLElement) {
          scrolledRows.push(this);
          const scroller = this.closest('.sf-files-scroll');
          if (scroller instanceof HTMLElement) scroller.scrollTop = 420;
        }
      });
    const changes = {
      root: base,
      branch: 'master',
      unborn: false,
      restricted: false,
      workspaces: [],
      git_state: { ...checkoutState, branch: 'master' },
      files: [
        {
          path: 'src/main.go',
          original: 'src/legacy_main.go',
          preview: 'text',
          index: { status: 'R', lines: { added: 2, removed: 1 } },
          worktree: { status: '' },
        },
        {
          path: 'src/other.go',
          preview: 'text',
          index: { status: '' },
          worktree: { status: 'M', lines: { added: 1, removed: 0 } },
        },
        {
          path: 'src/deleted.go',
          preview: 'text',
          index: { status: '' },
          worktree: { status: 'D', lines: { added: 0, removed: 5 } },
        },
      ],
    };
    const fetcher = openWorkbench({
      path: '/tasks/orch-alpha?panel=files',
      override: (url) => {
        if (url.pathname.endsWith('/changes')) return Response.json(changes);
        if (url.pathname.endsWith('/diff')) {
          const requested = url.searchParams.get('path') ?? 'src/main.go';
          const file = changes.files.find((entry) => entry.path === requested) ?? changes.files[0];
          return Response.json({
            file,
            sections: [
              {
                section: 'unstaged',
                kind: 'text',
                editable: true,
                old_name: requested,
                new_name: requested,
                old_content: 'old\n',
                new_content: 'new\n',
                content_hash: 'h1',
              },
            ],
          });
        }
        return undefined;
      },
    });

    // Arrange Files on File system mode before switching to Changes.
    await switchMode('File system');
    fireEvent.click(inspector().getByRole('button', { name: 'Changes' }));

    // Act by opening the file context menu on a modified file in Changes.
    const otherRow = await inspector().findByRole('button', { name: /other\.go/ });
    expect(fireEvent.contextMenu(otherRow, { button: 2 })).toBe(false);
    const menuItems = await screen.findAllByRole('menuitem');

    // Assert Show in Files appears first ahead of Open in VS Code and both copy actions.
    const showItem = menuItems[0];
    if (!showItem) throw new Error('Expected Show in Files menu item');
    expect(showItem).toHaveAccessibleName('Show in Files');
    expect(menuItems[1]).toHaveTextContent(/Open in VS Code/);
    expect(menuItems.some((item) => item.textContent?.includes('Copy relative path'))).toBe(true);
    expect(menuItems.some((item) => item.textContent?.includes('Copy absolute path'))).toBe(true);

    // Act by triggering Show in Files from the Changes menu.
    fireEvent.click(showItem);

    // Assert Inspector switched to Files > Project, expanded src, kept the scrolled offset, and selected other.go without opening a preview.
    const revealedOther = await row('other.go');
    expect(revealedOther).toHaveAttribute('aria-current', 'true');
    expect(scrollIntoView).toHaveBeenCalledTimes(1);
    expect(scrolledRows[0]).toContainElement(revealedOther);
    const projectScroller = revealedOther.closest('.sf-files-scroll') as HTMLElement;
    expect(projectScroller.scrollTop).toBe(420);
    expect(screen.queryByRole('region', { name: 'Inspection' })).toBeNull();
    expect(fetcher.mock.calls.some(([url]) => url.includes('/files/open'))).toBe(false);

    // Act by checking the deleted file's Changes menu.
    fireEvent.click(inspector().getByRole('button', { name: 'Changes' }));
    const deletedRow = await inspector().findByRole('button', { name: /deleted\.go/ });
    fireEvent.contextMenu(deletedRow, { button: 2 });
    const deletedMenu = await screen.findAllByRole('menuitem');

    // Assert Show in Files remains first as disabled with an inline reason on deleted files.
    expect(deletedMenu[0]).toHaveAttribute('aria-disabled', 'true');
    expect(deletedMenu[0]).toHaveTextContent(/Show in Files.*Deleted/);
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape', keyCode: 27 });

    // Act by opening the diff for the deleted file first to verify focusable disabled header state without duplicate native title.
    fireEvent.click(deletedRow);
    const deletedDiff = within(await screen.findByRole('region', { name: 'Diff' }));
    const disabledBtn = await deletedDiff.findByRole('button', { name: 'Open in Files' });
    expect(disabledBtn).toHaveAttribute('aria-disabled', 'true');
    expect(disabledBtn).not.toHaveAttribute('title');
    expect(disabledBtn).toAppearBefore(deletedDiff.getByRole('button', { name: 'Previous file' }));
    fireEvent.click(disabledBtn);
    expect(screen.getByRole('region', { name: 'Diff' })).toBeVisible();

    // Act by opening the renamed file diff, entering full-width focus (hiding Inspector), and clicking Open in Files.
    fireEvent.click(inspector().getByRole('button', { name: /main\.go/ }));
    const diffRegion = within(await screen.findByRole('region', { name: 'Diff' }));
    const openBtn = await diffRegion.findByRole('button', { name: 'Open in Files' });
    expect(openBtn).not.toHaveAttribute('aria-disabled', 'true');
    expect(openBtn).toAppearBefore(diffRegion.getByRole('button', { name: 'Previous file' }));
    fireEvent.click(diffRegion.getByRole('button', { name: 'Expand to full width' }));
    fireEvent.click(openBtn);

    // Assert Diff closed, FileViewer opened the renamed file's new path, and Inspector reopened on Files > Project positioned at main.go.
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Diff' })).toBeNull());
    expect(await stage().findByTitle(`${base}/src/main.go`)).toHaveTextContent(/^src\/main\.go$/);
    expect(fetcher.mock.calls.some(([url]) => url.includes('/files/open'))).toBe(true);
    const revealedMain = await row('main.go');
    expect(revealedMain).toHaveAttribute('aria-current', 'true');
    expect(scrollIntoView).toHaveBeenCalledTimes(2);
    expect(scrolledRows[1]).toContainElement(revealedMain);

    // Act by leaving and returning to Files without invoking Open in Files again.
    fireEvent.click(inspector().getByRole('button', { name: 'Changes' }));
    fireEvent.click(inspector().getByRole('button', { name: 'Files' }));
    const revisitedMain = await row('main.go');

    // Assert returning to Files preserves the revealed scroll offset without re-triggering reveal scrolling.
    expect(scrollIntoView).toHaveBeenCalledTimes(2);
    expect((revisitedMain.closest('.sf-files-scroll') as HTMLElement).scrollTop).toBe(420);

    // Act by clicking the already-open file row in Files to toggle its preview closed.
    fireEvent.click(revisitedMain);
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Inspection' })).toBeNull());
    expect(await row('main.go')).not.toHaveAttribute('aria-current');
  });

  // At narrow widths Open in Files from Diff opens FileViewer without covering it with the Files drawer, while positioning Project Files.
  it('opens the file from Diff on narrow viewports without opening the floating Files drawer over it', async () => {
    // Arrange a narrow viewport with a modified file opened in Diff.
    vi.stubGlobal('innerWidth', 390);
    const changes = {
      root: base,
      branch: 'master',
      unborn: false,
      restricted: false,
      workspaces: [],
      git_state: { ...checkoutState, branch: 'master' },
      files: [
        {
          path: 'src/main.go',
          preview: 'text',
          index: { status: '' },
          worktree: { status: 'M', lines: { added: 1, removed: 0 } },
        },
      ],
    };
    openWorkbench({
      path: '/tasks/orch-alpha?panel=changes',
      override: (url) => {
        if (url.pathname.endsWith('/changes')) return Response.json(changes);
        if (url.pathname.endsWith('/diff'))
          return Response.json({
            file: changes.files[0],
            sections: [
              {
                section: 'unstaged',
                kind: 'text',
                editable: true,
                old_name: 'src/main.go',
                new_name: 'src/main.go',
                old_content: 'old\n',
                new_content: 'new\n',
                content_hash: 'h1',
              },
            ],
          });
        return undefined;
      },
    });
    const toggle = () =>
      screen.getByRole('button', { name: 'Activity, Changes, Files, and Terminal' });
    fireEvent.click(toggle());
    fireEvent.click(await inspector().findByRole('button', { name: /main\.go/ }));
    const diffRegion = within(await screen.findByRole('region', { name: 'Diff' }));

    // Act by clicking Open in Files in the Diff header.
    fireEvent.click(await diffRegion.findByRole('button', { name: 'Open in Files' }));

    // Assert FileViewer opens unobstructed while the floating Inspector stays dismissed.
    expect(await stage().findByTitle(`${base}/src/main.go`)).toHaveTextContent(/^src\/main\.go$/);
    expect(screen.queryByRole('complementary', { name: 'Inspector' })).toBeNull();

    // Act by opening the Inspector drawer afterwards and assert Files > Project is positioned at main.go.
    fireEvent.click(toggle());
    expect(await row('main.go')).toHaveAttribute('aria-current', 'true');
  });

  // Changes files outside the registered Project Files root disable Show in Files even when path-copy falls back to the Git root.
  it('disables Show in Files in Changes when a file lies outside the registered Project Files root', async () => {
    // Arrange a Git repo rooted above the chat's registered working directory with an outside changed file.
    const repoRoot = '/work';
    const changes = {
      root: repoRoot,
      branch: 'master',
      unborn: false,
      restricted: false,
      workspaces: [],
      git_state: { ...checkoutState, branch: 'master' },
      files: [
        {
          path: 'README.md',
          preview: 'text',
          index: { status: '' },
          worktree: { status: 'M', lines: { added: 1, removed: 0 } },
        },
      ],
    };
    openWorkbench({
      path: '/tasks/orch-alpha?panel=changes',
      override: (url) => (url.pathname.endsWith('/changes') ? Response.json(changes) : undefined),
    });

    // Act by opening the context menu on the file outside base (/work/alpha-repo).
    const readmeRow = await inspector().findByRole('button', { name: /README\.md/ });
    expect(fireEvent.contextMenu(readmeRow, { button: 2 })).toBe(false);
    const menuItems = await screen.findAllByRole('menuitem');

    // Assert Show in Files is disabled with the outside reason while path copying remains enabled.
    expect(menuItems[0]).toHaveAttribute('aria-disabled', 'true');
    expect(menuItems[0]).toHaveTextContent(/Show in Files.*Outside project/);
    expect(menuItems.some((item) => item.textContent?.includes('Copy absolute path'))).toBe(true);
  });
});
