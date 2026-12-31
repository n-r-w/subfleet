import { hydratePartialDiff } from '@pierre/diffs';
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { type ComponentProps, useEffect, useReducer, useRef, useState } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import { App } from '../../App';
import type { MonitorDemand } from '../../api/types';
import { StubEventSource } from '../../test/shell';

// Stand in for the renderer's DOM while keeping the actual parser and mutable hydration behavior.
vi.mock('@pierre/diffs/react', () => ({
  FileDiff: function Renderer({
    fileDiff,
    options,
  }: ComponentProps<typeof import('@pierre/diffs/react').FileDiff>) {
    const [, redraw] = useReducer((value: number) => value + 1, 0);
    const [incremental, setIncremental] = useState(false);
    const loading = useRef(false);
    // Like FileDiff, retain incremental disclosure and share one pending hydration per section.
    const load = () => {
      if (loading.current || !fileDiff?.isPartial || !options?.loadDiffFiles) return;
      loading.current = true;
      void options
        .loadDiffFiles(fileDiff)
        .then(
          (files) => {
            hydratePartialDiff('merge', fileDiff, files);
            redraw();
          },
          () => setIncremental(false),
        )
        .finally(() => {
          loading.current = false;
        });
    };
    useEffect(() => {
      if (options?.expandUnchanged) load();
    });
    return (
      <section aria-label={`${options?.diffStyle} ${options?.overflow} patch`}>
        {options?.loadDiffFiles && (
          <button
            type="button"
            onClick={() => {
              setIncremental(true);
              load();
            }}
          >
            Expand gap
          </button>
        )}
        {options?.expandUnchanged || incremental || fileDiff?.isPartial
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

// Standalone monitoring refreshes the same comparison and purges it on committed deletion.
it('refreshes an unchanged M comparison on git hints and purges removed standalone owners', async () => {
  // Arrange a cursor-free standalone stream and an already modified file.
  StubEventSource.instances = [];
  vi.stubGlobal('EventSource', StubEventSource);
  const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
  const { state, request } = openDiff();
  expect(await screen.findByText(/inter-hunk|after/)).toBeVisible();
  const stream = StubEventSource.instances.at(-1);
  expect(stream?.url).toMatch(/\?monitor_only=true$/);
  await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'diff' }));
  await waitFor(() => expect(state.demand?.interests[0]?.kind).toBe('git'));

  // Act: edit the already modified file without changing its status.
  state.version = 'v2';
  state.patch = patch.replace('+after', '+later');
  await act(async () =>
    stream?.emitEvent('monitor_update', {
      revision: state.demand?.revision,
      items: [{ key: state.demand?.interests[0]?.key, state: 'ready', dirty: true }],
    }),
  );

  // Assert the selected projection and the patch are both scheduled automatically.
  expect(await screen.findByText(/later/)).toBeVisible();
  expect(
    request.mock.calls.some(([url]) => url.includes('/changes?selected_only=true&automatic=true')),
  ).toBe(true);
  expect(
    request.mock.calls.some(([url]) => url.includes('/diff?') && url.includes('automatic=true')),
  ).toBe(true);

  // Act and assert: hidden hints and focus cannot read, and a peer removal does not purge this view.
  visibility.mockReturnValue('hidden');
  await act(async () => document.dispatchEvent(new Event('visibilitychange')));
  const reads = () => request.mock.calls.filter(([url]) => !url.endsWith('/monitor/demand')).length;
  const before = reads();
  await act(async () => {
    stream?.emitEvent('monitor_update', {
      revision: state.demand?.revision,
      items: [{ key: state.demand?.interests[0]?.key, state: 'ready', dirty: true }],
    });
    window.dispatchEvent(new Event('focus'));
    stream?.emitEvent('monitor_removed', { items: [{ kind: 'checkout', worktree_id: 'peer' }] });
  });
  expect(reads()).toBe(before);
  expect(screen.getByText(/later/)).toBeVisible();

  // Act and assert: removal of the bound linked checkout purges without a hidden probe.
  await act(async () =>
    stream?.emitEvent('monitor_removed', {
      items: [{ kind: 'checkout', worktree_id: 'selected' }],
    }),
  );
  expect(screen.queryByText(/later/)).toBeNull();
  expect(reads()).toBe(before);
});

// A pinned commit is not a working-tree comparison.
it('does not request new patch or Changes reads for an ordinary save at a fixed commit', async () => {
  // Arrange a historical comparison and connect its standalone stream.
  StubEventSource.instances = [];
  vi.stubGlobal('EventSource', StubEventSource);
  const { state, request } = openDiff({ historical: true });
  await screen.findByText(/abc1234/);
  const stream = StubEventSource.instances.at(-1);
  await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'pinned' }));
  await waitFor(() => expect(state.demand?.interests).toEqual([]));
  const projection = () =>
    request.mock.calls.filter(([url]) => url.includes('/changes?') || url.includes('/diff?'))
      .length;
  const before = projection();

  // Act and assert: an unrelated Git hint does not trigger a historical read.
  await act(async () =>
    stream?.emitEvent('monitor_update', {
      revision: state.demand?.revision,
      items: [{ key: 'other-checkout', state: 'ready', dirty: true }],
    }),
  );
  expect(projection()).toBe(before);
});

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
function openDiff({
  combined = false,
  historical = false,
  present = true,
  restricted = false,
  patchFailure = undefined as Response | undefined,
  filePath = 'a.ts',
} = {}) {
  const files = [filePath, 'b.ts'].map((path) => ({
    path,
    preview: 'text',
    index: { status: combined ? 'M' : '' },
    worktree: { status: 'M' },
  }));
  const state = {
    files,
    version: 'v1',
    contents: Response.json(textContents),
    patchFailure,
    restricted,
    checkoutRead: undefined as Promise<void> | undefined,
    patchRead: undefined as Promise<void> | undefined,
    contentsRead: undefined as Promise<void> | undefined,
    patch,
    demand: undefined as MonitorDemand | undefined,
  };
  const request = vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, 'http://localhost');
    if (url.pathname.endsWith('/monitor/demand')) {
      state.demand = JSON.parse(String(init?.body)) as MonitorDemand;
      return Response.json({ revision: state.demand.revision }, { status: 202 });
    }
    if (url.pathname.endsWith('/checkout-observation')) {
      return Response.json({
        id: 'selected',
        path: '/repo',
        branch: 'main',
        is_linked: true,
        removed: false,
      });
    }
    if (url.pathname.endsWith('/changes')) {
      await state.checkoutRead;
      return Response.json({
        root: '/repo',
        branch: 'main',
        files: state.files,
        restricted: state.restricted,
        git_state: historical ? { history_error: 'Branch comparison failed' } : undefined,
        selected_commit:
          historical && present
            ? { short_oid: 'abc1234', subject: 'Fix', files: [{ path: 'a.ts', status: 'M' }] }
            : undefined,
      });
    }
    if (url.pathname.endsWith('/contents')) {
      expect(new Headers(init?.headers).get('Subfleet-Patch-Version')).toBe(state.version);
      await state.contentsRead;
      return state.contents.clone();
    }
    const response =
      state.patchFailure?.clone() ??
      Response.json(
        {
          file: files[0],
          worktree: state.patch,
          index: combined ? state.patch : undefined,
          committed: historical ? state.patch : undefined,
        },
        { headers: state.version ? { 'Subfleet-Patch-Version': state.version } : undefined },
      );
    await state.patchRead;
    return response;
  });
  vi.stubGlobal('fetch', request);
  window.history.replaceState(
    {},
    '',
    `/tasks/one/diff?root=%2Frepo&diff=${encodeURIComponent(filePath)}${historical ? '&layer=commit&commit=abc1234' : ''}`,
  );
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
  state.patch = patch.replace('+new', '+different');
  fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));
  // Assert new versions open in patch-only mode.
  await waitFor(() =>
    expect(screen.getByLabelText('split wrap patch')).toHaveTextContent('different'),
  );
  expect(screen.getByRole('button', { name: 'Expand all unmodified lines' })).toBeEnabled();
  expect(screen.getByLabelText('split wrap patch')).not.toHaveTextContent('hidden');
  expect(contentsCount()).toBe(1);

  // Act by undoing the edit so the original version returns.
  state.version = 'v1';
  state.patch = patch;
  fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));
  // Assert the old expansion intent does not return with the version.
  await waitFor(() =>
    expect(screen.getByLabelText('split wrap patch')).toHaveTextContent('new after'),
  );
  expect(screen.getByRole('button', { name: 'Expand all unmodified lines' })).toBeEnabled();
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
    const retry = screen.getByRole('button', { name: 'Expand all unmodified lines' });
    expect(retry).toBeDisabled();
    // Act by manually refreshing with matching contents.
    state.contents = Response.json(textContents);
    fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));
    // Assert a refreshed patch permits an explicit retry.
    await waitFor(() => expect(retry).toBeEnabled());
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

