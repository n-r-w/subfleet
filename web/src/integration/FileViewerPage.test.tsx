// @vitest-environment-options {"url":"http://workbox.test:7777"}
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '../App';
import type { MonitorDemand, WebFileErrorCode, WebFileResponse } from '../api/types';
import { StubEventSource } from '../test/shell';

const file: WebFileResponse = {
  token: 'grant',
  origin: { kind: 'session', id: 's1' },
  name: 'test.md',
  path: '/tmp/test.md',
  size: 128,
  media_type: 'text/markdown',
  preview_kind: 'markdown',
  text: '# Title\n[secret](/files/other)\n<script>alert(1)</script>\n![image](/local.png)',
};
// Identifies the document frame rather than the file-name title in the header.
const htmlFrame = (title: string, element: Element | null) =>
  element instanceof HTMLIFrameElement && title === html.name;

const html: WebFileResponse = {
  ...file,
  name: 'demo.html',
  path: '/tmp/demo.html',
  size: 33,
  preview_kind: 'html',
  media_type: 'text/html; charset=utf-8',
  language: 'xml',
  text: '<h1>Original</h1>\n<p>Line two</p>',
};

function open(response: Response, hash = '', token = file.token) {
  window.history.replaceState({}, '', `/files/${encodeURIComponent(token)}${hash}`);
  const fetcher = vi
    .fn()
    .mockImplementation(async (input: string) =>
      input.includes('/file-availability?')
        ? Response.json({ available: ['next', 'img'], expired: [] })
        : response.clone(),
    );
  vi.stubGlobal('fetch', (input: string, init?: RequestInit) =>
    input.endsWith('/blame/status')
      ? Promise.resolve(Response.json({ status: 'not_in_repository' }))
      : fetcher(input, init),
  );
  // jsdom does not finish CSS animations, including the manual copy dialog's opening motion.
  const { rerender } = render(<App />, {
    wrapper: ({ children }) => (
      <ConfigProvider theme={{ token: { motion: false } }}>{children}</ConfigProvider>
    ),
  });
  return { fetcher, rerender };
}

