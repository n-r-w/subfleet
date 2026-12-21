import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '../../App';
import type { WebFileErrorCode, WebFileResponse } from '../../api/types';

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
function open(response: Response, hash = '') {
  window.history.replaceState({}, '', `/files/grant${hash}`);
  const fetcher = vi
    .fn()
    .mockImplementation(async (input: string) =>
      input.includes('/file-availability?') ? Response.json(['next', 'img']) : response.clone(),
    );
  vi.stubGlobal('fetch', fetcher);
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
  it('renders safe Markdown by default and offers raw source, copy, download and session navigation', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    const { rerender } = open(Response.json({ ...file, home_path: '/tmp' }));
    const title = await screen.findByRole('heading', { name: 'Title' });
    const path = screen.getByText('~/test.md');
    expect(path).toHaveAttribute('title', file.path);
    // Unrelated parent renders must not replace selected preview content.
    window.getSelection()?.selectAllChildren(title);
    rerender(<App />);
    expect(window.getSelection()?.toString()).toBe('Title');
    expect(screen.getByText('secret')).not.toHaveAttribute('href');
    expect(screen.getByAltText('image')).not.toHaveAttribute('src');
    expect(document.querySelector('script')).toBeNull();
    const exit = screen.getByRole('link', { name: 'Return to workbench' });
    expect(exit).toHaveAttribute('href', '/sessions/s1');
    expect(exit.closest('.sf-viewer-actions')).toBeInTheDocument();
    const download = screen.getByRole('link', { name: 'Download' });
    expect(download).toHaveAttribute('href', '/api/v1/web/files/grant/content?download=true');
    expect(download).toHaveAttribute('download');
    fireEvent.click(path);
    expect(writeText).toHaveBeenCalledWith(file.path);
    // Copy stays rendered in Preview mode too so toggling Preview/Raw never shifts header buttons.
    const copyButton = screen.getByRole('button', { name: 'Copy' });
    fireEvent.click(copyButton);
    expect(writeText).toHaveBeenCalledWith(file.text);
    fireEvent.click(screen.getByText('Raw'));
    expect(screen.getAllByRole('row')).toHaveLength(4);
    expect(screen.getByRole('button', { name: 'Copy' })).toBe(copyButton);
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
    fireEvent.click(await screen.findByText(file.path));

    // Assert the visible confirmation uses the shared top offset.
    const copied = await screen.findByText('Copied');
    expect(copied).toBeVisible();
    expect(copied.closest('.ant-message-top')).toHaveStyle('--notification-top: 44px');

    // Act before the previous confirmation expires.
    fireEvent.click(screen.getByRole('button', { name: 'Copy' }));

    // Assert the entire original source is ready to copy without a stale success.
    const field = await screen.findByRole<HTMLTextAreaElement>('textbox', { name: 'Text to copy' });
    expect(field).toHaveValue(file.text);
    await waitFor(() => {
      expect(field.selectionStart).toBe(0);
      expect(field.selectionEnd).toBe(field.value.length);
      expect(screen.queryByText('Copied')).toBeNull();
    });
  });

  it('preserves the managed task return link across nested documents and browser Back', async () => {
    // Arrange a managed answer linking to Markdown with another document and a line range.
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
    );
    const link = await screen.findByRole('link', { name: 'next' });
    expect(screen.getByText('missing')).not.toHaveAttribute('href');
    expect(await screen.findByAltText('local')).toHaveAttribute(
      'src',
      '/api/v1/web/files/img/content',
    );
    expect(link).toHaveAttribute('href', '/files/next#L1-L2');
    expect(screen.getByRole('link', { name: 'Return to workbench' })).toHaveAttribute(
      'href',
      '/tasks/task%20one',
    );
    // Act by following the nested link in the standalone viewer.
    fetcher.mockResolvedValueOnce(
      Response.json({ ...managed, token: 'next', name: 'next.md', text: 'one\ntwo' }),
    );
    const viewer = () => document.querySelector('.sf-viewer-body') as HTMLElement;
    viewer().scrollTop = 210;
    fireEvent.click(screen.getByText('next'));
    expect(await screen.findByText('next.md')).toBeInTheDocument();
    // Assert the nested viewer still links to the task, not a session with its ID.
    expect(screen.getByRole('link', { name: 'Return to workbench' })).toHaveAttribute(
      'href',
      '/tasks/task%20one',
    );
    expect(window.location.pathname + window.location.hash).toBe('/files/next#L1-L2');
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
    expect(screen.getByRole('link', { name: 'Open in new tab' })).toHaveAttribute(
      'href',
      '/files/grant#L2-L3',
    );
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
  ])(
    'preserves %s diagnostics and only links valid grants to their origin',
    async (code, status) => {
      // Arrange host failures for both types of grant and an invalid grant without context.
      const valid = code !== 'grant_invalid';
      const origin = code === 'file_not_found' ? { kind: 'task', id: 'chat' } : file.origin;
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
      const error = await screen.findByRole('alert');
      expect(error).toHaveTextContent('original detail');
      expect(error).toHaveAttribute('data-code', code);
      expect(document.querySelector('header a')).toHaveAttribute(
        'href',
        !valid ? '/' : code === 'file_not_found' ? '/tasks/chat' : '/sessions/s1',
      );
      if (valid) expect(screen.getByText(file.path)).toBeInTheDocument();
      else expect(error.querySelector('a')).toHaveAttribute('href', '/');
      expect(fetcher).toHaveBeenCalledTimes(1);
    },
  );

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
