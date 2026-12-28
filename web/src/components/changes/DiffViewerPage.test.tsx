import { fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { App } from '../../App';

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
      worktree: { status: 'M' },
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
        return Response.json({ root: '/repo', branch: 'topic', files });
      expect(url.pathname).toBe(`/api/v1/web/${owner}/one/diff`);
      expect(url.searchParams.get('root')).toBe('/repo');
      return Response.json(
        { file: files.find((file) => file.path === url.searchParams.get('path')) },
        { headers: { 'Subfleet-Patch-Version': 'v1' } },
      );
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
    fireEvent.click(screen.getByRole('button', { name: 'Hide Changes' }));
    expect(screen.queryByRole('complementary', { name: 'Changes' })).toBeNull();
  },
);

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
      return Response.json(
        { file: files.find((file) => file.path === url.searchParams.get('path')) },
        { headers: { 'Subfleet-Patch-Version': 'v1' } },
      );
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
  window.history.replaceState({}, '', '/tasks/one/diff?root=%2Frepo&diff=first.png&layer=unknown');
  const request = vi.fn();
  vi.stubGlobal('fetch', request);
  // Act by visiting it directly.
  render(<App />);
  // Assert no scope was silently inferred.
  expect(await screen.findByRole('alert')).toHaveTextContent('Invalid diff link');
  expect(request).not.toHaveBeenCalled();
});

afterEach(() => {
  vi.unstubAllGlobals();
  window.history.replaceState({}, '', '/');
});
