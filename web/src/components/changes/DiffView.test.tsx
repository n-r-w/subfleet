import { hydratePartialDiff } from '@pierre/diffs';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { type ComponentProps, useEffect, useReducer } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import { App } from '../../App';

// Stand in for the renderer's DOM while keeping the actual parser and mutable hydration behavior.
vi.mock('@pierre/diffs/react', () => ({
  FileDiff: function Renderer({
    fileDiff,
    options,
  }: ComponentProps<typeof import('@pierre/diffs/react').FileDiff>) {
    const [, redraw] = useReducer((value: number) => value + 1, 0);
    useEffect(() => {
      if (!fileDiff?.isPartial || !options?.expandUnchanged || !options.loadDiffFiles) return;
      void options.loadDiffFiles(fileDiff).then(
        (files) => {
          hydratePartialDiff('merge', fileDiff, files);
          redraw();
        },
        () => {},
      );
    }, [fileDiff, options?.expandUnchanged, options?.loadDiffFiles]);
    return (
      <section aria-label={`${options?.diffStyle} ${options?.overflow} patch`}>
        {options?.expandUnchanged || fileDiff?.isPartial
          ? fileDiff?.additionLines.join('')
          : fileDiff?.hunks
              .map((hunk) =>
                fileDiff.additionLines
                  .slice(hunk.additionLineIndex, hunk.additionLineIndex + hunk.additionCount)
                  .join(''),
              )
              .join('')}
      </section>
    );
  },
}));

/** Two CRLF hunks with unchanged lines before, between and after them. */
const patch =
  'diff --git a/a.ts b/a.ts\n--- a/a.ts\n+++ b/a.ts\n@@ -2 +2 @@\n-old\r\n+new\r\n@@ -4 +4 @@\n-before\r\n+after\r\n';
/** Compatible files with preserved CRLF line boundaries. */
const textContents = {
  preview: 'text',
  old_content: 'hidden\r\nold\r\ninter-hunk\r\nbefore\r\nend\r\n',
  new_content: 'hidden\r\nnew\r\ninter-hunk\r\nafter\r\nend\r\n',
};

/** Starts a direct diff with controllable daemon responses. */
function openDiff() {
  const files = ['a.ts', 'b.ts'].map((path) => ({
    path,
    preview: 'text',
    index: { status: '' },
    worktree: { status: 'M' },
  }));
  const state = {
    files,
    version: 'v1',
    contents: Response.json(textContents),
    patchFailure: undefined as Response | undefined,
  };
  const request = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, 'http://localhost');
    if (url.pathname.endsWith('/changes'))
      return Response.json({ root: '/repo', branch: 'main', files: state.files });
    if (url.pathname.endsWith('/contents')) {
      expect(new Headers(init?.headers).get('Subfleet-Patch-Version')).toBe(state.version);
      expect(url.searchParams.get('section')).toBe('unstaged');
      return state.contents.clone();
    }
    return (
      state.patchFailure?.clone() ??
      Response.json(
        { file: files[0], worktree: patch },
        { headers: state.version ? { 'Subfleet-Patch-Version': state.version } : undefined },
      )
    );
  });
  vi.stubGlobal('fetch', request);
  window.history.replaceState({}, '', '/tasks/one/diff?root=%2Frepo&diff=a.ts');
  render(<App />);
  return {
    state,
    request,
    contentsCount: () =>
      request.mock.calls.filter(([url]) => url.includes('/diff/contents')).length,
  };
}

// Lazy hydration fetches once and keeps expansion across equivalent patch refreshes.
it('hydrates compatible CRLF content, keeps the same version, and collapses without a reread', async () => {
  // Arrange a valid standalone patch.
  const { state, request, contentsCount } = openDiff();
  const expand = await screen.findByRole('button', { name: 'Expand all unmodified lines' });
  expect(contentsCount()).toBe(0);
  // Act by expanding then re-reading the same patch version.
  fireEvent.click(expand);
  await waitFor(() =>
    expect(screen.getByLabelText('split wrap patch')).toHaveTextContent(
      'hidden new inter-hunk after end',
    ),
  );
  fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));
  // Assert the hydrated lines are reused without a contents read.
  await waitFor(() =>
    expect(request.mock.calls.filter(([url]) => url.includes('/diff?'))).toHaveLength(2),
  );
  expect(screen.getByLabelText('split wrap patch')).toHaveTextContent('hidden');
  expect(contentsCount()).toBe(1);
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Refresh diff' })).toHaveAttribute(
      'aria-busy',
      'false',
    ),
  );
  // Act by collapsing, expanding from cache, then updating the patch version.
  fireEvent.click(screen.getByRole('button', { name: 'Collapse unmodified lines' }));
  expect(screen.getByLabelText('split wrap patch')).not.toHaveTextContent('hidden');
  fireEvent.click(screen.getByRole('button', { name: 'Expand all unmodified lines' }));
  expect(screen.getByLabelText('split wrap patch')).toHaveTextContent('hidden');
  state.version = 'v2';
  fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));
  // Assert new versions open in patch-only mode.
  expect(await screen.findByRole('button', { name: 'Expand all unmodified lines' })).toBeVisible();
  expect(screen.getByLabelText('split wrap patch')).not.toHaveTextContent('hidden');
  expect(contentsCount()).toBe(1);
});