// A stale context read repairs the patch and leaves the expansion collapsed.
it('replaces a stale patch after verifying the binding and continues live updates', async () => {
  // Arrange a connected diff whose context request is stale.
  StubEventSource.instances = [];
  vi.stubGlobal('EventSource', StubEventSource);
  const { state, contentsCount } = openDiff();
  const expand = await screen.findByRole('button', { name: 'Expand all unmodified lines' });
  const stream = StubEventSource.instances.at(-1);
  await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'context' }));
  await waitFor(() => expect(state.demand?.interests[0]?.kind).toBe('git'));
  const fresh = holdRead();
  state.checkoutRead = fresh.promise;
  state.contents = Response.json({ code: 'stale', error: 'patch changed' }, { status: 409 });

  // Act by expanding against the stale version and completing the same-root recheck.
  fireEvent.click(expand);
  await waitFor(() => expect(contentsCount()).toBe(1));
  state.version = 'v2';
  state.patch = patch.replace('+after', '+fresh');
  await act(async () => fresh.release());

  // Assert the replacement is visible and no stale context was replayed.
  await waitFor(() =>
    expect(screen.getByLabelText('split wrap patch')).toHaveTextContent('new fresh'),
  );
  expect(screen.getByRole('button', { name: 'Expand all unmodified lines' })).toHaveAttribute(
    'aria-pressed',
    'false',
  );
  expect(contentsCount()).toBe(1);

  // Act and assert: a later dirty hint still replaces the patch without an expansion read.
  state.version = 'v3';
  state.patch = patch.replace('+after', '+later');
  await act(async () =>
    stream?.emitEvent('monitor_update', {
      revision: state.demand?.revision,
      items: [{ key: state.demand?.interests[0]?.key, state: 'ready', dirty: true }],
    }),
  );
  await waitFor(() =>
    expect(screen.getByLabelText('split wrap patch')).toHaveTextContent('new later'),
  );
  expect(contentsCount()).toBe(1);
});

