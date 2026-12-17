import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { App } from '../../App';
import type { WebFileErrorCode, WebFileResponse } from '../../api/types';

const file: WebFileResponse = {
  token: 'grant',
  session_id: 's1',
  name: 'test.md',
  path: '/tmp/test.md',
  size: 128,
  media_type: 'text/markdown',
  preview_kind: 'markdown',
  text: '# Title\n[secret](/files/other)\n<script>alert(1)</script>\n![image](/local.png)',
};
function open(response: Response, hash = '') {
  window.history.replaceState({}, '', `/files/grant${hash}`);
  const fetcher = vi.fn().mockImplementation(async () => response.clone());
  vi.stubGlobal('fetch', fetcher);
  const { rerender } = render(<App />);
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
    const { rerender } = open(Response.json(file));
    const title = await screen.findByRole('heading', { name: 'Title' });
    // Unrelated parent renders must not replace selected preview content.
    window.getSelection()?.selectAllChildren(title);
    rerender(<App />);
    expect(window.getSelection()?.toString()).toBe('Title');
    expect(screen.getByText('secret')).not.toHaveAttribute('href');
    expect(screen.getByAltText('image')).not.toHaveAttribute('src');
    expect(document.querySelector('script')).toBeNull();
    expect(screen.getByRole('link', { name: /s1/ })).toHaveAttribute('href', '/sessions/s1');
    const download = screen.getByRole('link', { name: 'Download' });
    expect(download).toHaveAttribute('href', '/api/v1/web/files/grant/content?download=true');
    expect(download).toHaveAttribute('download');
    fireEvent.click(screen.getByText(file.path));
    expect(writeText).toHaveBeenCalledWith(file.path);
    fireEvent.click(screen.getByText('Raw'));
    expect(screen.getAllByRole('row')).toHaveLength(4);
    fireEvent.click(screen.getByRole('button', { name: 'Copy' }));
    expect(writeText).toHaveBeenCalledWith(file.text);
  });

  it('opens line locators in raw mode and jumps back from preview on demand', async () => {
    const scroll = vi.spyOn(Element.prototype, 'scrollIntoView');
    open(Response.json(file), '#L2-L3');
    const rows = await screen.findAllByRole('row');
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
        expect(document.body).toHaveTextContent('12345678');
        expect(document.body).toHaveTextContent('1048576');
      }
    },
  );

  it.each<[WebFileErrorCode, number]>([
    ['grant_invalid', 404],
    ['permission_denied', 403],
    ['file_not_found', 404],
    ['non_regular_file', 422],
  ])(
    'preserves %s diagnostics and only links valid grants to the session',
    async (code, status) => {
      const valid = code !== 'grant_invalid';
      const { fetcher } = open(
        Response.json(
          {
            code,
            error: 'original detail',
            ...(valid ? { session_id: 's1', path: file.path } : {}),
          },
          { status },
        ),
      );
      const error = await screen.findByRole('alert');
      expect(error).toHaveTextContent('original detail');
      expect(error).toHaveAttribute('data-code', code);
      expect(document.querySelector('header a')).toHaveAttribute(
        'href',
        valid ? '/sessions/s1' : '/',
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