describe('standalone viewer', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
    window.history.replaceState({}, '', '/');
  });
  // A standalone locator opens at its verified line, and clearing removes the jump.
  it('opens the standalone source file in the editor at the selected line', async () => {
    // Arrange a verified two-line source response and intercept external dispatch.
    const clicked = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    open(Response.json({ ...file, host_user: 'dev' }), '#L2');
    // Act.
    const launch = await screen.findByRole('button', { name: 'Open in VS Code' });
    fireEvent.click(launch);
    // Assert a line jump, with no tab navigation.
    expect(clicked.mock.contexts.at(-1)).toHaveAttribute(
      'href',
      'vscode://vscode-remote/ssh-remote+dev@workbox.test/tmp/test.md:2',
    );
    expect(location.pathname).toBe('/files/grant');
    // Act and assert: the selected-line menu uses the same standalone host and line.
    fireEvent.contextMenu(screen.getByRole('button', { name: 'Line 2' }), { button: 2 });
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Open in VS Code' }));
    expect(clicked).toHaveBeenCalledTimes(2);
    expect(clicked.mock.contexts.at(-1)).toHaveAttribute(
      'href',
      'vscode://vscode-remote/ssh-remote+dev@workbox.test/tmp/test.md:2',
    );
    // Act and assert: clearing the selected line resets a remote VS Code file launch to line 1.
    fireEvent.click(screen.getByRole('button', { name: 'Clear line selection' }));
    fireEvent.click(launch);
    expect(clicked.mock.contexts.at(-1)).toHaveAttribute(
      'href',
      'vscode://vscode-remote/ssh-remote+dev@workbox.test/tmp/test.md:1',
    );
  });

  it('renders safe Markdown by default and offers raw source, copy, and download', async () => {
    // Arrange a Markdown file response with active clipboard permissions.
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    // Act by opening the standalone route and re-rendering its parent.
    const { rerender } = open(Response.json({ ...file, home_path: '/tmp' }));
    const title = await screen.findByRole('heading', { name: 'Title' });
    const copyPath = screen.getByRole('button', { name: 'Copy file path' });
    expect(screen.getByText(file.name)).toHaveAttribute('title', file.path);
    // Unrelated parent renders must not replace selected preview content.
    window.getSelection()?.selectAllChildren(title);
    rerender(<App />);
    // Assert sanitized Markdown output, download link, and stable copy actions across modes.
    expect(window.getSelection()?.toString()).toBe('Title');
    expect(screen.getByText('secret')).not.toHaveAttribute('href');
    expect(screen.getByAltText('image')).not.toHaveAttribute('src');
    expect(document.querySelector('script')).toBeNull();
    const download = screen.getByRole('link', { name: 'Download' });
    expect(download).toHaveAttribute('href', '/api/v1/web/files/grant/content?download=true');
    expect(download).toHaveAttribute('download');
    fireEvent.click(copyPath);
    const absolute = await screen.findByRole('menuitem', { name: 'Copy absolute path' });
    expect(absolute).toHaveTextContent(file.path);
    expect(screen.queryByRole('menuitem', { name: 'Copy relative path' })).toBeNull();
    fireEvent.click(absolute);
    expect(writeText).toHaveBeenCalledWith(file.path);
    // Copy stays rendered in Preview mode too so toggling Preview/Raw never shifts header buttons.
    const copyButton = screen.getByRole('button', { name: 'Copy file contents' });
    fireEvent.click(copyButton);
    expect(writeText).toHaveBeenCalledWith(file.text);
    fireEvent.click(screen.getByText('Raw'));
    expect(screen.getAllByRole('row')).toHaveLength(4);
    expect(screen.getByRole('button', { name: 'Copy file contents' })).toBe(copyButton);
    fireEvent.click(copyButton);
    expect(writeText).toHaveBeenLastCalledWith(file.text);
  });

  // Successful copy uses the app's toast position; a denied copy replaces it with manual recovery.
  it('replaces prior success with selected manual text when the next copy fails', async () => {
    // Arrange a successful path copy followed by a denied file copy.
    const writeText = vi
      .fn()
      .mockResolvedValueOnce(undefined)
      .mockRejectedValueOnce(new Error('Denied'));
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    open(Response.json(file));
    // Act by copying the file path.
    fireEvent.click(await screen.findByRole('button', { name: 'Copy file path' }));
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy absolute path' }));

    // Assert the visible confirmation uses the shared top offset.
    const copied = await screen.findByText('Copied absolute path');
    expect(copied).toBeVisible();
    expect(copied.closest('.ant-message-top')).toHaveStyle('--notification-top: 44px');

    // Act before the previous confirmation expires.
    fireEvent.click(screen.getByRole('button', { name: 'Copy file contents' }));

    // Assert the entire original source is ready to copy without a stale success.
    const field = await screen.findByRole<HTMLTextAreaElement>('textbox', { name: 'Text to copy' });
    expect(field).toHaveValue(file.text);
    await waitFor(() => {
      expect(field.selectionStart).toBe(0);
      expect(field.selectionEnd).toBe(field.value.length);
      expect(screen.queryByText('Copied absolute path')).toBeNull();
    });
  });

  // Standalone range actions leave selected characters native and recover denied excerpt copy.
  it('copies standalone highlighted lines without overriding native substring Copy', async () => {
    // Arrange a located source range containing a blank line and mixed line separators.
    const writeText = vi
      .fn()
      .mockResolvedValueOnce(undefined)
      .mockRejectedValueOnce(new Error('Denied'));
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    const text = 'before\r\n  alpha\r\n\rbeta\nafter\n';
    open(Response.json({ ...file, preview_kind: 'text', text }), '#L2-L4');
    const source = await screen.findByRole('cell', { name: 'alpha' });
    const node = source.firstChild as Text;
    const range = document.createRange();
    range.setStart(node, 2);
    range.setEnd(node, 5);
    Object.assign(range, { getClientRects: () => [new DOMRect(10, 10, 30, 20)] });
    const selection = window.getSelection();
    selection?.removeAllRanges();
    selection?.addRange(range);

    // Act on the selected substring.
    fireEvent.mouseUp(source, { button: 2 });
    // Assert the browser retains native Copy and the range stays selected.
    expect(fireEvent.contextMenu(source, { button: 2, clientX: 15, clientY: 15 })).toBe(true);
    expect(selection?.toString()).toBe('alp');
    expect(screen.getByRole('button', { name: 'L2-4' })).toBeVisible();
    expect(screen.queryByRole('menu')).toBeNull();

    // Act elsewhere in the source cell.
    expect(fireEvent.contextMenu(source, { button: 2, clientX: 45, clientY: 15 })).toBe(false);
    // Assert only the absolute reference is eligible.
    const absolute = await screen.findByRole('menuitem', { name: 'Copy absolute line reference' });
    expect(screen.queryByRole('menuitem', { name: 'Copy relative line reference' })).toBeNull();
    // Act on that reference.
    fireEvent.click(absolute);
    // Assert it includes all located lines.
    expect(writeText).toHaveBeenLastCalledWith(`${file.path}#L2-L4`);

    // Act through the gutter with clipboard access denied.
    const gutter = screen.getByRole('button', { name: 'Line 2' });
    fireEvent.contextMenu(gutter, { button: 2 });
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Copy contents' }));
    // Assert the fallback retains complete lines after menu dismissal.
    expect(writeText).toHaveBeenLastCalledWith('  alpha\r\n\rbeta');
    const field = await screen.findByRole('textbox', { name: 'Text to copy' });
    expect(field).toHaveValue('  alpha\n\nbeta');
  });

  it('follows nested Markdown links and preserves scroll position across browser Back', async () => {
    // Arrange a Markdown document linking to another document, a local image, and a missing file.
    const managed = { ...file, origin: { kind: 'task', id: 'task one' } };
    const { fetcher } = open(
      Response.json({
        ...managed,
        text: '[**next**](next.md#L1-L2) ![local](assets/a.png) [missing](missing.md)',
        file_links: [
          { raw_target: 'next.md#L1-L2', token: 'next', line_start: 1, line_end: 2 },
          { raw_target: 'assets/a.png', token: 'img' },
          { raw_target: 'missing.md', token: 'missing' },
        ],
      }),
      '?base=%2Ftmp',
    );
    const link = await screen.findByRole('link', { name: 'next' });
    expect(screen.getByText('missing')).not.toHaveAttribute('href');
    expect(await screen.findByAltText('local')).toHaveAttribute(
      'src',
      '/api/v1/web/files/img/content',
    );
    expect(link).toHaveAttribute('href', '/files/next?base=%2Ftmp#L1-L2');
    // Act by following the nested link in the standalone viewer and navigating Back.
    fetcher.mockResolvedValueOnce(
      Response.json({ ...managed, token: 'next', name: 'next.md', text: 'one\ntwo' }),
    );
    const viewer = () => document.querySelector('.sf-viewer-body') as HTMLElement;
    viewer().scrollTop = 210;
    fireEvent.click(screen.getByText('next'));
    expect(await screen.findByText('next.md')).toBeInTheDocument();
    // Assert the nested document highlights its target line and Back restores the prior scroll offset.
    expect(window.location.pathname + window.location.search + window.location.hash).toBe(
      '/files/next?base=%2Ftmp#L1-L2',
    );
    expect(screen.getAllByRole('row')[1]).toHaveClass('sf-line-target');
    window.history.back();
    expect(await screen.findByRole('link', { name: 'next' })).toBeInTheDocument();
    expect(window.location.pathname).toBe('/files/grant');
    expect(viewer().scrollTop).toBe(210);
  });

  it('opens line locators in raw mode and jumps back from preview on demand', async () => {
    const scroll = vi.spyOn(Element.prototype, 'scrollIntoView');
    open(Response.json(file), '#L2-L3');
    const rows = await screen.findAllByRole('row');
    expect(screen.queryByRole('navigation')).toBeNull();
    expect(rows.map((row) => row.classList.contains('sf-line-target'))).toEqual([
      false,
      true,
      true,
      false,
    ]);
    expect(scroll.mock.instances.at(-1)).toBe(rows[1]);
    expect(screen.queryByRole('link', { name: 'Open in new tab' })).toBeNull();
    fireEvent.click(screen.getByText('Preview'));
    expect(screen.getByRole('heading', { name: 'Title' })).toBeInTheDocument();
    scroll.mockClear();
    fireEvent.click(screen.getByRole('button', { name: 'L2-3' }));
    expect(scroll.mock.instances.at(-1)).toBe(screen.getAllByRole('row')[1]);
    fireEvent.click(screen.getByRole('button', { name: 'L2-3' }));
    expect(scroll).toHaveBeenCalledTimes(2);
    window.history.pushState({}, '', '/files/grant');
    fireEvent(window, new PopStateEvent('popstate'));
    expect(await screen.findByRole('heading', { name: 'Title' })).toBeInTheDocument();
  });

  it('pages dense source around an absolute line target and jumps back to it', async () => {
    // Arrange a late target with more than a page on either side.
    const scroll = vi.spyOn(Element.prototype, 'scrollIntoView');
    const text = Array.from({ length: 7200 }, (_, i) => String(i + 1)).join('\n');
    const rows = () => [...document.querySelectorAll('tbody tr')];
    const numbers = () => rows().map((row) => Number(row.querySelector('th')?.textContent));

    // Act by opening the standalone route at the line range.
    open(Response.json({ ...file, preview_kind: 'text', text }), '#L5001–L5002');
    await waitFor(() => expect(rows().length).toBeGreaterThan(0));

    // Assert a bounded window with the correct absolute source and highlight.
    expect(rows().length).toBeLessThanOrEqual(2000);
    expect(numbers()).toEqual(Array.from({ length: 2000 }, (_, i) => i + 4001));
    const target = () => document.querySelectorAll('.sf-line-target');
    expect([...target()].map((row) => row.querySelector('td')?.textContent)).toEqual([
      '5001',
      '5002',
    ]);
    expect(scroll.mock.instances.at(-1)).toBe(target()[0]);

    // Act and assert adjacent pages have no gaps, including the partial final page.
    const next = screen.getByRole('button', { name: 'Next' });
    const previous = screen.getByRole('button', { name: 'Previous' });
    fireEvent.click(next);
    expect(numbers()).toEqual(Array.from({ length: 1200 }, (_, i) => i + 6001));
    expect(next).toBeDisabled();
    fireEvent.click(previous);
    expect(numbers()[0]).toBe(4001);
    fireEvent.click(previous);
    expect(numbers().at(-1)).toBe(4000);
    expect(target()).toHaveLength(0);

    // Act and assert jumping restores and scrolls the target into view.
    scroll.mockClear();
    fireEvent.click(screen.getByTitle('Jump to line'));
    expect(target()).toHaveLength(2);
    expect(scroll.mock.instances.at(-1)).toBe(target()[0]);
  });

  it('displays the whole shorter source when a failed download probe refreshes a paged file', async () => {
    // Arrange a file just over the page limit without a locator.
    const source = { ...file, preview_kind: 'text', text: 'line\n'.repeat(2001) };
    const { fetcher } = open(Response.json(source));
    const next = await screen.findByRole('button', { name: 'Next' });
    const rows = document.querySelectorAll('tbody th');
    expect(rows[0]?.textContent).toBe('1');
    expect(rows[rows.length - 1]?.textContent).toBe('2000');
    fireEvent.click(next);
    expect(document.querySelectorAll('tbody th')).toHaveLength(1);
    expect(document.querySelector('th')?.textContent).toBe('2001');
    expect(next).toBeDisabled();

    // Act on a failed HEAD after the file was truncated.
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    fetcher
      .mockRejectedValueOnce(new TypeError('offline'))
      .mockResolvedValueOnce(Response.json({ ...source, text: 'short' }));
    fireEvent.click(screen.getByRole('link', { name: 'Download' }));

    // Assert the refreshed small file has no stale page offset or controls.
    expect(await screen.findByText('short')).toBeInTheDocument();
    expect(click).toHaveBeenCalledTimes(1);
    expect(click.mock.instances[0]).toHaveAttribute(
      'href',
      '/api/v1/web/files/grant/content?download=true',
    );
    expect(screen.queryByRole('navigation')).toBeNull();
  });

  // HTML opens as an isolated frame, with direct rendered navigation and raw copy.
  it('renders sandboxed HTML and offers its source and direct rendered tab', async () => {
    // Arrange a standalone HTML file and an available clipboard.
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    const token = 'a/b';
    const { fetcher } = open(Response.json({ ...html, token }), '', token);

    // Act by opening the file without a line reference.
    const frame = await screen.findByTitle(htmlFrame);

    // Assert the frame is isolated and the standalone link opens the same rendered URL.
    const url = '/api/v1/web/files/a%2Fb/preview';
    expect(frame).toHaveAttribute('src', url);
    expect(frame).toHaveAttribute('sandbox', 'allow-scripts');
    expect(frame).toHaveAttribute('referrerpolicy', 'no-referrer');
    const direct = screen.getByRole('link', { name: 'Open rendered page in new tab' });
    expect(direct).toHaveAttribute('href', url);
    expect(direct).toHaveAttribute('target', '_blank');
    expect(direct).toHaveAttribute('rel', 'noopener noreferrer');

    // Act by opening and copying the raw source.
    fireEvent.click(screen.getByText('Raw'));
    fireEvent.click(screen.getByRole('button', { name: 'Copy file contents' }));

    // Assert switching to Raw uses the inspected source without fetching again.
    expect(frame).not.toBeInTheDocument();
    expect(screen.getAllByRole('row')).toHaveLength(2);
    expect(writeText).toHaveBeenCalledWith(html.text);
    expect(fetcher).toHaveBeenCalledTimes(1);

    // Act by returning to Preview after a fast inspection.
    fireEvent.click(screen.getByText('Preview'));

    // Assert a fresh frame loads even when the file has the same grant.
    expect(await screen.findByTitle(htmlFrame)).not.toBe(frame);
    expect(fetcher).toHaveBeenCalledTimes(2);
  });

  // Explicit HTML reload pairs its requested source with a fresh inspection and the dirty generation.
  it('updates live HTML without navigating the mounted document and verifies explicit reloads', async () => {
    // Arrange a standalone grant with monitor demand and mutable source.
    let demand: MonitorDemand | undefined;
    let source = html;
    vi.stubGlobal('EventSource', StubEventSource);
    const { fetcher } = open(Response.json(html));
    const frame = await screen.findByTitle(htmlFrame);
    fetcher.mockImplementation(async (input: string, init?: RequestInit) => {
      if (input.endsWith('/monitor/demand')) {
        demand = JSON.parse(String(init?.body)) as MonitorDemand;
        return Response.json({ revision: demand.revision }, { status: 202 });
      }
      return Response.json(source);
    });
    const stream = StubEventSource.instances.at(-1);
    expect(stream?.url).toMatch(/\?monitor_only=true$/);
    const dirty = () =>
      stream?.emitEvent('monitor_update', {
        revision: demand?.revision,
        items: [{ key: demand?.interests[0]?.key, state: 'ready', dirty: true }],
      });
    await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'html' }));
    await waitFor(() => expect(demand?.interests[0]?.token).toBe(html.token));

    // Act and assert: a new grant and source do not navigate the running frame.
    source = { ...html, token: 'renewed', text: '<h1>Updated</h1>' };
    await act(async () => dirty());
    const reload = () => screen.getByRole('button', { name: 'Reload' });
    await waitFor(() => expect(reload()).toBeVisible());
    expect(screen.getByTitle(htmlFrame)).toBe(frame);
    expect(frame).toHaveAttribute('src', '/api/v1/web/files/grant/preview');

    // Act and assert: another edit during explicit load prevents acknowledgement.
    fireEvent.click(reload());
    const candidate = screen.getByTitle(htmlFrame);
    expect(candidate).not.toBe(frame);
    source = { ...source, text: '<h1>Second update</h1>' };
    await act(async () => dirty());
    fireEvent.load(candidate);
    await waitFor(() => expect(reload()).toBeVisible());

    // Act and assert: a load paired with the current source clears the warning.
    fireEvent.click(reload());
    fireEvent.load(screen.getByTitle(htmlFrame));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'Reload' })).toBeNull());
    fireEvent.click(screen.getByText('Raw'));
    expect(screen.getByRole('row')).toHaveTextContent('Second update');
  });

  // A hidden cold tab has no retained data to reconcile after its first read.
  it('opens a cold file once when a hidden tab becomes visible without monitoring', async () => {
    // Arrange a hidden browser with no EventSource and a single authorized image.
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
    vi.stubGlobal('EventSource', undefined);
    const { fetcher } = open(Response.json({ ...file, preview_kind: 'image' }));
    await screen.findByTitle('File viewer');
    expect(fetcher).not.toHaveBeenCalled();

    // Act and assert: one cold read is sufficient even after the initial response settles.
    visibility.mockReturnValue('visible');
    await act(async () => document.dispatchEvent(new Event('visibilitychange')));
    await waitFor(() => expect(screen.getByRole('img', { name: file.name })).toBeVisible());
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  // The standalone stream pauses reads and can purge a retained snapshot while hidden.
  it.each([false, true])(
    'retains a missing snapshot only without prior denial (denied: %s)',
    async (denied) => {
      // Arrange a granted image and the monitor-only demand transport.
      let demand: MonitorDemand | undefined;
      const image = { ...file, preview_kind: 'image', file_links: undefined };
      let reply = Response.json(image);
      let reads = 1;
      const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
      const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
      vi.stubGlobal('EventSource', StubEventSource);
      const { fetcher } = open(reply);
      const original = await screen.findByRole('img', { name: file.name });
      fetcher.mockImplementation(async (input: string, init?: RequestInit) => {
        if (input.endsWith('/monitor/demand')) {
          demand = JSON.parse(String(init?.body)) as MonitorDemand;
          return Response.json({ revision: demand.revision }, { status: 202 });
        }
        reads++;
        return reply.clone();
      });
      const stream = StubEventSource.instances.at(-1);
      await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'image' }));
      await waitFor(() => expect(demand?.interests[0]?.token).toBe(file.token));
      const dirty = () =>
        stream?.emitEvent('monitor_update', {
          revision: demand?.revision,
          items: [{ key: demand?.interests[0]?.key, state: 'ready', dirty: true }],
        });

      // Act and assert: one current inspection revalidates the image without downloading it.
      reply = Response.json({ ...image, size: image.size + 1 });
      await act(async () => dirty());
      await waitFor(() =>
        expect(screen.getByRole('img', { name: file.name }).getAttribute('src')).not.toBe(
          original.getAttribute('src'),
        ),
      );
      expect(click).not.toHaveBeenCalled();

      // Act and assert: access denial removes the last successful snapshot immediately.
      if (denied) {
        reply = Response.json({ error: 'Access denied' }, { status: 403 });
        await act(async () => dirty());
        expect(await screen.findByRole('alert')).toHaveTextContent('Access denied');
        expect(screen.queryByRole('img', { name: file.name })).toBeNull();
      }

      // Act and assert: hidden hints cause zero reads; return reconciles through the monitor once.
      const beforeHidden = reads;
      reply = Response.json({ code: 'file_not_found', error: 'gone' }, { status: 404 });
      visibility.mockReturnValue('hidden');
      await act(async () => document.dispatchEvent(new Event('visibilitychange')));
      await act(async () => dirty());
      expect(reads).toBe(beforeHidden);
      visibility.mockReturnValue('visible');
      await act(async () => document.dispatchEvent(new Event('visibilitychange')));
      await act(async () => dirty());
      if (denied) {
        await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('gone'));
        expect(screen.queryByRole('img', { name: file.name })).toBeNull();
      } else {
        expect(await screen.findByRole('alert')).toHaveTextContent('File is out of date');
        expect(screen.getByRole('img', { name: file.name })).toBeVisible();
      }
      if (!denied) expect(reads).toBe(beforeHidden + 1);
      const beforeRemoval = reads;

      // Act and assert: committed owner loss clears the snapshot without a hidden probe.
      visibility.mockReturnValue('hidden');
      await act(async () => document.dispatchEvent(new Event('visibilitychange')));
      await act(async () =>
        stream?.emitEvent('monitor_removed', { items: [{ kind: 'member', session_id: 's1' }] }),
      );
      expect(screen.queryByRole('img', { name: file.name })).toBeNull();
      expect(reads).toBe(beforeRemoval);
    },
  );

  // Empty HTML still renders and has no source to copy.
  it('disables Copy for empty HTML in both modes', async () => {
    // Arrange a zero-byte HTML document.
    open(Response.json({ ...html, size: 0, text: '' }));

    // Act by opening the preview, then its raw view.
    await screen.findByTitle(htmlFrame);
    const copy = screen.getByRole('button', { name: 'Copy file contents' });
    expect(copy).toBeDisabled();
    fireEvent.click(screen.getByText('Raw'));

    // Assert the empty source remains unavailable to Copy.
    expect(copy).toBeDisabled();
  });

  // Line-reference navigation uses current inspection data after refreshing the preview.
  it('starts on referenced HTML lines and jumps to the refreshed source', async () => {
    // Arrange an HTML line reference and pause the next inspection after an edit.
    const scroll = vi.spyOn(Element.prototype, 'scrollIntoView');
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    const { fetcher } = open(Response.json(html), '#L2');
    const editedText = '<h1>Edited</h1>\n<p>Updated line</p>';
    const edited = { ...html, size: editedText.length, text: editedText };
    let settle!: (response: Response) => void;
    const refresh = new Promise<Response>((resolve) => {
      settle = resolve;
    });
    const rows = await screen.findAllByRole('row');
    fetcher.mockReturnValueOnce(refresh);
    expect(rows[1]).toHaveClass('sf-line-target');
    expect(scroll.mock.instances.at(-1)).toBe(rows[1]);
    expect(screen.queryByTitle(htmlFrame)).toBeNull();

    // Act by switching to Preview before the inspection completes.
    fireEvent.click(screen.getByText('Preview'));

    // Assert no stale frame or immediate spinner appears while the request is pending.
    expect(fetcher).toHaveBeenCalledTimes(2);
    expect(screen.queryByTitle(htmlFrame)).toBeNull();
    const busy = () => document.querySelector('[aria-live][aria-busy="true"]');
    expect(busy()).toBeNull();
    await waitFor(() => expect(busy()).toBeVisible());
    expect(screen.queryByTitle(htmlFrame)).toBeNull();

    // Act by completing inspection, then jumping back to the referenced line.
    settle(Response.json(edited));
    await screen.findByTitle(htmlFrame);
    expect(busy()).toBeNull();
    scroll.mockClear();
    fireEvent.click(screen.getByRole('button', { name: 'L2' }));
    fireEvent.click(screen.getByRole('button', { name: 'Copy file contents' }));

    // Assert the latest size and source are shown and the jump makes no request.
    expect(screen.getByTitle(`${edited.size} bytes`)).toBeInTheDocument();
    const updated = screen.getAllByRole('row')[1];
    expect(updated).toHaveClass('sf-line-target');
    expect(updated).toHaveTextContent('Updated line');
    expect(scroll.mock.instances.at(-1)).toBe(updated);
    expect(writeText).toHaveBeenCalledWith(edited.text);
    expect(fetcher).toHaveBeenCalledTimes(2);
  });

  // A changed file falls back to the same cards used by initial inspection.
  it.each(['file_not_found', 'grant_invalid', 'oversized', 'binary'] as const)(
    'shows the %s fallback instead of mounting a stale frame during refresh',
    async (kind) => {
      // Arrange valid HTML whose next inspection reports an error or non-previewable data.
      const { fetcher } = open(Response.json(html), '#L2');
      await screen.findAllByRole('row');
      const readable = kind === 'oversized' || kind === 'binary';
      fetcher.mockResolvedValueOnce(
        readable
          ? Response.json({
              ...html,
              preview_kind: kind,
              size: kind === 'oversized' ? 3 * 1024 * 1024 : html.size,
              text: undefined,
              preview_limit_bytes: 2097152,
            })
          : Response.json({ code: kind, error: 'Inspection failed' }, { status: 404 }),
      );

      // Act by requesting the rendered page.
      fireEvent.click(screen.getByText('Preview'));

      // Assert the applicable card appears rather than a frame.
      if (readable) {
        await waitFor(() =>
          expect(screen.getAllByRole('link', { name: 'Download' })).toHaveLength(2),
        );
        expect(
          screen.getByText(kind === 'oversized' ? /Preview limit/ : /No preview is available/),
        ).toBeVisible();
        expect(screen.queryByText('Raw')).toBeNull();
      } else {
        expect(await screen.findByRole('alert')).toHaveAttribute('data-code', kind);
      }
      expect(screen.queryByTitle(htmlFrame)).toBeNull();
    },
  );

  it('uses the isolated image endpoint', async () => {
    open(Response.json({ ...file, preview_kind: 'image' }));
    expect(await screen.findByAltText(file.name)).toHaveAttribute(
      'src',
      '/api/v1/web/files/grant/content',
    );
  });

  it.each(['pdf', 'binary', 'oversized'] as const)(
    'offers %s fallback actions',
    async (preview_kind) => {
      open(
        Response.json({
          ...file,
          preview_kind,
          media_type: 'application/octet-stream',
          size: 12345678,
          preview_limit_bytes: 1048576,
        }),
      );
      const links = await screen.findAllByRole('link', { name: 'Download' });
      expect(links).toHaveLength(2);
      for (const link of links) expect(link).toHaveAttribute('download');
      if (preview_kind === 'pdf') {
        for (const link of screen.getAllByRole('link', { name: /new tab/i })) {
          expect(link).toHaveAttribute('href', '/api/v1/web/files/grant/content');
          expect(link).toHaveAttribute('target', '_blank');
        }
      } else if (preview_kind === 'binary')
        expect(screen.getByText('application/octet-stream')).toBeInTheDocument();
      else {
        expect(document.body).toHaveTextContent('11.8 MiB');
        expect(document.body).toHaveTextContent('1 MiB');
      }
    },
  );

  it('checks downloads with HEAD and shows a missing file after a successful inspection', async () => {
    // Arrange a working download followed by removal of the file.
    const { fetcher } = open(Response.json({ ...file, preview_kind: 'binary' }));
    const [header, card] = await screen.findAllByRole('link', { name: 'Download' });
    if (!header || !card) throw new Error('missing download controls');
    const url = '/api/v1/web/files/grant/content?download=true';
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    fetcher
      .mockClear()
      .mockResolvedValueOnce(new Response(null))
      .mockResolvedValueOnce(new Response(null, { status: 404 }))
      .mockResolvedValueOnce(
        Response.json({ code: 'file_not_found', error: 'gone' }, { status: 404 }),
      );

    // Act and assert the header only probes metadata before handing off to the browser.
    expect(fireEvent.click(header)).toBe(false);
    await waitFor(() => expect(click).toHaveBeenCalledTimes(1));
    expect(click.mock.instances[0]).toHaveAttribute('href', url);
    expect(click.mock.instances[0]).toHaveAttribute('download');
    expect(fetcher).toHaveBeenCalledExactlyOnceWith(url, { method: 'HEAD' });

    // Act and assert a failed card download refreshes inspection instead of downloading.
    click.mockClear();
    fireEvent.click(card);
    expect(await screen.findByRole('alert')).toHaveAttribute('data-code', 'file_not_found');
    expect(fetcher).toHaveBeenNthCalledWith(2, url, { method: 'HEAD' });
    expect(fetcher).toHaveBeenNthCalledWith(3, '/api/v1/web/files/grant', expect.anything());
    expect(click).not.toHaveBeenCalled();
  });

  it.each<[WebFileErrorCode, number]>([
    ['grant_invalid', 404],
    ['permission_denied', 403],
    ['file_not_found', 404],
    ['non_regular_file', 422],
  ])('preserves %s diagnostics and keeps path copy for valid grants', async (code, status) => {
    // Arrange host failures for valid grants and an invalid grant without file context.
    const valid = code !== 'grant_invalid';
    const origin = code === 'file_not_found' ? { kind: 'task', id: 'chat' } : file.origin;
    // Act by opening the standalone route with the error response.
    const { fetcher } = open(
      Response.json(
        {
          code,
          error: 'original detail',
          ...(valid ? { origin, path: file.path } : {}),
        },
        { status },
      ),
    );
    // Assert the diagnostic code, message, and applicable recovery/copy controls.
    const error = await screen.findByRole('alert');
    expect(error).toHaveTextContent('original detail');
    expect(error).toHaveAttribute('data-code', code);
    if (valid) {
      fireEvent.click(screen.getByRole('button', { name: 'Copy file path' }));
      expect(await screen.findByRole('menuitem', { name: 'Copy absolute path' })).toHaveTextContent(
        file.path,
      );
    } else
      expect(error).toHaveTextContent(
        'Return to the original conversation and reopen the file link.',
      );
    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it('distinguishes an unreachable daemon', async () => {
    window.history.replaceState({}, '', '/files/grant');
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('offline')));
    render(<App />);
    await waitFor(
      () => expect(screen.getByRole('alert')).toHaveAttribute('data-code', 'unreachable'),
      { timeout: 3000 },
    );
  });
});