// A slow patch can finish while faster Changes reads coalesce behind it.
it('renders the in-flight patch then reads only the latest pending generation', async () => {
  // Arrange a connected diff with a held patch read.
  StubEventSource.instances = [];
  vi.stubGlobal('EventSource', StubEventSource);
  const { state, request } = openDiff();
  await screen.findByText(/after/);
  const stream = StubEventSource.instances.at(-1);
  await act(async () => stream?.emitEvent('monitor_ready', { connection_id: 'slow' }));
  await waitFor(() => expect(state.demand?.interests[0]?.kind).toBe('git'));
  const dirty = () =>
    stream?.emitEvent('monitor_update', {
      revision: state.demand?.revision,
      items: [{ key: state.demand?.interests[0]?.key, state: 'ready', dirty: true }],
    });
  const patches = () => request.mock.calls.filter(([url]) => url.includes('/diff?'));
  const changes = () => request.mock.calls.filter(([url]) => url.includes('/changes?'));
  const slow = holdRead();
  state.patchRead = slow.promise;
  state.version = 'v2';
  state.patch = patch.replace('+after', '+intermediate');
  await act(async () => dirty());
  await waitFor(() => expect(patches()).toHaveLength(2));

  // Act by delivering successive Changes hints while the patch is still transferring.
  state.version = 'v3';
  state.patch = patch.replace('+after', '+latest');
  for (let n = 0; n < 2; n++) {
    const before = changes().length;
    await act(async () => dirty());
    await waitFor(() => expect(changes()).toHaveLength(before + 1));
  }
  // Assert the active transfer was not displaced.
  expect(patches()[1]?.[1]?.signal?.aborted).toBe(false);
  expect(patches()).toHaveLength(2);

  // Act and assert: completion renders the intermediate patch and starts one trailing read.
  const trailing = holdRead();
  state.patchRead = trailing.promise;
  await act(async () => slow.release());
  expect(await screen.findByText(/intermediate/)).toBeVisible();
  await waitFor(() => expect(patches()).toHaveLength(3));
  await act(async () => trailing.release());
  expect(await screen.findByText(/latest/)).toBeVisible();
  expect(patches()).toHaveLength(3);
});