// A differing hidden line in any region must not reach hydration, even with matching hunk rows.
it.each(['hidden', 'inter-hunk', 'end'])(
  'rejects a content mismatch at unchanged line %s',
  async (line) => {
    // Arrange a one-line filter transformation that preserves both hunks and all line counts.
    const { state, contentsCount } = openDiff();
    state.contents = Response.json({
      ...textContents,
      new_content: textContents.new_content.replace(line, 'filter-transformed'),
    });
    // Act by requesting expansion.
    fireEvent.click(await screen.findByRole('button', { name: 'Expand all unmodified lines' }));
    // Assert the original hunk survives, without revealing the rejected contents.
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'File contents no longer match the patch',
    );
    const rendered = screen.getByLabelText('split wrap patch');
    expect(rendered).toHaveTextContent('new after');
    expect(rendered).not.toHaveTextContent(line);
    expect(rendered).not.toHaveTextContent('filter-transformed');
    // Act and assert: manual refresh re-enables expansion with matching contents.
    state.contents = Response.json(textContents);
    fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));
    const retry = await screen.findByRole('button', { name: 'Expand all unmodified lines' });
    expect(retry).toBeEnabled();
    fireEvent.click(retry);
    await waitFor(() => expect(rendered).toHaveTextContent(line));
    expect(contentsCount()).toBe(2);
  },
);

// A live checkout may lose the comparison, but access revocation must remove its retained hunks.
it('retains a vanished comparison and purges it after a denied patch request', async () => {
  // Arrange an initially valid patch.
  const { state } = openDiff();
  expect(await screen.findByLabelText('split wrap patch')).toBeVisible();
  // Act by staging the last change out of the membership list.
  const files = state.files;
  state.files = files.slice(1);
  fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));
  // Assert the old hunk is visibly stale and cannot page or expand.
  expect(await screen.findByRole('alert')).toHaveTextContent('out of date');
  expect(screen.getByLabelText('split wrap patch')).toBeVisible();
  expect(screen.getByRole('button', { name: 'Next file' })).toBeDisabled();
  expect(screen.queryByRole('button', { name: 'Expand all unmodified lines' })).toBeNull();
  // Act by refreshing after access to the restored comparison was revoked.
  state.files = files;
  state.patchFailure = Response.json(
    { code: 'protected', error: 'protected path' },
    { status: 403 },
  );
  fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));
  // Assert the hunks have been removed instead of retained behind a diagnostic.
  await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('protected path'));
  expect(screen.queryByLabelText('split wrap patch')).toBeNull();
});

// Pane width changes the effective layout without writing back the operator's usual preference.
it('uses automatic unified layout, preserves split preference, and steps outside editing fields', async () => {
  // Arrange a resizable pane and an opened comparison.
  let resize: ResizeObserverCallback | undefined;
  class Observed {
    constructor(callback: ResizeObserverCallback) {
      resize = callback;
    }
    observe() {}
    disconnect() {}
  }
  vi.stubGlobal('ResizeObserver', Observed);
  openDiff();
  expect(await screen.findByLabelText('split wrap patch')).toBeVisible();
  // Act by narrowing the patch and disabling wrapping.
  act(() =>
    resize?.([{ contentRect: { width: 750 } } as ResizeObserverEntry], {} as ResizeObserver),
  );
  fireEvent.click(screen.getByRole('button', { name: 'Word wrap' }));
  // Assert the narrow override and independent wrap preference.
  expect(screen.getByLabelText('unified scroll patch')).toBeVisible();
  expect(screen.queryByText('Split')).toBeNull();
  expect(localStorage.getItem('subfleet:diff-style')).not.toBe('unified');
  expect(localStorage.getItem('subfleet:diff-wrap')).toBe('scroll');
  // Act and assert: typing in a filter does not step, but the window shortcut does.
  fireEvent.keyDown(screen.getByRole('textbox', { name: 'Filter paths' }), { key: ']' });
  expect(screen.getByText('1/2')).toBeVisible();
  fireEvent.keyDown(window, { key: ']' });
  expect(await screen.findByText('2/2')).toBeVisible();
});

// A missing response header produces a bounded retry and never enables contents reads.
it('retries one unversioned patch before offering patch-only preview', async () => {
  // Arrange an older daemon responding without a patch version.
  const { state, request, contentsCount } = openDiff();
  state.version = '';
  // Act by waiting for the direct comparison to open.
  const rendered = await screen.findByLabelText('split wrap patch');
  // Assert one retry, real patch rows, and no content disclosure control.
  expect(rendered).toHaveTextContent('new');
  expect(await screen.findByRole('alert')).toHaveTextContent('patch version was not returned');
  expect(request.mock.calls.filter(([url]) => url.includes('/diff?'))).toHaveLength(2);
  expect(screen.queryByRole('button', { name: 'Expand all unmodified lines' })).toBeNull();
  expect(contentsCount()).toBe(0);
});

// A stale content read verifies the original checkout before showing its old hunks again.
it('preserves the patch and reports a stale expansion after successful checkout revalidation', async () => {
  // Arrange a valid patch whose content version is no longer available.
  const { state, request } = openDiff();
  state.contents = Response.json(
    { code: 'stale', error: 'patch changed during read' },
    { status: 409 },
  );
  // Act by expanding against the stale version.
  fireEvent.click(await screen.findByRole('button', { name: 'Expand all unmodified lines' }));
  // Assert one binding recheck and an inline diagnostic without automatic patch replacement.
  expect(await screen.findByRole('alert')).toHaveTextContent('patch changed during read');
  expect(screen.getByLabelText('split wrap patch')).toBeVisible();
  expect(request.mock.calls.filter(([url]) => url.endsWith('/changes'))).toHaveLength(2);
  expect(request.mock.calls.filter(([url]) => url.includes('/diff?'))).toHaveLength(1);
});

afterEach(() => {
  vi.unstubAllGlobals();
  localStorage.clear();
  window.history.replaceState({}, '', '/');
});