// A stale combined patch cannot trigger another contents read while its replacement is pending.
it('does not re-expand a retained combined patch while its replacement is pending', async () => {
  // Arrange two expandable sections and a stale contents response.
  const { state, request, contentsCount } = openDiff({ combined: true });
  state.contents = Response.json({ code: 'stale', error: 'patch changed' }, { status: 409 });
  const expand = await screen.findByRole('button', { name: 'Expand all unmodified lines' });
  const replacement = holdRead();
  const context = holdRead();
  state.contentsRead = context.promise;

  // Act by expanding just before the version changes.
  fireEvent.click(expand);
  await waitFor(() => expect(contentsCount()).toBe(2));
  state.version = 'v2';
  state.patch = patch.replace('+new', '+fresh');
  state.patchRead = replacement.promise;
  await act(async () => context.release());
  await waitFor(() =>
    expect(request.mock.calls.filter(([url]) => url.includes('/diff?'))).toHaveLength(2),
  );

  // Assert neither retained section reads contents again while replacement is pending.
  expect(expand).toBeDisabled();
  expect(contentsCount()).toBe(2);

  // Act by delivering the replacement version.
  await act(async () => replacement.release());
  // Assert the new patch starts collapsed and can be expanded explicitly.
  await waitFor(() => expect(screen.getAllByText('fresh after')).toHaveLength(2));
  expect(screen.getByRole('button', { name: 'Expand all unmodified lines' })).toBeEnabled();
  expect(contentsCount()).toBe(2);
});

// A server failure in the only section disables expansion until the operator refreshes.
it('disables the header expand toggle after a sole contents failure', async () => {
  // Arrange an expandable patch with a failed contents endpoint.
  const { state, contentsCount } = openDiff();
  state.contents = Response.json({ error: 'contents unavailable' }, { status: 500 });
  // Act by requesting expansion.
  fireEvent.click(await screen.findByRole('button', { name: 'Expand all unmodified lines' }));
  // Assert the failed section keeps its hunks but cannot be expanded again yet.
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(screen.getByLabelText('split wrap patch')).toHaveTextContent('new after');
  const retry = screen.getByRole('button', { name: 'Expand all unmodified lines' });
  expect(retry).toBeDisabled();

  // Act by restoring the endpoint and refreshing.
  state.contents = Response.json(textContents);
  fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));
  // Assert expansion is available again without an automatic contents retry.
  await waitFor(() => expect(retry).toBeEnabled());
  expect(contentsCount()).toBe(1);
});

// Contents denial must purge the old patch through both phases of a refresh.
it('waits for fresh checkout and patch reads after a denied contents read', async () => {
  // Arrange a valid patch, then deny expansion.
  const { state, request } = openDiff();
  state.contents = Response.json({ code: 'protected', error: 'protected path' }, { status: 403 });
  fireEvent.click(await screen.findByRole('button', { name: 'Expand all unmodified lines' }));
  await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('protected path'));
  const checkout = holdRead();
  const freshPatch = holdRead();
  state.checkoutRead = checkout.promise;
  state.patchRead = freshPatch.promise;
  state.patch = patch.replace('+new', '+fresh');
  // Act by refreshing while both reads are delayed.
  fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));
  await waitFor(() =>
    expect(
      request.mock.calls.filter(([url]) =>
        new URL(url, location.origin).pathname.endsWith('/changes'),
      ),
    ).toHaveLength(2),
  );
  // Assert no old hunk reappears before membership is reverified or before the fresh patch settles.
  expect(screen.queryByLabelText('split wrap patch')).toBeNull();
  expect(request.mock.calls.filter(([url]) => url.includes('/diff?'))).toHaveLength(1);
  await act(async () => checkout.release());
  await waitFor(() =>
    expect(request.mock.calls.filter(([url]) => url.includes('/diff?'))).toHaveLength(2),
  );
  expect(screen.queryByLabelText('split wrap patch')).toBeNull();
  // Act and assert: only the newly returned patch becomes visible.
  await act(async () => freshPatch.release());
  expect(await screen.findByLabelText('split wrap patch')).toHaveTextContent('fresh after');
});

// Partial filtering permits a listed file but conservatively purges a subsequently omitted one.
it('opens a listed patch under partial restriction and purges it when omitted', async () => {
  // Arrange and open a permitted file in a restricted checkout.
  const { state } = openDiff({ restricted: true });
  expect(await screen.findByLabelText('split wrap patch')).toHaveTextContent('new after');
  // Act by refreshing after the permitted file drops out of Changes.
  state.files = state.files.slice(1);
  fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));
  // Assert the old hunk was removed, not retained as out of date.
  expect(await screen.findByRole('alert')).toBeVisible();
  expect(screen.queryByLabelText('split wrap patch')).toBeNull();
});

// Independent history diagnostics only block historical comparisons that are unavailable.
it.each([true, false])('renders a selected commit when membership is %s', async (present) => {
  // Arrange independent branch-comparison failure and optional selected-commit data.
  const { request } = openDiff({ historical: true, present });
  // Act and assert: the selected patch or relevant diagnostic is shown.
  if (present) {
    expect(await screen.findByLabelText('split wrap patch')).toBeVisible();
    expect(screen.getByLabelText('split wrap patch')).toHaveTextContent('new after');
  } else {
    expect(await screen.findByRole('alert')).toHaveTextContent('Branch comparison failed');
    expect(request.mock.calls.some(([url]) => url.includes('/diff?'))).toBe(false);
  }
});

// File-wide expansion controls both eligible parts of a partially staged change.
it('expands and collapses both local sections with one header toggle', async () => {
  // Arrange a combined patch with two expandable sections.
  const { request, contentsCount } = openDiff({ combined: true });
  const rendered = await screen.findAllByLabelText('split wrap patch');
  // Act by expanding the file once.
  fireEvent.click(await screen.findByRole('button', { name: 'Expand all unmodified lines' }));
  // Assert one read per section and both sets of unchanged lines shown.
  await waitFor(() => {
    expect(rendered).toHaveLength(2);
    for (const section of rendered) expect(section).toHaveTextContent('hidden');
  });
  expect(
    request.mock.calls
      .flatMap(([input]) => new URL(input, 'http://localhost').searchParams.get('section') ?? [])
      .sort(),
  ).toEqual(['staged', 'unstaged']);
  // Act and assert: collapse both without a new contents request.
  fireEvent.click(screen.getByRole('button', { name: 'Collapse unmodified lines' }));
  for (const section of screen.getAllByLabelText('split wrap patch'))
    expect(section).not.toHaveTextContent('hidden');
  expect(contentsCount()).toBe(2);
});

// A pending separator read cannot be interrupted by a file-wide toggle.
it('disables the file-wide toggle until an incremental hydration settles', async () => {
  // Arrange a pending first contents read.
  const { state, contentsCount } = openDiff();
  const contents = holdRead();
  state.contentsRead = contents.promise;
  // Act by expanding a single gap.
  fireEvent.click(await screen.findByRole('button', { name: 'Expand gap' }));
  // Assert the file-wide action is unavailable during the read.
  expect(screen.getByRole('button', { name: 'Expand all unmodified lines' })).toBeDisabled();
  // Act by completing the read and then expanding and collapsing all.
  await act(async () => contents.release());
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Expand all unmodified lines' })).toBeEnabled(),
  );
  expect(screen.getByLabelText('split wrap patch')).toHaveTextContent('hidden');
  fireEvent.click(screen.getByRole('button', { name: 'Expand all unmodified lines' }));
  fireEvent.click(screen.getByRole('button', { name: 'Collapse unmodified lines' }));
  // Assert the separator expansion was reset without fetching again.
  expect(screen.getByLabelText('split wrap patch')).not.toHaveTextContent('hidden');
  expect(contentsCount()).toBe(1);
});

// Expanding Technical details on a failed diff stays open across an in-flight retry.
it('keeps expanded diff error details open while refreshing a failed patch', async () => {
  // Arrange a diff whose patch read fails with structured review diagnostics.
  const { state } = openDiff({
    patchFailure: Response.json(
      { code: 'git_unavailable', error: 'git diff failed' },
      { status: 503 },
    ),
  });
  const summary = await screen.findByText('Technical details');
  const details = summary.closest('details') as HTMLDetailsElement;
  details.open = true;
  const pendingRetry = holdRead();
  state.patchRead = pendingRetry.promise;

  // Act by refreshing the failed diff while holding the second patch response.
  fireEvent.click(screen.getByRole('button', { name: 'Refresh diff' }));

  // Assert the disclosure stays mounted and open during and after the retry.
  expect(screen.getByText('Technical details').closest('details')).toBe(details);
  expect(details.open).toBe(true);
  await act(async () => pendingRetry.release());
  expect(await screen.findByText('Technical details')).toBeVisible();
  expect(screen.getByText('Technical details').closest('details')).toBe(details);
  expect(details.open).toBe(true);
});

// Narrow diff panes keep file steppers inline and fold secondary display and utility actions gradually by priority.
it('folds secondary diff tools gradually into More actions as pane width narrows', async () => {
  // Arrange a diff pane with controllable ResizeObserver updates.
  let resize: ResizeObserverCallback | undefined;
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(callback: ResizeObserverCallback) {
        resize = callback;
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  const { state, request } = openDiff({ filePath: 'web/src/TopBar.tsx' });
  expect(await screen.findByLabelText('split wrap patch')).toBeVisible();
  const header = screen.getByRole('banner');
  expect(within(header).getByText('web/src/')).toBeVisible();

  // Act by narrowing to 510px where all standalone diff actions still fit inline.
  act(() =>
    resize?.([{ contentRect: { width: 510 } } as ResizeObserverEntry], {} as ResizeObserver),
  );
  // Assert tools stay inline with no overflow trigger while space remains.
  expect(screen.getByRole('button', { name: 'Word wrap' })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Refresh diff' })).toBeVisible();
  expect(screen.queryByRole('button', { name: 'More actions' })).toBeNull();

  // Act by narrowing to 470px so only lower-priority actions overflow while Word wrap stays inline.
  act(() =>
    resize?.([{ contentRect: { width: 470 } } as ResizeObserverEntry], {} as ResizeObserver),
  );
  // Assert Word wrap stays inline while Refresh diff moves into More actions.
  expect(screen.getByRole('button', { name: 'Word wrap' })).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Refresh diff' })).toBeNull();
  expect(screen.getByRole('button', { name: 'More actions' })).toBeVisible();

  // Act by narrowing further to 390px where Word wrap also moves into More actions.
  act(() =>
    resize?.([{ contentRect: { width: 390 } } as ResizeObserverEntry], {} as ResizeObserver),
  );

  // Assert file steppers and filename stay inline while the directory prefix and secondary actions collapse.
  expect(within(header).getByText('TopBar.tsx')).toBeVisible();
  expect(within(header).queryByText('web/src/')).toBeNull();
  expect(screen.getByRole('button', { name: 'Previous file' })).toBeVisible();
  expect(screen.getByRole('button', { name: 'Next file' })).toBeVisible();
  expect(screen.queryByRole('button', { name: 'Word wrap' })).toBeNull();
  expect(screen.queryByRole('button', { name: 'Refresh diff' })).toBeNull();

  // Act by toggling Word wrap from the overflow menu.
  const more = screen.getByRole('button', { name: 'More actions' });
  fireEvent.click(more);
  fireEvent.click(await screen.findByRole('menuitem', { name: 'Disable word wrap' }));
  // Assert wrapping updated and focus returns to the still-mounted overflow trigger.
  expect(screen.getByLabelText('unified scroll patch')).toBeVisible();
  await waitFor(() => expect(more).toHaveFocus());

  // Act by starting a slow refresh from the overflow menu and reopening the menu while busy.
  const pendingRefresh = holdRead();
  state.patchRead = pendingRefresh.promise;
  const diffReadsBefore = request.mock.calls.filter(([url]) => url.includes('/diff?')).length;
  fireEvent.click(more);
  fireEvent.click(await screen.findByRole('menuitem', { name: 'Refresh diff' }));
  await waitFor(() =>
    expect(request.mock.calls.filter(([url]) => url.includes('/diff?')).length).toBe(
      diffReadsBefore + 1,
    ),
  );
  fireEvent.click(more);
  const busyRefresh = await screen.findByRole('menuitem', { name: 'Refresh diff' });
  // Assert Refresh diff stays disabled while the in-flight request has not settled.
  expect(busyRefresh).toHaveAttribute('aria-disabled', 'true');
  fireEvent.click(busyRefresh);
  expect(request.mock.calls.filter(([url]) => url.includes('/diff?')).length).toBe(
    diffReadsBefore + 1,
  );
  await act(async () => pendingRefresh.release());
});

/** Suspends a mock response until the test has inspected the pending UI. */
function holdRead() {
  let release = () => {};
  const promise = new Promise<void>((resolve) => {
    release = resolve;
  });
  return { promise, release };
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
  window.history.replaceState({}, '', '/');
});
